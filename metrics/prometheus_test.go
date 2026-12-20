package metrics

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"
)

func TestMiddlewareCountsRequestsAndErrors(t *testing.T) {
	h := Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/boom" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))

	before := testutil.ToFloat64(TotalRequests.WithLabelValues("GET", "/api/users", "200"))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/users", nil))
	after := testutil.ToFloat64(TotalRequests.WithLabelValues("GET", "/api/users", "200"))
	if after != before+1 {
		t.Fatalf("счётчик запросов не увеличился: %v -> %v", before, after)
	}

	errBefore := testutil.ToFloat64(ErrorsTotal.WithLabelValues("GET", "other", "500"))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/boom", nil))
	errAfter := testutil.ToFloat64(ErrorsTotal.WithLabelValues("GET", "other", "500"))
	if errAfter != errBefore+1 {
		t.Fatalf("счётчик ошибок не увеличился: %v -> %v", errBefore, errAfter)
	}

	if got := testutil.CollectAndCount(RequestDuration); got == 0 {
		t.Fatal("гистограмма latency пуста")
	}
}

func TestEndpointLabelNormalization(t *testing.T) {
	r := httptest.NewRequest("GET", "/api/users/12345", nil)
	if got := EndpointLabel(r); got != "/api/users/{id}" {
		t.Fatalf("ожидался шаблон /api/users/{id}, получен %q", got)
	}
	r = httptest.NewRequest("GET", "/random/path/with/high/cardinality", nil)
	if got := EndpointLabel(r); got != "other" {
		t.Fatalf("неизвестные пути должны схлопываться в other, получен %q", got)
	}
}
