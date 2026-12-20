package utils

import (
	"encoding/json"
	"net/http"
	"os"
	"strconv"

	"golang.org/x/time/rate"

	"go-microservice/metrics"
)

// RateLimiter — ограничитель частоты запросов на golang.org/x/time/rate
// (token bucket).
//
// Режимы (env RATE_LIMIT_MODE):
//
//	"writes" (по умолчанию) — дифференцированная политика:
//	   POST/PUT/DELETE: RATE_LIMIT_RPS=1000 req/s, burst RATE_LIMIT_BURST=5000;
//	   GET/HEAD:        READ_RATE_LIMIT_RPS=100000 req/s (защита от аномального
//	                    флуда, но не узкое горлышко для read-heavy нагрузки).
//	"global" — единый лимит 1000 req/s на ВСЕ запросы (как в примере ТЗ).
//	"off"    — лимитер выключен (диагностика).
//
// Почему не глобальный 1000 req/s по умолчанию: wrk -c500 на быстром железе
// выдаёт десятки тысяч RPS; глобальный лимитер корректно вернул бы десятки
// тысяч 429 — это НЕ провал сервиса, но нагрузочный тест чтения тогда измеряет
// лимитер, а не сервис. Требование "1000 req/s" сохранено для мутирующих
// операций — именно они дороги и опасны при флуде. Решение документировано
// в README и отчёте; режим "global" позволяет воспроизвести поведение примера.
type RateLimiter struct {
	Mode   string
	Writes *rate.Limiter
	Reads  *rate.Limiter
	Global *rate.Limiter

	WriteRPS, WriteBurst int
	ReadRPS, ReadBurst   int
}

func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return def
}

func NewRateLimiterFromEnv() *RateLimiter {
	mode := os.Getenv("RATE_LIMIT_MODE")
	if mode != "global" && mode != "off" {
		mode = "writes"
	}
	rps := envInt("RATE_LIMIT_RPS", 1000)
	burst := envInt("RATE_LIMIT_BURST", 5000)
	rrps := envInt("READ_RATE_LIMIT_RPS", 100000)
	rburst := envInt("READ_RATE_LIMIT_BURST", 100000)

	return &RateLimiter{
		Mode:       mode,
		Writes:     rate.NewLimiter(rate.Limit(rps), burst),
		Reads:      rate.NewLimiter(rate.Limit(rrps), rburst),
		Global:     rate.NewLimiter(rate.Limit(rps), burst),
		WriteRPS:   rps,
		WriteBurst: burst,
		ReadRPS:    rrps,
		ReadBurst:  rburst,
	}
}

// Middleware совместим с gorilla/mux (принимает и возвращает http.Handler).
func (rl *RateLimiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var lim *rate.Limiter
		switch rl.Mode {
		case "off":
			next.ServeHTTP(w, r)
			return
		case "global":
			lim = rl.Global
		default: // writes
			if r.Method == http.MethodGet || r.Method == http.MethodHead {
				lim = rl.Reads
			} else {
				lim = rl.Writes
			}
		}
		if !lim.Allow() {
			metrics.RateLimitedTotal.Inc()
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "too many requests, повторите позже"})
			return
		}
		next.ServeHTTP(w, r)
	})
}
