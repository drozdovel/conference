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
media=("${kube[@]}" -n teachers-media)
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

namespace teachers-media
"${kube[@]}" label namespace teachers-media platform-redis=true platform-s3=true --overwrite
if [[ -z $("${media[@]}" get secret livekit-keys --ignore-not-found -o name) ]]; then
  for key in PROD BETA WEBHOOK EGRESS; do
    printf '%s_KEY=lk_%s\n%s_SECRET=%s\n' "$key" "$(openssl rand -hex 12)" "$key" "$(openssl rand -hex 32)"
  done > "$temp/media.env"
  apply_secret teachers-media livekit-keys "$temp/media.env"
fi

for key in PROD BETA WEBHOOK EGRESS; do
  for field in KEY SECRET; do
    name="${key}_$field"
    value=$(secret_value teachers-media livekit-keys "$name")
    [[ -n $value ]]
    printf -v "$name" '%s' "$value"
  done
done
redis_password=$(secret_value platform redis-auth REDIS_PASSWORD)
redis_address=redis.platform.svc.cluster.local:6379
cat > "$temp/livekit.yaml" <<YAML
port: 7880
log_level: info
rtc:
  tcp_port: 7881
  udp_port: 7882
  node_ip: $media_ip
  use_external_ip: false
redis:
  address: $redis_address
  password: "$redis_password"
  db: 3
keys:
  $PROD_KEY: "$PROD_SECRET"
  $BETA_KEY: "$BETA_SECRET"
  $WEBHOOK_KEY: "$WEBHOOK_SECRET"
  $EGRESS_KEY: "$EGRESS_SECRET"
webhook:
  api_key: $WEBHOOK_KEY
  urls:
    - http://conference-api.conference.svc.cluster.local/api/v1/media/webhook
    - http://conference-api.conference-beta.svc.cluster.local/api/v1/media/webhook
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
  db: 3
api_key: $EGRESS_KEY
api_secret: "$EGRESS_SECRET"
ws_url: ws://livekit:7880
insecure: true
health_port: 8081
cpu_cost:
  track_composite_cpu_cost: 1.0
  track_cpu_cost: 0.2
logging:
  level: info
YAML
"${media[@]}" create secret generic livekit-config --from-file="$temp/livekit.yaml" --dry-run=client -o yaml | "${media[@]}" apply --server-side -f -
"${media[@]}" create secret generic egress-config --from-file="$temp/egress.yaml" --dry-run=client -o yaml | "${media[@]}" apply --server-side -f -

s3_endpoint=http://minio.platform.svc.cluster.local:9000
for environment in beta production; do
  source ./environment.sh "$environment"
  app=("${kube[@]}" -n "$APP_NAMESPACE")
  namespace "$APP_NAMESPACE"
  "${kube[@]}" label namespace "$APP_NAMESPACE" platform-s3=true --overwrite

  database=${APP_NAMESPACE//-/_}
  role="${database}_app"
  bucket="$APP_NAMESPACE-recordings"
  s3_user="$APP_NAMESPACE-recordings"
  if [[ -z $("${app[@]}" get secret conference-runtime --ignore-not-found -o name) ]]; then
    database_password=$(openssl rand -hex 32)
    s3_password=$(openssl rand -hex 32)
    calls_token=$(openssl rand -hex 32)
    webhook_token=$(openssl rand -hex 32)
  else
    database_url=$(secret_value "$APP_NAMESPACE" conference-runtime DATABASE_URL)
    [[ $database_url =~ ^postgresql://[a-z_]+:([a-f0-9]{64})@ ]]
    database_password=${BASH_REMATCH[1]}
    s3_password=$(secret_value "$APP_NAMESPACE" conference-runtime S3_SECRET_KEY)
    calls_token=$(secret_value "$APP_NAMESPACE" conference-runtime APP_CALLS_TOKEN)
    webhook_token=$(secret_value "$APP_NAMESPACE" conference-runtime APP_CALLS_WEBHOOK_TOKEN)
  fi
  if [[ $environment == beta ]]; then
    livekit_key=$BETA_KEY
    livekit_secret=$BETA_SECRET
  else
    livekit_key=$PROD_KEY
    livekit_secret=$PROD_SECRET
  fi
  cat > "$temp/app.env" <<ENV
DATABASE_URL=postgresql://$role:$database_password@postgres.platform.svc.cluster.local:5432/$database
S3_ACCESS_KEY=$s3_user
S3_SECRET_KEY=$s3_password
APP_CALLS_TOKEN=$calls_token
APP_CALLS_WEBHOOK_TOKEN=$webhook_token
LIVEKIT_API_KEY=$livekit_key
LIVEKIT_API_SECRET=$livekit_secret
LIVEKIT_WEBHOOK_API_KEY=$WEBHOOK_KEY
LIVEKIT_WEBHOOK_API_SECRET=$WEBHOOK_SECRET
ENV
  apply_secret "$APP_NAMESPACE" conference-runtime "$temp/app.env"

  "${platform[@]}" exec -i postgres-0 -- psql -X -U postgres -v ON_ERROR_STOP=1 -d postgres <<SQL
SELECT 'CREATE ROLE "$role" LOGIN' WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = '$role') \gexec
ALTER ROLE "$role" PASSWORD '$database_password';
SELECT 'CREATE DATABASE "$database" OWNER "$role"' WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = '$database') \gexec
REVOKE ALL ON DATABASE "$database" FROM PUBLIC;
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
APP_CALLS_WEBHOOK_URL=http://teachers-http.$TEACHERS_NAMESPACE.svc.cluster.local/api/v1/internal/calls/events
APP_CALLS_ROOM_NAMESPACE=$ROOM_NAMESPACE
DATABASE_MAX_CONNS=5
LIVEKIT_API_URL=http://livekit.teachers-media.svc.cluster.local:7880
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
done

envsubst '${MEDIA_NODE}' < media.yaml | "${media[@]}" apply -f -
for deployment in livekit livekit-egress; do
  "${media[@]}" rollout status "deployment/$deployment" --timeout=150s
done
