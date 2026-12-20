#!/usr/bin/env bash
# Нагрузочный тест чтения — параметры из ТЗ: -t12 -c500 -d60s.
# Запуск: ./scripts/wrk-get.sh [base_url]
set -eu
BASE="${1:-http://localhost:8080}"
wrk -t12 -c500 -d60s --latency "$BASE/api/users"
