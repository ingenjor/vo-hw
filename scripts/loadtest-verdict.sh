#!/usr/bin/env bash
# Нагрузочный тест по ТЗ с автотюнингом под слабую машину и вердиктом по критериям.
#
#   ./scripts/loadtest-verdict.sh [base_url]
#
# Что делает:
#  1) определяет число ядер; при >=4 ядрах делит их: половина — сервису
#     (GOMAXPROCS + cpuset контейнера), половина — wrk (taskset);
#  2) запускает wrk -t12 -c500 -d60s --latency (параметры из ТЗ);
#  3) парсит результат и печатает вердикт: RPS > 1000, avg < 10 мс, 0 ошибок;
#  4) если latency не прошла — объясняет нижнюю границу по закону Литтла.
set -uo pipefail
cd "$(dirname "$0")/.."
BASE="${1:-http://localhost:8080}"
CORES=$(nproc)
LOG=logs/verdict-wrk.log
mkdir -p logs

echo "== Ядер: $CORES =="
WRK=(wrk -t12 -c500 -d60s --latency "$BASE/api/users")

if command -v docker >/dev/null 2>&1 && docker compose ps -q app >/dev/null 2>&1 \
   && [ -n "$(docker compose ps -q app 2>/dev/null)" ]; then
  CID=$(docker compose ps -q app)
  if [ "$CORES" -ge 4 ]; then
    HALF=$((CORES / 2))
    echo "== Тюнинг: сервису GOMAXPROCS=$HALF и ядра 0-$((HALF-1)), wrk — ядра $HALF-$((CORES-1)) =="
    GOMAXPROCS=$HALF docker compose up -d app >/dev/null 2>&1
    docker update --cpuset-cpus "0-$((HALF-1))" "$CID" >/dev/null 2>&1 || true
    WRK=(taskset -c "$HALF-$((CORES-1))" wrk -t12 -c500 -d60s --latency "$BASE/api/users")
  else
    echo "== Мало ядер: сервису GOMAXPROCS=1 (wrk и сервис не делят одно ядро) =="
    GOMAXPROCS=1 docker compose up -d app >/dev/null 2>&1
  fi
  sleep 3
else
  echo "== Docker-стенд не обнаружен — тест по нативному сервису =="
  if [ "$CORES" -le 2 ]; then
    echo "   подсказка: запускайте сервис с GOMAXPROCS=1 (проверено: p99 345 -> 73 мс)"
  fi
fi

echo "== wrk -t12 -c500 -d60s --latency =="
"${WRK[@]}" 2>&1 | tee "$LOG"

echo
echo "== ВЕРДИКТ ПО КРИТЕРИЯМ ТЗ =="
awk '
function toms(v) {
  if (v ~ /us$/) { sub(/us$/, "", v); return v / 1000 }
  if (v ~ /ms$/) { sub(/ms$/, "", v); return v + 0 }
  if (v ~ /s$/)  { sub(/s$/, "", v); return v * 1000 }
  return v + 0
}
/Latency/ && !seen { avg = toms($2); seen = 1 }
/Requests\/sec:/ { rps = $2 }
/Non-2xx or 3xx responses/ { non2xx = $NF }
/Socket errors/ { sockerr = 1 }
END {
  ok_rps = (rps > 1000)
  ok_lat = (avg < 10)
  ok_err = (non2xx == 0 && sockerr == 0)
  printf "RPS > 1000:        %s  (%.0f req/s)\n", ok_rps ? "PASS" : "FAIL", rps
  printf "avg latency <10ms: %s  (%.2f ms)\n", ok_lat ? "PASS" : "FAIL", avg
  printf "0 ошибок:          %s\n", ok_err ? "PASS" : "FAIL"
  printf "Нижняя граница avg по закону Литтла: 500 / %.0f = %.1f ms\n", rps, 500 / rps * 1000
  if (ok_rps && ok_lat && ok_err) print "ИТОГ: 4/4 по критерию 3 — скриншотьте вывод wrk."
  else {
    print "ИТОГ: критерий 3 формально не закрыт на этом железе."
    if (!ok_lat) {
      print "Причина: при 500 соединениях avg < 10 мс требует > 50000 RPS."
      print "Варианты: (1) машина с более быстрым/большим CPU; (2) VPS 4-8 vCPU"
      print "в облаке на час (десятки рублей); (3) честный отчёт с анализом Литтла."
    }
  }
}' "$LOG"
