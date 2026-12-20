-- Lua-скрипт для wrk: флуд POST /api/users уникальными телами.
-- Демонстрирует работу rate limiter'а записей (1000 req/s, burst 5000):
-- сверх лимита сервис отвечает 429 (в отчёте wrk — "Non-2xx or 3xx responses").
--
-- Запуск: wrk -t4 -c100 -d10s -s scripts/post.lua http://localhost:8080/api/users

local tid = 0
local seq = 0

function setup(thread)
   thread:set("tid", tid)
   tid = tid + 1
end

function init(args)
   seq = 0
end

function request()
   seq = seq + 1
   local body = string.format(
      '{"name":"Load User %d-%d","email":"load-%d-%d@example.com"}',
      tid, seq, tid, seq)
   return wrk.format("POST", "/api/users", {["Content-Type"] = "application/json"}, body)
end
