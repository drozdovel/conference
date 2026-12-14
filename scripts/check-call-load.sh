#!/usr/bin/env bash
# Fresh, private network. No production settings, host ports or existing databases.
set -euo pipefail
cd "$(dirname "$0")/.."
work=$(mktemp -d)
name="calls-probe-$(openssl rand -hex 6)"
cleanup() {
  docker rm -fv "$name-run" "$name-sfu" "$name-db" "$name-redis" >/dev/null 2>&1 || true
  docker network rm "$name" >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT
trap 'exit 130' INT TERM
docker run --rm --cpus=4 -e GOMAXPROCS=4 -v "$PWD:/src:ro" -w /src -v "$work:/out" \
  -v teachers-go-mod:/go/pkg/mod -v teachers-go-build:/root/.cache/go-build golang:1.27.5 \
  go test -tags=callload -c -o /out/probe ./internal/teachers
export LIVEKIT_API_SECRET="$(openssl rand -hex 32)" POSTGRES_PASSWORD="$(openssl rand -hex 18)"
cat > "$work/livekit.yaml" <<YAML
port: 7880
log_level: warn
rtc:
  tcp_port: 7881
  udp_port: 7882
  use_external_ip: false
redis:
  address: redis:6379
keys:
  probe: "$LIVEKIT_API_SECRET"
room:
  auto_create: false
  max_participants: 50
  departure_timeout: 20
YAML
docker network create --internal "$name" >/dev/null
docker run -d --name "$name-db" --network "$name" --network-alias db -e POSTGRES_PASSWORD postgres:18-alpine >/dev/null
docker run -d --name "$name-redis" --network "$name" --network-alias redis redis:7-alpine >/dev/null
docker run -d --name "$name-sfu" --network "$name" --network-alias livekit --memory=2g \
  -v "$work/livekit.yaml:/config.yaml:ro" livekit/livekit-server:v1.12.0 --config /config.yaml >/dev/null
docker run --rm --name "$name-run" --network "$name" --cpus=4 --memory=2g -e GOMAXPROCS=4 \
  -e LIVEKIT_API_SECRET -e POSTGRES_PASSWORD -v "$work:/out:ro" golang:1.27.5 \
  /out/probe -test.v -test.timeout=240s -test.run='^TestCallLoad'
