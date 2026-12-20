// s3mock — ЛОКАЛЬНЫЙ DEV-ИНСТРУМЕНТ, не часть продакшен-сервиса.
//
// Лёгкий S3-совместимый сервер (gofakes3, in-memory) для проверки интеграции
// minio-go без Docker/MinIO: полезно в ограниченных песочницах и CI.
// В docker-compose.yml используется НАСТОЯЩИЙ MinIO — этот мок его не заменяет,
// а лишь повторяет тот же S3 API для локальной отладки.
//
// Запуск: go run ./tools/s3mock  (слушает :9100, переопределяется S3MOCK_ADDR)
package main

import (
	"log"
	"net/http"
	"os"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
)

func main() {
	addr := os.Getenv("S3MOCK_ADDR")
	if addr == "" {
		addr = ":9100"
	}
	backend := s3mem.New()
	faker := gofakes3.New(backend)
	log.Printf("s3mock (gofakes3, in-memory) слушает %s", addr)
	log.Fatal(http.ListenAndServe(addr, faker.Server()))
}
