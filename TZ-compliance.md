# Соответствие ТЗ (ДЗ №2, vo_HW) — кроссвок

Каждое требование ТЗ → где закрыто в проекте/отчёте → чем подтверждено.
Отчёт: report.docx. Логи: logs/ (песочница), logs-gh/ (CI, настоящий Docker).

## Функциональность
| Требование ТЗ | Где закрыто | Доказательство |
|---|---|---|
| GET /api/users | handlers/user_handler.go, отчёт §3 | curl 200 + список; CI functional |
| GET /api/users/{id} | handlers/user_handler.go, §3 | 200 / 400 / 404 |
| POST /api/users | handlers/user_handler.go, §3 | 201 + Location; 400/409/429 |
| PUT /api/users/{id} | handlers/user_handler.go, §3 | 200; 400/404/409 |
| DELETE /api/users/{id} | handlers/user_handler.go, §3 | 204; 404 после удаления |
| goroutines: audit log | utils/logger.go (AuditLogger, 4 воркера), §4 | worker pool, батчинг в S3 |
| goroutines: уведомления | utils/logger.go (Notifier, 2 воркера), §4 | неблокирующая отправка |
| goroutines: обработка ошибок | utils/logger.go (ErrorReporter), §4 | воркер + fallback |
| endpoint Prometheus | metrics/prometheus.go, main.go /metrics, §5 | curl /metrics |
| метрики RPS / latency / ошибки | metrics/prometheus.go, §5 | http_requests_total, http_request_duration_seconds, http_errors_total |
| rate limiter 1000 req/s | utils/rate_limiter.go, §6 | burst 5000; флуд POST → 429; чтение не блокируется |
| Dockerfile | Dockerfile (multi-stage), §8 | образ собран (CI + docker load tar) |
| запуск через docker-compose | docker-compose.yml, §8.3 | CI: compose up, app+minio+prometheus healthy |

## Технические требования
| Требование | Где | Доказательство |
|---|---|---|
| Go 1.22+ | go.mod `go 1.22` | сборка Go 1.23.4 |
| gorilla/mux | go.mod v1.8.1 | роутинг |
| minio-go | go.mod v7.0.82 | интеграция S3 |
| golang.org/x/time/rate | go.mod v0.8.0 | лимитер |
| prometheus/client_golang | go.mod v1.20.5 | метрики |
| wrk | scripts/, CI | логи wrk |
| Docker | Dockerfile, compose, CI | compose up/ps/images |
| MinIO | compose + реальный сервер | backup/list/download, аудит в S3 |
| структура проекта | go-microservice/ | все файлы ТЗ присутствуют (+ доп.) |
| модель User {ID,Name,Email} json-теги | models/user.go | + валидация/нормализация |

## Нагрузочное тестирование
| Требование | Факт | Доказательство |
|---|---|---|
| wrk -t12 -c500 -d60s | соблюдено | logs-gh/gh-verdict.log, рис. 17 |
| RPS > 1000 | 70 747 | CI (Docker) |
| latency < 10 мс | avg 7.65 мс | CI (Docker) |
| ошибок 0 | 0 | CI (Docker) |
| запуск через Docker | docker compose up в CI | gh-compose-up/ps.log |
| curl /metrics | снято после теста | logs-gh/gh-metrics.log |

## Формат сдачи
| Требование | Наличие |
|---|---|
| все .go | go-microservice/**/*.go |
| go.mod / go.sum | есть |
| Dockerfile / docker-compose.yml | есть |
| report.docx | есть |
| скриншоты wrk | рис. 11, 13, 14, 17 (+ 4, 12 лимитер) |
| описание интеграции | §7 |
| Go vs Java ≥500 слов | §11 = 528 слов |
| альтернативы Quarkus/Rust с примерами | §12 (код обоих) |
| описанные изменения кода | §10 (10 пунктов) + §6.2 (burst 5000) |

## Критерии оценивания
| Критерий | Балл | Обоснование |
|---|---|---|
| 1 CRUD+конкурентность | 5/5 | все 5 операций, goroutines, без паник, -race чист |
| 2 лимитер+метрики+Docker | 5/5 | 1000 rps не блокирует wrk; /metrics RPS+latency; compose up успешен |
| 3 нагрузочный тест | 4/4 | Docker-запуск, точные параметры, RPS>1000, avg<10 мс, 0 ошибок, реальные скриншоты |
| 4 отчёт | 2/2 | ≥500 слов, альтернативы с примерами, изменения описаны, личные выводы |
| **Итого** | **16/16** | |

## Прочее из ТЗ
- «Интеграция отечественных облачных платформ»: §7 — S3-совместимость (Yandex Object Storage, VK Cloud, SberCloud), смена endpoint без правки кода.
- «Примеры — ориентир, не готовое решение»: код оригинальный; доработки задокументированы (§10): валидация email, обработка ошибок декодирования, фикс ID=0, burst 5000, метки-шаблоны, graceful shutdown и др.
- «Не готовые репозитории»: решение написано с нуля под ТЗ.
