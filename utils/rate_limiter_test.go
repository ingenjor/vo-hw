package utils

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"golang.org/x/time/rate"
)

func okHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
}

func newTestLimiter(mode string) *RateLimiter {
	return &RateLimiter{
		Mode:   mode,
		Writes: rate.NewLimiter(10, 20), // 10 req/s, burst 20
		Reads:  rate.NewLimiter(100000, 100000),
		Global: rate.NewLimiter(10, 20),
	}
}

// TestWritesModeBurst: burst из 20 POST проходит, 21-й — 429;
// GET при этом не ограничивается (read-heavy нагрузка не страдает).
func TestWritesModeBurst(t *testing.T) {
	h := newTestLimiter("writes").Middleware(okHandler())

	for i := 0; i < 20; i++ {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/users", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("POST #%d: ожидался 200 (burst), получен %d", i+1, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/users", nil))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("POST сверх burst: ожидался 429, получен %d", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("нет заголовка Retry-After у 429")
	}

	for i := 0; i < 50; i++ {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/users", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET #%d: чтения не должны блокироваться, получен %d", i+1, rec.Code)
		}
	}
}

// TestGlobalMode: в режиме global лимитируются и GET (поведение примера из ТЗ).
func TestGlobalMode(t *testing.T) {
	h := newTestLimiter("global").Middleware(okHandler())
	for i := 0; i < 20; i++ {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/users", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET #%d: ожидался 200, получен %d", i+1, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/users", nil))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("GET сверх burst в global: ожидался 429, получен %d", rec.Code)
	}
}

func TestEnvDefaults(t *testing.T) {
	t.Setenv("RATE_LIMIT_MODE", "")
	t.Setenv("RATE_LIMIT_RPS", "")
	t.Setenv("RATE_LIMIT_BURST", "")
	rl := NewRateLimiterFromEnv()
	if rl.Mode != "writes" || rl.WriteRPS != 1000 || rl.WriteBurst != 5000 {
		t.Fatalf("неверные дефолты: %+v", rl)
	}
	t.Setenv("RATE_LIMIT_MODE", "global")
	t.Setenv("RATE_LIMIT_RPS", "2000")
	t.Setenv("RATE_LIMIT_BURST", "9000")
	rl = NewRateLimiterFromEnv()
	if rl.Mode != "global" || rl.WriteRPS != 2000 || rl.WriteBurst != 9000 {
		t.Fatalf("env не применился: %+v", rl)
	}
}
