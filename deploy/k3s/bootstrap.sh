#!/usr/bin/env bash
set -euo pipefail
umask 077
cd "$(dirname "$0")"

export MEDIA_NODE=${1:?Pass the K3s node hosting public WebRTC media}
media_ip=${2:?Pass its public IPv4 address}
[[ $MEDIA_NODE =~ ^[a-z][a-z0-9.-]+$ && $media_ip =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}$ ]]

temp=$(mktemp -d)
trap 'rm -rf "$temp"' EXIT
kube=(k3s kubectl)
platform=("${kube[@]}" -n platform)
"${kube[@]}" get node "$MEDIA_NODE" >/dev/null

namespace() {
  "${kube[@]}" create namespace "$1" --dry-run=client -o yaml | "${kube[@]}" apply -f -
}

secret_value() {
  "${kube[@]}" -n "$1" get secret "$2" -o "jsonpath={.data.$3}" | base64 -d
}

apply_secret() {
  "${kube[@]}" -n "$1" create secret generic "$2" --from-env-file="$3" --dry-run=client -o yaml |
    "${kube[@]}" -n "$1" apply --server-side -f -
}

s3_endpoint=http://minio.platform.svc.cluster.local:9000
environments=(beta production)
if [[ $# -ge 3 ]]; then environments=("$3"); fi
for environment in "${environments[@]}"; do
  source ./environment.sh "$environment"
  app=("${kube[@]}" -n "$APP_NAMESPACE")
  media=("${kube[@]}" -n "$MEDIA_NAMESPACE")
  namespace "$APP_NAMESPACE"
  namespace "$MEDIA_NAMESPACE"
  "${kube[@]}" label namespace "$APP_NAMESPACE" platform-s3=true --overwrite
  "${kube[@]}" label namespace "$MEDIA_NAMESPACE" platform-s3=true platform-redis- --overwrite

  if [[ -z $("${media[@]}" get secret livekit-environment-credentials --ignore-not-found -o name) ]]; then
    printf 'API_KEY=lk_%s\nAPI_SECRET=%s\nREDIS_PASSWORD=%s\n' \
      "$(openssl rand -hex 12)" "$(openssl rand -hex 32)" "$(openssl rand -hex 32)" > "$temp/media.env"
    apply_secret "$MEDIA_NAMESPACE" livekit-environment-credentials "$temp/media.env"
  fi
  livekit_key=$(secret_value "$MEDIA_NAMESPACE" livekit-environment-credentials API_KEY)
  livekit_secret=$(secret_value "$MEDIA_NAMESPACE" livekit-environment-credentials API_SECRET)
  redis_password=$(secret_value "$MEDIA_NAMESPACE" livekit-environment-credentials REDIS_PASSWORD)
  redis_address=media-redis:6379
  cat > "$temp/redis.conf" <<CONF
save ""
appendonly no
requirepass $redis_password
CONF
  cat > "$temp/livekit.yaml" <<YAML
port: 7880
log_level: info
rtc:
  tcp_port: $MEDIA_TCP_PORT
  udp_port: $MEDIA_UDP_PORT
  node_ip: $media_ip
  use_external_ip: false
redis:
  address: $redis_address
  password: "$redis_password"
keys:
  $livekit_key: "$livekit_secret"
webhook:
  api_key: $livekit_key
  urls:
    - http://conference-api.$APP_NAMESPACE.svc.cluster.local/api/v1/media/webhook
room:
  auto_create: false
  empty_timeout: 300
  departure_timeout: 20
  max_participants: 50
YAML
  cat > "$temp/egress.yaml" <<YAML
redis:
  address: $redis_address
  password: "$redis_password"
api_key: $livekit_key
api_secret: "$livekit_secret"
ws_url: ws://livekit:7880
insecure: true
health_port: 8081
cpu_cost:
  track_composite_cpu_cost: 1.0
  track_cpu_cost: 0.2
logging:
  level: info
YAML
  for component in livekit egress; do
    "${media[@]}" create secret generic "$component-config" --from-file="$temp/$component.yaml" --dry-run=client -o yaml |
      "${media[@]}" apply --server-side -f -
  done
  "${media[@]}" create secret generic media-redis-config --from-file="$temp/redis.conf" --dry-run=client -o yaml |
    "${media[@]}" apply --server-side -f -

  database=${APP_NAMESPACE//-/_}
  owner="${database}_app"
  role="${database}_runtime"
  bucket="$APP_NAMESPACE-recordings"
  s3_user="$APP_NAMESPACE-recordings"
  if [[ -z $("${app[@]}" get secret conference-runtime --ignore-not-found -o name) ]]; then
    s3_password=$(openssl rand -hex 32)
    calls_token=$(openssl rand -hex 32)
    webhook_token=$(openssl rand -hex 32)
  else
    s3_password=$(secret_value "$APP_NAMESPACE" conference-runtime S3_SECRET_KEY)
    calls_token=$(secret_value "$APP_NAMESPACE" conference-runtime APP_CALLS_TOKEN)
    webhook_token=$(secret_value "$APP_NAMESPACE" conference-runtime APP_CALLS_WEBHOOK_TOKEN)
  fi
  if [[ -z $("${app[@]}" get secret conference-migration --ignore-not-found -o name) ]]; then
    owner_password=$(openssl rand -hex 32)
    printf 'DATABASE_URL=postgresql://%s:%s@postgres.platform.svc.cluster.local:5432/%s\n' \
      "$owner" "$owner_password" "$database" > "$temp/migration.env"
    apply_secret "$APP_NAMESPACE" conference-migration "$temp/migration.env"
  fi
  database_url=$(secret_value "$APP_NAMESPACE" conference-migration DATABASE_URL)
  [[ $database_url =~ ^postgresql://[a-z_]+:([a-f0-9]{64})@ ]]
  owner_password=${BASH_REMATCH[1]}

  if [[ -z $("${app[@]}" get secret conference-render --ignore-not-found -o name) ]]; then
    database_password=$(openssl rand -hex 32)
  else
    database_url=$(secret_value "$APP_NAMESPACE" conference-render DATABASE_URL)
    [[ $database_url =~ ^postgresql://[a-z_]+:([a-f0-9]{64})@ ]]
    database_password=${BASH_REMATCH[1]}
  fi
  cat > "$temp/render.env" <<ENV
DATABASE_URL=postgresql://$role:$database_password@postgres.platform.svc.cluster.local:5432/$database
S3_ACCESS_KEY=$s3_user
S3_SECRET_KEY=$s3_password
ENV
  apply_secret "$APP_NAMESPACE" conference-render "$temp/render.env"
  cp "$temp/render.env" "$temp/app.env"
  cat >> "$temp/app.env" <<ENV
APP_CALLS_TOKEN=$calls_token
APP_CALLS_WEBHOOK_TOKEN=$webhook_token
LIVEKIT_API_KEY=$livekit_key
LIVEKIT_API_SECRET=$livekit_secret
ENV
  apply_secret "$APP_NAMESPACE" conference-runtime "$temp/app.env"

  "${platform[@]}" exec -i postgres-0 -- psql -X -U postgres -v ON_ERROR_STOP=1 -d postgres <<SQL
SELECT 'CREATE ROLE "$owner" LOGIN' WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = '$owner') \gexec
ALTER ROLE "$owner" PASSWORD '$owner_password';
SELECT 'CREATE ROLE "$role" LOGIN' WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = '$role') \gexec
ALTER ROLE "$role" PASSWORD '$database_password';
SELECT 'CREATE DATABASE "$database" OWNER "$owner"' WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = '$database') \gexec
REVOKE ALL ON DATABASE "$database" FROM PUBLIC;
GRANT CONNECT ON DATABASE "$database" TO "$role";
SQL
  "${platform[@]}" exec -i postgres-0 -- psql -X -U postgres -v ON_ERROR_STOP=1 -d "$database" <<SQL
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA public TO "$role";
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO "$role";
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO "$role";
ALTER DEFAULT PRIVILEGES FOR ROLE "$owner" IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO "$role";
ALTER DEFAULT PRIVILEGES FOR ROLE "$owner" IN SCHEMA public GRANT USAGE, SELECT ON SEQUENCES TO "$role";
SQL

  "${platform[@]}" apply -f - <<YAML
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: postgres-from-$APP_NAMESPACE
spec:
  podSelector:
    matchLabels: { app: postgres }
  policyTypes: [Ingress]
  ingress:
    - from:
        - namespaceSelector:
            matchLabels: { kubernetes.io/metadata.name: $APP_NAMESPACE }
      ports:
        - { port: 5432, protocol: TCP }
YAML

  printf '%s\n' "$s3_password" | "${platform[@]}" exec -i minio-0 -- sh -ec '
    read -r password
    endpoint=$1
    bucket=$2
    user=$3
    export MC_CONFIG_DIR=$(mktemp -d)
    trap '\''rm -rf "$MC_CONFIG_DIR"'\'' EXIT
    mc alias set admin "$endpoint" "$MINIO_ROOT_USER" "$MINIO_ROOT_PASSWORD" >/dev/null
    mc mb --ignore-existing "admin/$bucket" >/dev/null
    cat > "$MC_CONFIG_DIR/policy.json" <<JSON
{"Version":"2012-10-17","Statement":[
 {"Effect":"Allow","Action":["s3:GetBucketLocation","s3:ListBucket","s3:ListBucketMultipartUploads"],"Resource":["arn:aws:s3:::$bucket"]},
 {"Effect":"Allow","Action":["s3:GetObject","s3:PutObject","s3:DeleteObject","s3:AbortMultipartUpload","s3:ListMultipartUploadParts"],"Resource":["arn:aws:s3:::$bucket/*"]}
]}
JSON
    mc admin policy create admin "$user" "$MC_CONFIG_DIR/policy.json" >/dev/null
    mc admin user add admin "$user" "$password" >/dev/null
    mc admin policy attach admin "$user" --user "$user" >/dev/null
    mc alias set app "$endpoint" "$user" "$password" >/dev/null
    mc ls "app/$bucket" >/dev/null
  ' sh "$s3_endpoint" "$bucket" "$s3_user"

  cat > "$temp/config.env" <<ENV
CORS_ORIGINS=https://$TEACHERS_DOMAIN
APP_CALLS_WEBHOOK_URL=http://teachers-http.$TEACHERS_NAMESPACE.svc.cluster.local/internal/v1/calls/events
APP_CALLS_ROOM_NAMESPACE=$ROOM_NAMESPACE
DATABASE_MAX_CONNS=5
APP_CALLS_MIGRATE_ON_START=false
LIVEKIT_API_URL=http://livekit.$MEDIA_NAMESPACE.svc.cluster.local:7880
LIVEKIT_WS_URL=wss://$CALLS_DOMAIN
S3_ENDPOINT_URL=$s3_endpoint
S3_BUCKET=$bucket
S3_FORCE_PATH_STYLE=true
RECORDING_LIVE_COMPOSITE_ENABLED=false
RECORDING_INPROCESS_WORKERS_ENABLED=false
ENV
  "${app[@]}" create configmap conference-config --from-env-file="$temp/config.env" --dry-run=client -o yaml | "${app[@]}" apply -f -

  cat > "$temp/teachers.env" <<ENV
APP_CALLS_ORIGIN=http://conference-api.$APP_NAMESPACE.svc.cluster.local
APP_CALLS_TOKEN=$calls_token
APP_CALLS_WEBHOOK_TOKEN=$webhook_token
ENV
  apply_secret "$TEACHERS_NAMESPACE" teachers-calls "$temp/teachers.env"
  printf 'Prepared %s using database %s and private bucket %s\n' "$APP_NAMESPACE" "$database" "$bucket"
  LIVEKIT_CONFIG_SHA=$(sha256sum < "$temp/livekit.yaml" | cut -d ' ' -f1)
  EGRESS_CONFIG_SHA=$(sha256sum < "$temp/egress.yaml" | cut -d ' ' -f1)
  REDIS_CONFIG_SHA=$(sha256sum < "$temp/redis.conf" | cut -d ' ' -f1)
  export LIVEKIT_CONFIG_SHA EGRESS_CONFIG_SHA REDIS_CONFIG_SHA
  envsubst '${MEDIA_NODE} ${APP_NAMESPACE} ${MEDIA_TCP_PORT} ${MEDIA_UDP_PORT} ${LIVEKIT_CONFIG_SHA} ${EGRESS_CONFIG_SHA} ${REDIS_CONFIG_SHA}' \
    < media.yaml | "${media[@]}" apply -f -
  for deployment in media-redis livekit livekit-egress; do
    "${media[@]}" rollout status "deployment/$deployment" --timeout=150s
  done
done
