// Package metrics определяет метрики Prometheus и HTTP-middleware для их сбора.
package metrics

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/mux"
	"github.com/prometheus/client_golang/prometheus"
)

var (
	// TotalRequests — счётчик запросов (RPS = rate(http_requests_total[1m])).
	// Метка status добавлена относительно примера из ТЗ, чтобы видеть ошибки.
	TotalRequests = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "http_requests_total",
		Help: "Total number of HTTP requests",
	}, []string{"method", "endpoint", "status"})

	// RequestDuration — гистограмма latency (секунды).
	RequestDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "http_request_duration_seconds",
		Help:    "Request duration in seconds",
		Buckets: []float64{0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5},
	}, []string{"method", "endpoint"})

	// ErrorsTotal — ответы с кодом >= 400.
	ErrorsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "http_errors_total",
		Help: "Total number of HTTP responses with status >= 400",
	}, []string{"method", "endpoint", "status"})

	// RateLimitedTotal — запросы, отклонённые лимитером (HTTP 429).
	RateLimitedTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "http_rate_limited_total",
		Help: "Total number of requests rejected by the rate limiter (HTTP 429)",
	})

	// InFlightRequests — сколько запросов обрабатывается прямо сейчас.
	InFlightRequests = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "http_in_flight_requests",
		Help: "Number of HTTP requests currently being served",
	})

	AuditEventsProcessed = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "audit_events_processed_total",
		Help: "Audit events processed by async workers",
	})
	AuditEventsDropped = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "audit_events_dropped_total",
		Help: "Audit events dropped because the async buffer was full",
	})
	AuditBatchesUploaded = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "audit_batches_uploaded_total",
		Help: "Audit batches successfully uploaded to S3 (MinIO)",
	})
	NotificationsSent = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "notifications_sent_total",
		Help: "Notifications processed by async workers",
	})
	NotificationsDropped = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "notifications_dropped_total",
		Help: "Notifications dropped because the async buffer was full",
	})
)

func init() {
	prometheus.MustRegister(
		TotalRequests, RequestDuration, ErrorsTotal,
		RateLimitedTotal, InFlightRequests,
		AuditEventsProcessed, AuditEventsDropped, AuditBatchesUploaded,
		NotificationsSent, NotificationsDropped,
	)
}

// statusRecorder запоминает HTTP-код ответа для метрик.
type statusRecorder struct {
	http.ResponseWriter
	status  int
	written bool
}

func (r *statusRecorder) WriteHeader(code int) {
	if !r.written {
		r.status = code
		r.written = true
		r.ResponseWriter.WriteHeader(code)
	}
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if !r.written {
		r.status = http.StatusOK
		r.written = true
	}
	return r.ResponseWriter.Write(b)
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// Middleware собирает RPS, latency и ошибки. Ставится СНАРУЖИ rate limiter,
// чтобы отклонённые запросы (429) тоже попадали в метрики.
func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Служебные endpoint'ы не замусоривают бизнес-метрики.
		if r.URL.Path == "/metrics" || r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}

		start := time.Now()
		InFlightRequests.Inc()
		defer InFlightRequests.Dec()

		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)

		endpoint := EndpointLabel(r)
		status := strconv.Itoa(rec.status)
		TotalRequests.WithLabelValues(r.Method, endpoint, status).Inc()
		RequestDuration.WithLabelValues(r.Method, endpoint).Observe(time.Since(start).Seconds())
		if rec.status >= 400 {
			ErrorsTotal.WithLabelValues(r.Method, endpoint, status).Inc()
		}
	})
}

// EndpointLabel нормализует путь в шаблон маршрута: /api/users/123 -> /api/users/{id}.
// Без этого кардинальность меток росла бы с числом пользователей и "взорвала" Prometheus.
// Вызывается ПОСЛЕ next.ServeHTTP: к этому моменту gorilla/mux уже сопоставил маршрут.
func EndpointLabel(r *http.Request) string {
	if route := mux.CurrentRoute(r); route != nil {
		if tpl, err := route.GetPathTemplate(); err == nil && tpl != "" {
			return tpl
		}
	}
	// Fallback для запросов, не дошедших до роутера (429) или без маршрута (404).
	p := r.URL.Path
	switch {
	case p == "/api/users":
		return "/api/users"
	case strings.HasPrefix(p, "/api/users/"):
		return "/api/users/{id}"
	case p == "/api/integration/status", p == "/api/integration/backup", p == "/api/integration/backups":
		return p
	case strings.HasPrefix(p, "/api/integration/backups/"):
		return "/api/integration/backups/{name}"
	default:
		return "other"
	}
}
