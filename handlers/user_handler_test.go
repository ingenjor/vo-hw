package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/mux"

	"go-microservice/services"
	"go-microservice/utils"
)

// captureSink — тестовый AuditSink: копит батчи в канал.
type captureSink struct{ ch chan []utils.AuditEvent }

func (c *captureSink) PersistAudit(_ context.Context, batch []utils.AuditEvent) error {
	c.ch <- batch
	return nil
}

func setup(t *testing.T, sink utils.AuditSink) (*mux.Router, *services.UserService, func()) {
	t.Helper()
	errs := utils.NewErrorReporter(context.Background(), 64)
	audit := utils.NewAuditLogger(context.Background(), 2, 256, 10*time.Millisecond, sink, errs)
	notify := utils.NewNotifier(context.Background(), 1, 64)
	users := services.NewUserService()
	uh := &UserHandler{Users: users, Audit: audit, Notify: notify, Errors: errs}

	r := mux.NewRouter()
	r.HandleFunc("/api/users", uh.List).Methods(http.MethodGet)
	r.HandleFunc("/api/users", uh.Create).Methods(http.MethodPost)
	r.HandleFunc("/api/users/{id}", uh.Get).Methods(http.MethodGet)
	r.HandleFunc("/api/users/{id}", uh.Update).Methods(http.MethodPut)
	r.HandleFunc("/api/users/{id}", uh.Delete).Methods(http.MethodDelete)

	cleanup := func() { audit.Close(); notify.Close(); errs.Close() }
	return r, users, cleanup
}

func do(r *mux.Router, method, path, body string) *httptest.ResponseRecorder {
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestCRUDLifecycle(t *testing.T) {
	r, _, cleanup := setup(t, nil)
	defer cleanup()

	rec := do(r, "POST", "/api/users", `{"name":"Иван Тестов","email":"ivan@test.ru"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST: ожидался 201, получен %d: %s", rec.Code, rec.Body.String())
	}
	if loc := rec.Header().Get("Location"); loc != "/api/users/1" {
		t.Fatalf("Location: %q", loc)
	}
	if !strings.Contains(rec.Body.String(), `"id":1`) {
		t.Fatalf("тело ответа: %s", rec.Body.String())
	}

	if rec = do(r, "GET", "/api/users/1", ""); rec.Code != http.StatusOK {
		t.Fatalf("GET: %d", rec.Code)
	}
	if rec = do(r, "GET", "/api/users", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ivan@test.ru") {
		t.Fatalf("LIST: %d %s", rec.Code, rec.Body.String())
	}
	if rec = do(r, "PUT", "/api/users/1", `{"name":"Иван Обновлён","email":"ivan2@test.ru"}`); rec.Code != http.StatusOK {
		t.Fatalf("PUT: %d %s", rec.Code, rec.Body.String())
	}
	if rec = do(r, "DELETE", "/api/users/1", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE: %d", rec.Code)
	}
	if rec = do(r, "GET", "/api/users/1", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("GET после DELETE: ожидался 404, получен %d", rec.Code)
	}
}

func TestErrorHandling(t *testing.T) {
	r, _, cleanup := setup(t, nil)
	defer cleanup()

	cases := []struct {
		name, method, path, body string
		want                     int
	}{
		{"битый JSON", "POST", "/api/users", `{name:}`, http.StatusBadRequest},
		{"пустое тело", "POST", "/api/users", ``, http.StatusBadRequest},
		{"невалидный email", "POST", "/api/users", `{"name":"Valid","email":"bad"}`, http.StatusBadRequest},
		{"короткое имя", "POST", "/api/users", `{"name":"X","email":"x@y.ru"}`, http.StatusBadRequest},
		{"нечисловой id", "GET", "/api/users/abc", "", http.StatusBadRequest},
		{"отрицательный id", "GET", "/api/users/-1", "", http.StatusBadRequest},
		{"несуществующий", "GET", "/api/users/999", "", http.StatusNotFound},
		{"PUT несуществующего", "PUT", "/api/users/999", `{"name":"Valid","email":"x@y.ru"}`, http.StatusNotFound},
		{"DELETE несуществующего", "DELETE", "/api/users/999", "", http.StatusNotFound},
		{"неподдерживаемый метод", "PATCH", "/api/users", "", http.StatusMethodNotAllowed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if rec := do(r, c.method, c.path, c.body); rec.Code != c.want {
				t.Fatalf("%s %s: ожидался %d, получен %d (%s)", c.method, c.path, c.want, rec.Code, rec.Body.String())
			}
		})
	}

	do(r, "POST", "/api/users", `{"name":"First","email":"dup@test.ru"}`)
	if rec := do(r, "POST", "/api/users", `{"name":"Second","email":"dup@test.ru"}`); rec.Code != http.StatusConflict {
		t.Fatalf("дубликат email: ожидался 409, получен %d", rec.Code)
	}
}

// TestAuditGetsRealID — регрессия на баг ID=0 из примера ТЗ:
// в аудит должно уйти событие с уже присвоенным ID.
func TestAuditGetsRealID(t *testing.T) {
	sink := &captureSink{ch: make(chan []utils.AuditEvent, 16)}
	r, _, cleanup := setup(t, sink)
	defer cleanup()

	if rec := do(r, "POST", "/api/users", `{"name":"Audit Test","email":"audit@test.ru"}`); rec.Code != http.StatusCreated {
		t.Fatalf("POST: %d", rec.Code)
	}

	deadline := time.After(3 * time.Second)
	for {
		select {
		case batch := <-sink.ch:
			for _, e := range batch {
				if e.Action == "CREATE" {
					if e.UserID != 1 {
						t.Fatalf("в аудите UserID=%d, ожидался 1 (баг ID=0?)", e.UserID)
					}
					return
				}
			}
		case <-deadline:
			t.Fatal("событие CREATE не дошло до аудит-стока за 3 секунды")
		}
	}
}
