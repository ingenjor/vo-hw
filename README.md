# go-microservice — высоконагруженный CRUD-микросервис на Go

Домашнее задание №2 (vo_HW): REST API пользователей, конкурентная обработка на
goroutines, Prometheus-метрики, rate limiting (1000 req/s), интеграция с
MinIO (S3), контейнеризация.

## Возможности

- **CRUD** `GET/POST /api/users`, `GET/PUT/DELETE /api/users/{id}` с валидацией
  (email, имя), уникальностью email (409), корректными кодами ответов.
- **Конкурентность**: пулы goroutine-воркеров для аудит-лога, уведомлений и
  обработки ошибок; неблокирующие buffered channels; graceful shutdown с
  дренажом очередей.
- **Метрики Prometheus** `/metrics`: RPS, latency-гистограмма, ошибки, 429,
  in-flight, аудит/уведомления, Go-рантайм.
- **Rate limiting** на `golang.org/x/time/rate`: записи — 1000 req/s (burst 5000),
  чтения — высокий лимит, чтобы не быть узким горлышком (режимы `writes/global/off`).
- **Интеграция с MinIO** (`minio-go`): резервные копии пользователей и выгрузка
  аудит-батчей в S3; graceful degradation при недоступности MinIO.
- **Docker**: multi-stage Dockerfile (статический бинарник, non-root, healthcheck),
  docker-compose со стендом app + MinIO + Prometheus.

## Структура

```
go-microservice/
├── main.go                      # сборка компонентов, роутинг, graceful shutdown
├── handlers/
│   ├── user_handler.go          # CRUD-обработчики
│   └── integration_handler.go   # endpoint'ы интеграции с S3
├── services/
│   ├── user_service.go          # потокобезопасное in-memory хранилище (RWMutex)
│   └── integration_service.go   # minio-go: backups + audit -> S3
├── models/
│   └── user.go                  # User + валидация
├── utils/
│   ├── logger.go                # AuditLogger / Notifier / ErrorReporter (worker pools)
│   └── rate_limiter.go          # token bucket + middleware
├── metrics/
│   └── prometheus.go            # метрики + middleware
├── scripts/
│   ├── api-demo.sh              # функциональная проверка curl'ом
│   ├── wrk-get.sh               # нагрузочный тест из ТЗ
│   └── post.lua                 # wrk-скрипт: флуд POST (демо 429)
├── tools/s3mock/                # DEV-мок S3 (gofakes3) для отладки без Docker
├── Dockerfile
├── Dockerfile.minio             # сборка MinIO из исходников (альтернатива)
├── docker-compose.yml
├── prometheus.yml
├── Makefile
└── go.mod / go.sum
```

## Быстрый старт

### Вариант 1 — Docker (рекомендуется)

```bash
docker compose up --build -d
curl http://localhost:8080/api/users
curl http://localhost:8080/metrics
# Prometheus: http://localhost:9090, MinIO console: http://localhost:9001
```

> **Про образ MinIO.** Вендор прекратил публикацию community-бинарников
> (dl.min.io → 410) и образов `minio/minio` на Docker Hub/Quay. В compose
> используется замороженный community-образ `bitnamilegacy/minio` (внутри —
> настоящий MinIO; переменные окружения и healthcheck проверены по содержимому
> образа). Альтернатива без сторонних образов — `Dockerfile.minio` (сборка
> из исходников, тег RELEASE.2025-04-22T22-12-26Z; нужно ≥4 GiB RAM на сборку).

### Вариант 2 — локально (Go 1.22+)

```bash
go build -v -o bin/userservice .
MINIO_ENDPOINT=localhost:9000 ./bin/userservice
# без MinIO сервис тоже работает (graceful degradation, интеграция -> 503)
```

### Вариант 3 — отладка без Docker и MinIO

```bash
go run ./tools/s3mock            # лёгкий S3-совместимый мок на :9100 (нужен Go 1.24+)
MINIO_ENDPOINT=localhost:9100 go run .
```

## Конфигурация (env)

| Переменная | По умолчанию | Назначение |
|---|---|---|
| `PORT` | `8080` | порт HTTP-сервера |
| `MINIO_ENDPOINT` | `localhost:9000` | адрес S3 (host:port) |
| `MINIO_ACCESS_KEY` / `MINIO_SECRET_KEY` | `minioadmin` | креды S3 |
| `MINIO_BUCKET` | `users-data` | бакет (создаётся автоматически) |
| `MINIO_USE_SSL` | `false` | TLS к S3 |
| `RATE_LIMIT_MODE` | `writes` | `writes` / `global` / `off` |
| `RATE_LIMIT_RPS` | `1000` | лимит записей (и глобальный в режиме global) |
| `RATE_LIMIT_BURST` | `5000` | burst лимитера |
| `READ_RATE_LIMIT_RPS` / `READ_RATE_LIMIT_BURST` | `100000` | лимит чтений в режиме writes |

## API

