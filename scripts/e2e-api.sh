#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

BASE_URL="${E2E_BASE_URL:-http://127.0.0.1:18080}"
HTTP_ADDR="${E2E_HTTP_ADDR:-127.0.0.1:18080}"
LOG_DIR="${E2E_LOG_DIR:-$ROOT/.e2e}"
SERVER_LOG="$LOG_DIR/server.log"
SERVER_PID=""

mkdir -p "$LOG_DIR"

cleanup() {
  if [[ -n "$SERVER_PID" ]] && kill -0 "$SERVER_PID" 2>/dev/null; then
    kill "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
  fi
}
trap cleanup EXIT

wait_for_postgres() {
  for _ in {1..60}; do
    if docker compose exec -T postgres pg_isready -U conference >/dev/null 2>&1; then
      return 0
    fi
    sleep 1
  done
  echo "postgres did not become ready" >&2
  return 1
}

wait_for_tcp() {
  local host="$1"
  local port="$2"
  local name="$3"
  for _ in {1..60}; do
    if (echo >"/dev/tcp/$host/$port") >/dev/null 2>&1; then
      return 0
    fi
    sleep 1
  done
  echo "$name did not open $host:$port" >&2
  return 1
}

wait_for_api() {
  for _ in {1..90}; do
    if curl -fsS "$BASE_URL/readyz" >/dev/null 2>&1; then
      return 0
    fi
    if [[ -n "$SERVER_PID" ]] && ! kill -0 "$SERVER_PID" 2>/dev/null; then
      echo "api server exited before readiness; log follows:" >&2
      tail -120 "$SERVER_LOG" >&2 || true
      return 1
    fi
    sleep 1
  done
  echo "api server did not become ready; log follows:" >&2
  tail -120 "$SERVER_LOG" >&2 || true
  return 1
}

if [[ "${E2E_SKIP_DOCKER:-0}" != "1" ]]; then
  docker compose up -d postgres redis livekit
  wait_for_postgres
  wait_for_tcp 127.0.0.1 7880 livekit
fi

cat >"$SERVER_LOG" <<EOF
e2e api server log
started_at=$(date -u +%Y-%m-%dT%H:%M:%SZ)
http_addr=$HTTP_ADDR
EOF

HTTP_ADDR="$HTTP_ADDR" \
CORS_ORIGINS="http://localhost:5173" \
DATABASE_URL="${DATABASE_URL:-postgres://conference:conference@localhost:5433/conference?sslmode=disable}" \
DATABASE_MAX_CONNS="${DATABASE_MAX_CONNS:-5}" \
JWT_SECRET="${JWT_SECRET:-e2e_jwt_secret_change_me_32_chars}" \
LIVEKIT_API_URL="${LIVEKIT_API_URL:-http://localhost:7880}" \
LIVEKIT_WS_URL="${LIVEKIT_WS_URL:-ws://localhost:7880}" \
LIVEKIT_API_KEY="${LIVEKIT_API_KEY:-APIconfdevkey}" \
LIVEKIT_API_SECRET="${LIVEKIT_API_SECRET:-confdevsecret_change_in_production_0123456789ab}" \
ROOM_EMPTY_TIMEOUT="${ROOM_EMPTY_TIMEOUT:-60}" \
ROOM_DEPARTURE_TIMEOUT="${ROOM_DEPARTURE_TIMEOUT:-5}" \
ROOM_MAX_PARTICIPANTS="${ROOM_MAX_PARTICIPANTS:-50}" \
AWS_ACCESS_KEY_ID="" \
AWS_SECRET_ACCESS_KEY="" \
S3_BUCKET="" \
TRANSCRIPTION_BASE_URL="" \
TRANSCRIPTION_API_KEY="" \
go run ./cmd/server >>"$SERVER_LOG" 2>&1 &
SERVER_PID="$!"

wait_for_api

E2E_BASE_URL="$BASE_URL" go test -tags=e2e ./e2e -count=1 -v
