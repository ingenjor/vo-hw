#!/usr/bin/env bash
# Полное воспроизведение проверок на машине с Docker (сценарий «на 16/16»).
# Запуск: ./scripts/reproduce-docker.sh
# Результат: свежие логи в logs/ (docker-*.log) + скриншоты терминала для отчёта.
set -euo pipefail
cd "$(dirname "$0")/.."
mkdir -p logs

echo "== 1. Сборка и запуск стенда (docker compose up) =="
docker compose up --build -d

echo "== 2. Ожидание готовности сервиса =="
for i in $(seq 1 60); do
  if curl -sf http://localhost:8080/healthz >/dev/null 2>&1; then break; fi
  sleep 2
done
curl -s http://localhost:8080/healthz; echo

echo "== 3. Функциональная проверка CRUD и интеграции =="
./scripts/api-demo.sh | tee logs/docker-functional.log

echo "== 4. ОСНОВНОЙ нагрузочный тест (параметры из ТЗ) =="
wrk -t12 -c500 -d60s --latency http://localhost:8080/api/users | tee logs/docker-wrk-60s.log

echo "== 5. Снимок метрик после нагрузки =="
curl -s http://localhost:8080/metrics \
  | grep -E '^(http_requests_total|http_errors_total|http_rate_limited_total|go_goroutines|process_resident_memory_bytes)' \
  | tee logs/docker-metrics.log

echo "== 6. Демонстрация rate limiter (флуд POST, ожидаются 429 сверх лимита) =="
wrk -t4 -c100 -d10s -s scripts/post.lua http://localhost:8080/api/users | tee logs/docker-wrk-post.log

echo "== 7. Доказательства запуска в контейнерах =="
docker compose ps | tee logs/docker-compose-ps.log
docker compose logs app 2>&1 | head -20 | tee logs/docker-app-start.log

echo
echo "Готово. Для отчёта сделайте скриншоты вывода шагов 4 и 6 (или пришлите logs/ —"
echo "отчёт будет перегенерирован с Docker-результатами)."
echo "Ориентир для 16/16: RPS > 1000 (ожидается 50k+ на 6-8 ядрах), avg latency < 10 мс, 0 ошибок."
