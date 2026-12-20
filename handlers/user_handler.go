// Package handlers содержит HTTP-обработчики REST API.
package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gorilla/mux"

	"go-microservice/models"
	"go-microservice/services"
	"go-microservice/utils"
)

// UserHandler — CRUD-обработчики пользователей.
type UserHandler struct {
	Users  *services.UserService
	Audit  *utils.AuditLogger
	Notify *utils.Notifier
	Errors *utils.ErrorReporter
}

// contextWithTimeout — таймаут на внешние вызовы (S3), наследует отмену запроса.
func contextWithTimeout(r *http.Request, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), d)
}

func itoa(n int) string { return strconv.Itoa(n) }

func writeJSON(w http.ResponseWriter, status int, v any) error {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v == nil {
		return nil
	}
	return json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	_ = writeJSON(w, status, map[string]string{"error": msg})
}

// fail отвечает ошибкой клиенту и асинхронно репортит её в ErrorReporter.
func (h *UserHandler) fail(w http.ResponseWriter, r *http.Request, status int, op string, err error) {
	h.Errors.Report(op, err, r.Method+" "+r.URL.Path)
	writeError(w, status, err.Error())
}

// classifyServiceError маппит ошибки сервиса в HTTP-коды.
func (h *UserHandler) classifyServiceError(w http.ResponseWriter, r *http.Request, err error) {
	var ve *models.ValidationError
	switch {
	case errors.Is(err, services.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, services.ErrEmailTaken):
		writeError(w, http.StatusConflict, err.Error())
	case errors.As(err, &ve):
		h.fail(w, r, http.StatusBadRequest, "validate", err)
	default:
		h.fail(w, r, http.StatusInternalServerError, "service", err)
	}
}

func userIDFromVars(w http.ResponseWriter, r *http.Request) (int, bool) {
	raw := mux.Vars(r)["id"]
	id, err := strconv.Atoi(raw)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "id должен быть положительным целым числом")
		return 0, false
	}
	return id, true
}

func (h *UserHandler) respond(w http.ResponseWriter, r *http.Request, status int, v any) {
	if err := writeJSON(w, status, v); err != nil {
		h.Errors.Report("encode-response", err, r.Method+" "+r.URL.Path)
	}
}

// List — GET /api/users.
// Аудит намеренно пишется только для мутирующих операций: под нагрузкой
// десятки тысяч GET/с не должны превращаться в десятки тысяч строк лога.
func (h *UserHandler) List(w http.ResponseWriter, r *http.Request) {
	h.respond(w, r, http.StatusOK, h.Users.List())
}

// Get — GET /api/users/{id}.
func (h *UserHandler) Get(w http.ResponseWriter, r *http.Request) {
	id, ok := userIDFromVars(w, r)
	if !ok {
		return
	}
	u, err := h.Users.Get(id)
	if err != nil {
		h.classifyServiceError(w, r, err)
		return
	}
	h.respond(w, r, http.StatusOK, u)
}

// Create — POST /api/users.
func (h *UserHandler) Create(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1 MiB — защита от гигантских тел
	var u models.User
	if err := json.NewDecoder(r.Body).Decode(&u); err != nil {
		h.fail(w, r, http.StatusBadRequest, "decode", err)
		return
	}

	saved, err := h.Users.Create(u)
	if err != nil {
		h.classifyServiceError(w, r, err)
		return
	}

	// Асинхронные побочные эффекты — ПОСЛЕ присвоения ID (фикс бага ID=0 из ТЗ).
	h.Audit.Log("CREATE", saved.ID, "email="+saved.Email)
	h.Notify.Enqueue(saved.ID, saved.Email, "ваш профиль создан")

	w.Header().Set("Location", "/api/users/"+strconv.Itoa(saved.ID))
	h.respond(w, r, http.StatusCreated, saved)
}

// Update — PUT /api/users/{id} (полная замена).
func (h *UserHandler) Update(w http.ResponseWriter, r *http.Request) {
	id, ok := userIDFromVars(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var u models.User
	if err := json.NewDecoder(r.Body).Decode(&u); err != nil {
		h.fail(w, r, http.StatusBadRequest, "decode", err)
		return
	}

	saved, err := h.Users.Update(id, u)
	if err != nil {
		h.classifyServiceError(w, r, err)
		return
	}

	h.Audit.Log("UPDATE", saved.ID, "email="+saved.Email)
	h.Notify.Enqueue(saved.ID, saved.Email, "данные профиля обновлены")

	h.respond(w, r, http.StatusOK, saved)
}

// Delete — DELETE /api/users/{id}.
func (h *UserHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id, ok := userIDFromVars(w, r)
	if !ok {
		return
	}
	u, err := h.Users.Get(id)
	if err != nil {
		h.classifyServiceError(w, r, err)
		return
	}
	if err := h.Users.Delete(id); err != nil {
		h.classifyServiceError(w, r, err)
		return
	}

	h.Audit.Log("DELETE", id, "email="+u.Email)
	h.Notify.Enqueue(id, u.Email, "ваш профиль удалён")

	w.WriteHeader(http.StatusNoContent)
}
