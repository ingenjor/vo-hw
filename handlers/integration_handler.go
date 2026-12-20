package handlers

import (
	"net/http"
	"regexp"
	"time"

	"github.com/gorilla/mux"
	"github.com/minio/minio-go/v7"

	"go-microservice/services"
	"go-microservice/utils"
)

// IntegrationHandler — endpoint'ы интеграции с MinIO:
//
//	GET  /api/integration/status        — состояние подключения
//	POST /api/integration/backup        — снапшот пользователей в S3
//	GET  /api/integration/backups       — список резервных копий
//	GET  /api/integration/backups/{name} — скачивание копии
type IntegrationHandler struct {
	Integration *services.IntegrationService
	Users       *services.UserService
	Audit       *utils.AuditLogger
	Errors      *utils.ErrorReporter
}

// backupNameRe — whitelist имён объектов: защита от path traversal
// (например, ../../audit/...) при скачивании.
var backupNameRe = regexp.MustCompile(`^users-[0-9]{8}T[0-9]{6}\.json$`)

func (h *IntegrationHandler) requireMinIO(w http.ResponseWriter) bool {
	if !h.Integration.Enabled() {
		writeError(w, http.StatusServiceUnavailable, "MinIO недоступен: интеграция отключена (graceful degradation)")
		return false
	}
	return true
}

// Status — GET /api/integration/status.
func (h *IntegrationHandler) Status(w http.ResponseWriter, r *http.Request) {
	h.respond(w, r, http.StatusOK, map[string]any{
		"enabled":  h.Integration.Enabled(),
		"endpoint": h.Integration.Endpoint(),
		"bucket":   h.Integration.Bucket(),
	})
}

// Backup — POST /api/integration/backup.
func (h *IntegrationHandler) Backup(w http.ResponseWriter, r *http.Request) {
	if !h.requireMinIO(w) {
		return
	}
	ctx, cancel := contextWithTimeout(r, 15*time.Second)
	defer cancel()

	users := h.Users.List()
	info, err := h.Integration.BackupUsers(ctx, users)
	if err != nil {
		h.Errors.Report("backup", err, "users="+itoa(len(users)))
		writeError(w, http.StatusBadGateway, "не удалось записать резервную копию в MinIO: "+err.Error())
		return
	}

	h.Audit.Log("BACKUP", 0, "object="+info.Name)
	h.respond(w, r, http.StatusCreated, map[string]any{
		"object": info.Name,
		"size":   info.Size,
		"users":  len(users),
	})
}

// ListBackups — GET /api/integration/backups.
func (h *IntegrationHandler) ListBackups(w http.ResponseWriter, r *http.Request) {
	if !h.requireMinIO(w) {
		return
	}
	ctx, cancel := contextWithTimeout(r, 15*time.Second)
	defer cancel()

	list, err := h.Integration.ListBackups(ctx)
	if err != nil {
		h.Errors.Report("list-backups", err, "")
		writeError(w, http.StatusBadGateway, "не удалось получить список копий: "+err.Error())
		return
	}
	h.respond(w, r, http.StatusOK, list)
}

// GetBackup — GET /api/integration/backups/{name}.
func (h *IntegrationHandler) GetBackup(w http.ResponseWriter, r *http.Request) {
	name := mux.Vars(r)["name"]
	if !backupNameRe.MatchString(name) {
		writeError(w, http.StatusBadRequest, "недопустимое имя резервной копии")
		return
	}
	if !h.requireMinIO(w) {
		return
	}
	ctx, cancel := contextWithTimeout(r, 30*time.Second)
	defer cancel()

	data, err := h.Integration.GetBackup(ctx, name)
	if err != nil {
		if minio.ToErrorResponse(err).Code == "NoSuchKey" {
			writeError(w, http.StatusNotFound, "резервная копия не найдена")
			return
		}
		h.Errors.Report("get-backup", err, name)
		writeError(w, http.StatusBadGateway, "не удалось скачать копию: "+err.Error())
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(data); err != nil {
		h.Errors.Report("write-backup", err, name)
	}
}

func (h *IntegrationHandler) respond(w http.ResponseWriter, r *http.Request, status int, v any) {
	if err := writeJSON(w, status, v); err != nil {
		h.Errors.Report("encode-response", err, r.Method+" "+r.URL.Path)
	}
}
