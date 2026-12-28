#!/usr/bin/env bash
# Each invocation gets its own Compose project, database and loopback ports.
set -euo pipefail
cd "$(dirname "$0")/.."
project="hh-test-$(openssl rand -hex 6)"
override=$(mktemp)
repo="$PWD"
compose=(docker compose --env-file .env.example -p "$project" -f docker-compose.yml -f "$override")
cleanup() {
  cd "$repo"
  "${compose[@]}" down -v --remove-orphans --rmi local
  rm -f "$override"
}
trap cleanup EXIT
cat > "$override" <<YAML
services:
  simulator:
    network_mode: service:backend
    build:
      context: .
      dockerfile_inline: |
        FROM golang:1.26-bookworm
        COPY backend/internal/httpapi/testdata/provider/main.go /src/main.go
        RUN go build -o /provider /src/main.go
        ENTRYPOINT ["/provider"]
  redis:
    ports: !reset []
  postgres:
    environment:
      POSTGRES_DB: helphive_test
    ports: !override ["127.0.0.1::5432"]
  backend:
    ports: !override ["127.0.0.1::8080", "127.0.0.1::9090"]
    environment: !override
      DATABASE_URL: postgres://postgres:postgres@postgres:5432/helphive_test?sslmode=disable
      JWT_SECRET: $(openssl rand -hex 32)
      SEED_DEMO_DATA: "true"
      REDIS_URL: redis://redis:6379
      METRICS_ADDR: ":9090"
      PORT: "8080"
      GEMINI_API_KEY: simulated
      GEMINI_API_BASE_URL: http://127.0.0.1:58095
      TWILIO_ALLOW_UNSIGNED: "true"
      DISPATCH_REMOTE_ROUTING: "true"
      ROUTING_ENGINE_URL: http://127.0.0.1:58095
YAML

"${compose[@]}" up -d --build
app="http://$("${compose[@]}" port backend 8080)"
metrics="http://$("${compose[@]}" port backend 9090)/metrics"
db=$("${compose[@]}" port postgres 5432)
for attempt in {1..60}; do
  if curl -fs --max-time 3 "$app/api/ready" >/dev/null; then
    break
  fi
  sleep 1
done
curl -fsS "$app/api/ready"
cd backend
HELPHIVE_TEST_DATABASE_URL="postgres://postgres:postgres@$db/postgres?sslmode=disable" go test -count=1 ./internal/postgres
HELPHIVE_E2E_URL="$app" HELPHIVE_E2E_PROVIDERS=true go test -count=1 -v -run '^TestMigrationE2E$' ./internal/httpapi
HELPHIVE_E2E_URL="$app" go test -run '^$' -bench '^BenchmarkTaskFeed$' -benchtime=3s -cpu=4 ./internal/httpapi
scrape=$(curl -fsS "$metrics")
grep -F 'helphive_http_requests_total{route="POST /api/login",status="200"}' <<< "$scrape"
grep -F 'helphive_http_requests_total{route="GET /dispatch/ws",status="101"}' <<< "$scrape"
grep -E '^helphive_redis_pool_hits_total [1-9]' <<< "$scrape"
grep -F 'helphive_redis_fallbacks_total 0' <<< "$scrape"
