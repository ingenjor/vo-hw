#!/usr/bin/env bash
# Функциональная проверка REST API и интеграции с S3 (curl).
# Запуск: ./scripts/api-demo.sh [base_url]   (по умолчанию http://localhost:8080)
set -u
BASE="${1:-http://localhost:8080}"

req() {
  local method="$1" path="$2" body="${3:-}"
  if [ -n "$body" ]; then
    echo "\$ curl -X $method $BASE$path -d '$body'"
    curl -s -o /tmp/resp.json -w "HTTP %{http_code}\n" -X "$method" \
      -H 'Content-Type: application/json' -d "$body" "$BASE$path"
  else
    echo "\$ curl -X $method $BASE$path"
    curl -s -o /tmp/resp.json -w "HTTP %{http_code}\n" -X "$method" "$BASE$path"
  fi
  if [ -s /tmp/resp.json ]; then cat /tmp/resp.json; echo; fi
  echo
}

echo "===== HEALTH & LIST ====="
req GET /healthz
req GET /api/users

echo "===== CRUD: CREATE -> GET -> UPDATE -> DELETE ====="
req POST /api/users '{"name":"Мария Смирнова","email":"maria@example.com"}'
req GET /api/users/4
req PUT /api/users/4 '{"name":"Мария Смирнова-Иванова","email":"maria.new@example.com"}'
req DELETE /api/users/4
req GET /api/users/4

echo "===== НЕГАТИВНЫЕ КЕЙСЫ (валидация и ошибки) ====="
req POST /api/users '{broken json'
req POST /api/users '{"name":"Bad Email","email":"not-an-email"}'
req POST /api/users '{"name":"Dup","email":"anna.ivanova@example.com"}'
req GET /api/users/abc
req GET /api/users/99999
req PATCH /api/users

echo "===== ИНТЕГРАЦИЯ С S3 (MinIO) ====="
req GET /api/integration/status
req POST /api/integration/backup
req GET /api/integration/backups

echo "===== МЕТРИКИ (фрагмент) ====="
echo "\$ curl -s $BASE/metrics | grep -E '^http_'"
curl -s "$BASE/metrics" | grep -E "^http_" | head -20
