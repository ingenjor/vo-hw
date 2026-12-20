// go-microservice — высоконагруженный CRUD-микросервис на Go:
// gorilla/mux + Prometheus + rate limiting + MinIO + асинхронный аудит.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/gorilla/mux"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"go-microservice/handlers"
	"go-microservice/metrics"
	"go-microservice/models"
	"go-microservice/services"
	"go-microservice/utils"
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envBool(key string, def bool) bool {
	if v := os.Getenv(key); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return def
}

// recovery — последняя линия обороны: паника в обработчике не роняет процесс,
// а превращается в 500 + асинхронный отчёт об ошибке.
func recovery(errs *utils.ErrorReporter, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				errs.Report("panic", fmt.Errorf("%v", rec), r.Method+" "+r.URL.Path)
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":"internal server error"}`))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func main() {
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)

	// Контекст процесса: отменяется по SIGINT/SIGTERM.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Асинхронные компоненты живут на background-контексте и закрываются
	// явно ПОСЛЕ остановки HTTP-сервера — чтобы дренировать очереди.
	errs := utils.NewErrorReporter(context.Background(), 1024)

	integration := services.NewIntegrationService(services.IntegrationConfig{
		Endpoint:  env("MINIO_ENDPOINT", "localhost:9000"),
		AccessKey: env("MINIO_ACCESS_KEY", "minioadmin"),
		SecretKey: env("MINIO_SECRET_KEY", "minioadmin"),
		Bucket:    env("MINIO_BUCKET", "users-data"),
		UseSSL:    envBool("MINIO_USE_SSL", false),
	})
	var sink utils.AuditSink
	if integration.Enabled() {
		sink = integration
	}

	audit := utils.NewAuditLogger(context.Background(), 4, 8192, 5*time.Second, sink, errs)
	notifier := utils.NewNotifier(context.Background(), 2, 4096)

	users := services.NewUserService()
	seedDemoUsers(users)

	uh := &handlers.UserHandler{Users: users, Audit: audit, Notify: notifier, Errors: errs}
	ih := &handlers.IntegrationHandler{Integration: integration, Users: users, Audit: audit, Errors: errs}

	r := mux.NewRouter()
	r.HandleFunc("/api/users", uh.List).Methods(http.MethodGet)
	r.HandleFunc("/api/users", uh.Create).Methods(http.MethodPost)
	r.HandleFunc("/api/users/{id}", uh.Get).Methods(http.MethodGet)
	r.HandleFunc("/api/users/{id}", uh.Update).Methods(http.MethodPut)
	r.HandleFunc("/api/users/{id}", uh.Delete).Methods(http.MethodDelete)

	r.HandleFunc("/api/integration/status", ih.Status).Methods(http.MethodGet)
	r.HandleFunc("/api/integration/backup", ih.Backup).Methods(http.MethodPost)
	r.HandleFunc("/api/integration/backups", ih.ListBackups).Methods(http.MethodGet)
	r.HandleFunc("/api/integration/backups/{name}", ih.GetBackup).Methods(http.MethodGet)

	r.Handle("/metrics", promhttp.Handler()).Methods(http.MethodGet)
	r.HandleFunc("/healthz", func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = writeHealth(w, users.Count(), integration.Enabled())
	}).Methods(http.MethodGet)

	limiter := utils.NewRateLimiterFromEnv()

	// Порядок middleware важен:
	// metrics (снаружи — видит и 429, и паники) -> recovery -> rate limit -> router.
	handler := metrics.Middleware(recovery(errs, limiter.Middleware(r)))

	addr := ":" + env("PORT", "8080")
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       90 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	log.Printf("rate limiter: mode=%s writes=%d req/s burst=%d reads=%d req/s burst=%d",
		limiter.Mode, limiter.WriteRPS, limiter.WriteBurst, limiter.ReadRPS, limiter.ReadBurst)
	log.Printf("запуск HTTP-сервера на %s (PID %d)", addr, os.Getpid())

	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("HTTP-сервер завершился с ошибкой: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("получен сигнал остановки, graceful shutdown...")

	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		log.Printf("ошибка остановки HTTP-сервера: %v", err)
	}

	audit.Close()    // дренирует очередь и делает финальный flush в MinIO
	notifier.Close() // дренирует уведомления
	errs.Close()     // дренирует ошибки
	log.Println("сервис остановлен корректно")
}

func writeHealth(w http.ResponseWriter, userCount int, minioEnabled bool) error {
	w.WriteHeader(http.StatusOK)
	_, err := fmt.Fprintf(w, `{"status":"ok","users":%d,"minio":%t}`, userCount, minioEnabled)
	return err
}

// seedDemoUsers — несколько демо-пользователей, чтобы GET /api/users
// не был пустым при первом запуске.
func seedDemoUsers(s *services.UserService) {
	demo := []models.User{
		{Name: "Анна Иванова", Email: "anna.ivanova@example.com"},
		{Name: "Борис Петров", Email: "boris.petrov@example.com"},
		{Name: "Clara Schmidt", Email: "clara.schmidt@example.com"},
	}
	for _, u := range demo {
		if _, err := s.Create(u); err != nil {
			log.Printf("seed: %v", err)
		}
	}
}