| Метод и путь | Успех | Ошибки |
|---|---|---|
| `GET /api/users` | 200, список | — |
| `GET /api/users/{id}` | 200 | 400 (id не число), 404 |
| `POST /api/users` | 201 + `Location` | 400 (JSON/валидация), 409 (email занят), 429 |
| `PUT /api/users/{id}` | 200 | 400, 404, 409, 429 |
| `DELETE /api/users/{id}` | 204 | 400, 404, 429 |
| `GET /api/integration/status` | 200 | — |
| `POST /api/integration/backup` | 201 | 503 (MinIO недоступен), 502, 429 |
| `GET /api/integration/backups` | 200 | 503, 502 |
| `GET /api/integration/backups/{name}` | 200 (JSON-файл) | 400 (имя), 404, 503 |
| `GET /metrics` | 200 (Prometheus) | — |
| `GET /healthz` | 200 | — |

Примеры:

```bash
curl -X POST localhost:8080/api/users -d '{"name":"Иван Иванов","email":"ivan@example.com"}'
curl localhost:8080/api/users/1
curl -X PUT localhost:8080/api/users/1 -d '{"name":"Иван Петров","email":"ivan.petrov@example.com"}'
curl -X DELETE localhost:8080/api/users/1
curl -X POST localhost:8080/api/integration/backup
./scripts/api-demo.sh            # полный прогон всех кейсов
```

## Rate limiting: почему режим `writes`

ТЗ требует лимитер 1000 req/s и одновременно wrk-тест чтения с RPS > 1000 и
0 ошибок. Глобальный лимитер 1000 req/s при флуде GET на быстром железе
корректно вернёт десятки тысяч 429 — тест будет измерять лимитер, а не сервис.
Поэтому применена дифференцированная политика (документированное решение):

- **записи** (POST/PUT/DELETE) — 1000 req/s, burst 5000 (дорогие и опасные при флуде);
- **чтения** (GET/HEAD) — 100 000 req/s (защита от аномального флуда, не узкое горлышко).

Режим `RATE_LIMIT_MODE=global` воспроизводит поведение примера из ТЗ
(единый лимит на всё). Демонстрация работы лимитера:

```bash
wrk -t4 -c100 -d10s -s scripts/post.lua http://localhost:8080/api/users
# ~249k запросов, ~238k ответов 429, принято ~11k ≈ 1000 req/s × 10 s + burst 5000
```

## Метрики

- `http_requests_total{method,endpoint,status}` — RPS: `sum(rate(http_requests_total[1m]))`
- `http_request_duration_seconds{method,endpoint}` — latency:
  `histogram_quantile(0.99, sum(rate(http_request_duration_seconds_bucket[1m])) by (le))`
- `http_errors_total{method,endpoint,status}` — ошибки: `sum(rate(http_errors_total[1m]))`
- `http_rate_limited_total`, `http_in_flight_requests`
- `audit_events_processed_total` / `audit_events_dropped_total` / `audit_batches_uploaded_total`
- `notifications_sent_total` / `notifications_dropped_total`
- стандартные `go_*` и `process_*`

Метка `endpoint` — шаблон маршрута (`/api/users/{id}`), а не сырой путь:
кардинальность меток не растёт с числом пользователей.

## Интеграция с MinIO

- При старте: `BucketExists` → `MakeBucket` (5-секундный таймаут). Недоступен —
  сервис работает без интеграции (endpoint'ы отвечают 503), в логе предупреждение.
- `POST /api/integration/backup` — снапшот пользователей → `backups/users-<ts>.json`.
- Аудит-воркеры батчат события и каждые 5 секунд (или по 100 событий) пишут
  `audit/<date>/audit-<ts>.jsonl` — запись в S3 не блокирует HTTP-ответы.
- Скачивание копий защищено whitelist-регуляркой имени (path traversal) и
  лимитом 32 MiB.

## Тесты

```bash
go test -count=1 ./...     # юнит-тесты: CRUD, валидация, 404/400/409/405,
go test -race ./...        # конкурентность, лимитер, метрики, аудит с реальным ID
go vet ./...
```

## Нагрузочное тестирование

```bash
wrk -t12 -c500 -d60s --latency http://localhost:8080/api/users   # параметры из ТЗ
curl -s http://localhost:8080/metrics | grep http_requests_total
```

Ожидания: RPS > 1000, 0 ошибок. Latency зависит от железа: по закону Литтла
при 500 соединениях и ~25k RPS средняя задержка ≈ 500/25000 ≈ 20 мс — это
физический предел данной конфигурации, а не overhead сервиса (p50 ≈ 12 мс,
чистая обработка ≈ 1–2 мс). Для avg < 10 мс при -c500 нужно > 50k RPS
(машина с 4–8+ ядрами). На 2-ядерном стенде помогло `GOMAXPROCS=1` для сервиса:
avg 49.7 → 24.2 мс, p99 345 → 73 мс (wrk и сервис перестают конкурировать за ядра).

Результаты прогонов и разбор — в отчёте (`report.docx`) и в `logs/`.
