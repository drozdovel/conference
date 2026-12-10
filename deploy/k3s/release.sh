#!/usr/bin/env bash
set -euo pipefail
umask 077
cd "$(dirname "$0")"
source ./environment.sh "${1:-}"
[[ $# -eq 1 ]]

IFS= read -r tag
IFS= read -r actor
IFS= read -r token
[[ $tag =~ ^sha-[a-f0-9]{40}-[0-9]+-[0-9]+$ ]]
[[ $actor =~ ^[a-zA-Z0-9][a-zA-Z0-9-]*$ && -n $token ]]

exec 9>"/run/lock/platform-$APP_NAMESPACE-release"
flock -w 180 9

export CONFERENCE_IMAGE="ghcr.io/drozdovel/conference:$tag"
export DOCKER_CONFIG
DOCKER_CONFIG=$(mktemp -d)
trap 'rm -rf "$DOCKER_CONFIG"' EXIT
printf '%s\n' "$token" | docker login ghcr.io -u "$actor" --password-stdin
unset token
docker pull --platform=linux/amd64 "$CONFERENCE_IMAGE"
docker save "$CONFERENCE_IMAGE" | k3s ctr images import -

kube=(k3s kubectl -n "$APP_NAMESPACE")
render() {
  envsubst '${CONFERENCE_IMAGE} ${TEACHERS_NAMESPACE} ${TEACHERS_DOMAIN} ${CALLS_DOMAIN} ${ROOM_NAMESPACE} ${MEDIA_NAMESPACE}' < "$1"
}

migration=$(render migrate.yaml | "${kube[@]}" create -f - -o name)
if ! "${kube[@]}" wait --for=condition=complete "$migration" --timeout=210s; then
  "${kube[@]}" logs "$migration" >&2 || true
  exit 1
fi

render workloads.yaml | "${kube[@]}" apply -f -
for deployment in conference-api conference-worker; do
  "${kube[@]}" rollout status "deployment/$deployment" --timeout=240s
done
render ingress.yaml | "${kube[@]}" apply -f -
curl -fsS --retry 12 --retry-all-errors --retry-delay 5 --connect-timeout 4 --max-time 10 \
  "https://$CALLS_DOMAIN/healthz"
printf 'Released %s to %s\n' "$tag" "$APP_NAMESPACE"
