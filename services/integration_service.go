package services

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"go-microservice/models"
	"go-microservice/utils"
)

// IntegrationConfig — параметры подключения к S3-совместимому хранилищу.
type IntegrationConfig struct {
	Endpoint  string // host:port, например localhost:9000 или minio:9000
	AccessKey string
	SecretKey string
	Bucket    string
	UseSSL    bool
}

// IntegrationService — интеграция с MinIO (minio-go):
//   - резервные копии списка пользователей (backups/users-<ts>.json);
//   - выгрузка батчей аудит-лога (audit/<date>/audit-<ts>.jsonl).
//
// Graceful degradation: если MinIO недоступен при старте, сервис НЕ падает —
// CRUD и метрики продолжают работать, интеграционные endpoint'ы отвечают 503.
type IntegrationService struct {
	client   *minio.Client
	bucket   string
	endpoint string
	enabled  bool
}

// Compile-time проверка, что сервис реализует utils.AuditSink.
var _ utils.AuditSink = (*IntegrationService)(nil)

func NewIntegrationService(cfg IntegrationConfig) *IntegrationService {
	s := &IntegrationService{bucket: cfg.Bucket, endpoint: cfg.Endpoint}

	client, err := minio.New(cfg.Endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure: cfg.UseSSL,
	})
	if err != nil {
		log.Printf("[MINIO] не удалось создать клиент: %v — интеграция отключена (graceful degradation)", err)
		return s
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	exists, err := client.BucketExists(ctx, cfg.Bucket)
	if err != nil {
		log.Printf("[MINIO] %s недоступен: %v — интеграция отключена (graceful degradation)", cfg.Endpoint, err)
		return s
	}
	if !exists {
		if err := client.MakeBucket(ctx, cfg.Bucket, minio.MakeBucketOptions{}); err != nil {
			log.Printf("[MINIO] не удалось создать бакет %s: %v — интеграция отключена", cfg.Bucket, err)
			return s
		}
		log.Printf("[MINIO] бакет %q создан", cfg.Bucket)
	}

	s.client = client
	s.enabled = true
	log.Printf("[MINIO] подключено: endpoint=%s bucket=%s ssl=%v", cfg.Endpoint, cfg.Bucket, cfg.UseSSL)
	return s
}

func (s *IntegrationService) Enabled() bool    { return s.enabled }
func (s *IntegrationService) Endpoint() string { return s.endpoint }
func (s *IntegrationService) Bucket() string   { return s.bucket }

// PersistAudit реализует utils.AuditSink: батч аудита -> объект MinIO (JSON Lines).
// Вызывается из воркеров AuditLogger, т.е. запись в S3 не блокирует HTTP-ответы.
func (s *IntegrationService) PersistAudit(ctx context.Context, batch []utils.AuditEvent) error {
	if !s.enabled {
		return nil
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	for _, e := range batch {
		if err := enc.Encode(e); err != nil {
			return fmt.Errorf("marshal audit: %w", err)
		}
	}
	name := fmt.Sprintf("audit/%s/audit-%d.jsonl", time.Now().UTC().Format("2006-01-02"), time.Now().UnixNano())
	_, err := s.client.PutObject(ctx, s.bucket, name, bytes.NewReader(buf.Bytes()), int64(buf.Len()),
		minio.PutObjectOptions{ContentType: "application/x-ndjson"})
	if err != nil {
		return fmt.Errorf("put audit object: %w", err)
	}
	return nil
}

// BackupInfo — метаданные резервной копии.
type BackupInfo struct {
	Name         string    `json:"name"`
	Size         int64     `json:"size"`
	LastModified time.Time `json:"last_modified"`
}

// BackupUsers сериализует список пользователей и кладёт в MinIO.
func (s *IntegrationService) BackupUsers(ctx context.Context, users []models.User) (BackupInfo, error) {
	data, err := json.MarshalIndent(users, "", "  ")
	if err != nil {
		return BackupInfo{}, fmt.Errorf("marshal users: %w", err)
	}
	name := fmt.Sprintf("users-%s.json", time.Now().UTC().Format("20060102T150405"))
	_, err = s.client.PutObject(ctx, s.bucket, "backups/"+name, bytes.NewReader(data), int64(len(data)),
		minio.PutObjectOptions{ContentType: "application/json"})
	if err != nil {
		return BackupInfo{}, fmt.Errorf("put backup object: %w", err)
	}
	return BackupInfo{Name: name, Size: int64(len(data)), LastModified: time.Now().UTC()}, nil
}

// ListBackups перечисляет резервные копии в бакете.
func (s *IntegrationService) ListBackups(ctx context.Context) ([]BackupInfo, error) {
	out := make([]BackupInfo, 0)
	for obj := range s.client.ListObjects(ctx, s.bucket, minio.ListObjectsOptions{Prefix: "backups/", Recursive: true}) {
		if obj.Err != nil {
			return nil, obj.Err
		}
		out = append(out, BackupInfo{
			Name:         strings.TrimPrefix(obj.Key, "backups/"),
			Size:         obj.Size,
			LastModified: obj.LastModified,
		})
	}
	return out, nil
}

// GetBackup скачивает резервную копию (не более 32 MiB — защита от OOM).
func (s *IntegrationService) GetBackup(ctx context.Context, name string) ([]byte, error) {
	obj, err := s.client.GetObject(ctx, s.bucket, "backups/"+name, minio.GetObjectOptions{})
	if err != nil {
		return nil, err
	}
	defer obj.Close()
	data, err := io.ReadAll(io.LimitReader(obj, 32<<20))
	if err != nil {
		return nil, err
	}
	return data, nil
}
