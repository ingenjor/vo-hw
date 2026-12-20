# syntax=docker/dockerfile:1
# ---- Стадия сборки: полный Go-тулчейн, кэширование зависимостей ----
FROM golang:1.23-alpine AS build
WORKDIR /src

# Сначала только манифесты — слой go mod download кэшируется,
# пока не меняются go.mod/go.sum.
COPY go.mod go.sum ./
RUN go mod download

COPY . .
# Статический бинарник без CGO — работает в минимальном рантайм-образе.
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/userservice .

# ---- Стадия рантайма: минимальный образ, non-root ----
FROM alpine:3.20
RUN apk add --no-cache ca-certificates wget \
    && adduser -D -u 10001 appuser
COPY --from=build /out/userservice /usr/local/bin/userservice

USER appuser
EXPOSE 8080
ENV PORT=8080

HEALTHCHECK --interval=10s --timeout=3s --start-period=5s --retries=5 \
    CMD wget -qO- http://127.0.0.1:8080/healthz >/dev/null || exit 1

ENTRYPOINT ["userservice"]
