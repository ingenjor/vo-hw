.PHONY: build run test race vet docker-build compose-up compose-down loadtest loadtest-post clean

build:
	go build -v -o bin/userservice .

run:
	go run .

test:
	go test -count=1 ./...

race:
	go test -race -count=1 ./...

vet:
	go vet ./...

docker-build:
	docker build -t go-microservice:latest .

compose-up:
	docker compose up --build -d

compose-down:
	docker compose down -v

# Нагрузочный тест из ТЗ (нужен wrk)
loadtest:
	wrk -t12 -c500 -d60s --latency http://localhost:8080/api/users

# Демонстрация rate limiter'а записей (ожидаются 429 сверх 1000 req/s)
loadtest-post:
	wrk -t4 -c100 -d10s -s scripts/post.lua http://localhost:8080/api/users

clean:
	rm -rf bin
