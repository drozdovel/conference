# Deploy on k3s — the containerized (Kubernetes) topology

> **Audience: an AI coding agent (Claude / Codex) with root SSH to 2–3 fresh servers.**
> This is a self-contained runbook. Follow it top to bottom. It deploys the
> **same application** as [DEPLOY_CAPROVER.md](DEPLOY_CAPROVER.md), but on a
> lightweight Kubernetes cluster (k3s) using the manifests in
> [`deploy/k3s/`](k3s/) instead of CapRover + docker-compose.
>
> If k3s is **already installed** on the servers, skip to
> [Phase 2](#phase-2--cert-manager). Otherwise start at
> [Phase 1](#phase-1--install-k3s).

---

Teachers Calls routes public `/rtc` through `meet-api`; keep the SFU's HTTP
port 7880 internal. Set both distinct `APP_CALLS_TOKEN` and
`APP_CALLS_WEBHOOK_TOKEN` in the Secret with matching values on Teachers API,
and set the callback URL and public browser origin in the ConfigMap.

## 0. What you are building & how it maps from CapRover

Same components, same recording pipeline (per-track capture during the call →
offline ffmpeg render + transcription + summary after). What **changes** is the
plumbing — and it gets simpler:

| Concern | CapRover topology | k3s topology |
|---|---|---|
| Orchestrator | CapRover (Docker Swarm) + hand-run compose stacks | one k3s cluster, all manifests |
| M1↔M2 private link | manual **WireGuard** mesh (`wg0`, 10.13.13.0/24) | **flannel `wireguard-native`** — the pod network is already private + encrypted |
| Reaching pg/redis/SFU across boxes | **socat bridges** publishing on the WG IP | **ClusterIP Services** (`postgres`, `redis`, `livekit-server`) resolve cluster-wide |
| HTTPS / WSS termination | captain-nginx + a Caddy proxy app + certbot | **Traefik** (bundled) + **cert-manager** (Let's Encrypt) |
| The app | `srv-captain--meet` app | `meet-api` Deployment + Service |
| The render box | `meet-worker` compose service on M2 | `meet-worker` Deployment (`-worker`) on worker nodes |
| Config / secrets | CapRover env editor + `.env` files | `conference-config` ConfigMap + `conference-secrets` Secret |

> **The big win:** the WireGuard mesh **and** the socat bridges both disappear.
> In k3s the cluster network already connects every pod privately; enabling
> flannel's `wireguard-native` backend encrypts node-to-node traffic, so you get
> the same private-link guarantee for free.

### Node roles (2 or 3 servers)

Mirror of M1/M2 (+ optional M3). A node can carry more than one role via
boolean labels.

| Node | k3s role | Labels | Runs |
|---|---|---|---|
| **node-1** | server (control-plane) | `conference.io/data=true`, `conference.io/media=true` | Traefik ingress, Postgres, Redis, **LiveKit SFU** (public media), `meet-api` |
| **node-2** | agent | `conference.io/worker=true` | `livekit-egress`, **`meet-worker`** (ffmpeg render) |
| **node-3** *(optional)* | agent | `conference.io/worker=true` | more `livekit-egress` + `meet-worker` |

Only **node-1** needs public HTTP(S) + media exposure. DNS for `ailab.im` and
`livekit.ailab.im` points at node-1. `livekit-egress` runs anywhere (it only
dials the SFU + Redis over the cluster network).

```
Internet ─ https://ailab.im ─────────▶ Traefik(node-1) ─▶ meet-api ─▶ postgres/redis
         ─ wss://livekit.ailab.im ───▶ Traefik(node-1) ─▶ livekit-server:7880
         ─ media UDP 7882 / TCP 7881 ─▶ node-1 public IP ─▶ livekit-server (hostPort)

   cluster network (flannel wireguard-native, encrypted):
     livekit-egress ─▶ livekit-server:7880 + redis:6379
     meet-worker    ─▶ postgres:5432 + S3 + Whisper + summary provider
```

---

## 1. Inputs you need before starting

Same inputs as the CapRover runbook — see
[DEPLOY_CAPROVER.md §1](DEPLOY_CAPROVER.md#1-inputs-you-need-before-starting)
for the full table (domains, S3, provider URLs, and the secret checklist).
Additionally for k3s:

| Input | Notes |
|---|---|
| node-1 / node-2 [/ node-3] public IPs | node-1 is the server + public entrypoint. |
| A place to get the image | A container registry you can push to **or** accept the air-gapped `ctr import` path (Phase 3). |
| `kubectl` on your workstation | Optional but convenient; you can also run everything from node-1. |

---

## Phase 1 — Install k3s

> ### These are independent VPS with only public IPs (no cloud private network)
>
> That is the target here. flannel's `wireguard-native` backend **is** the
> WireGuard tunnel between the two boxes — it replaces the hand-built `wg0`
> mesh + socat bridges of the CapRover setup. It carries the whole cluster pod
> network, encrypted, over the public internet between the nodes' public IPs.
> So two flags matter on separate VPS:
>
> - `--flannel-external-ip` (server) — build the flannel/WireGuard overlay over
>   the nodes' **external** IPs, not a private-network IP.
> - `--node-external-ip=<this node's public IP>` (every node) — advertise the
>   public IP as the tunnel endpoint. On a plain VPS the default-route IP is
>   already the public IP, so this is usually a no-op — but set it explicitly so
>   it also works when the provider gives the public IP via NAT.
>
> Replace `<NODE1_PUBLIC_IP>` / `<NODE2_PUBLIC_IP>` below with the real IPs
> (your current boxes: `146.185.235.152`, `146.185.235.222`).

### node-1 (server)

```sh
curl -sfL https://get.k3s.io | INSTALL_K3S_EXEC="server \
  --flannel-backend=wireguard-native \
  --flannel-external-ip \
  --node-external-ip=<NODE1_PUBLIC_IP> \
  --node-label conference.io/data=true \
  --node-label conference.io/media=true" sh -

# Fetch the join token + the server URL for the agents:
cat /var/lib/rancher/k3s/server/node-token      # -> <NODE_TOKEN>
# kubeconfig is at /etc/rancher/k3s/k3s.yaml (KUBECONFIG for kubectl on node-1)
```

k3s ships Traefik (ingress), ServiceLB, CoreDNS and the `local-path` storage
provisioner — no extra install needed for those.

### node-2 / node-3 (agents)

```sh
curl -sfL https://get.k3s.io | \
  K3S_URL=https://<NODE1_PUBLIC_IP>:6443 K3S_TOKEN=<NODE_TOKEN> \
  INSTALL_K3S_EXEC="agent \
    --node-external-ip=<NODE2_PUBLIC_IP> \
    --node-label conference.io/worker=true" sh -
```

> `--flannel-backend` / `--flannel-external-ip` are **server-only** flags; agents
> inherit the backend. Node labels can also be applied later with
> `kubectl label node <name> conference.io/worker=true`.

**Firewall between the two public IPs** (this is the k3s equivalent of opening
`51820/udp` for the manual WG mesh today) — allow, pinned to the other node's
public IP where possible:

| Port | Direction | Purpose |
|---|---|---|
| `6443/tcp` | agent → server | k3s API (join + kubelet) |
| `51820/udp`, `51821/udp` | both ways | flannel `wireguard-native` tunnel (IPv4 + IPv6) |
| `10250/tcp` | both ways | kubelet / metrics |

On **node-1** also open **public** `80/tcp`, `443/tcp` (Traefik / TLS) and
`7881/tcp`, `7882/udp` (LiveKit media).

**Verify:**
```sh
export KUBECONFIG=/etc/rancher/k3s/k3s.yaml     # on node-1
kubectl get nodes -o wide --show-labels          # all Ready; labels present
```

---

## Phase 2 — cert-manager

Needed for the Let's Encrypt TLS certs the Ingress requests.

```sh
kubectl apply -f https://github.com/cert-manager/cert-manager/releases/latest/download/cert-manager.yaml
kubectl -n cert-manager rollout status deploy/cert-manager-webhook --timeout=180s
```

Edit the email in [`deploy/k3s/60-clusterissuer.yaml`](k3s/60-clusterissuer.yaml),
then apply it:

```sh
kubectl apply -f deploy/k3s/60-clusterissuer.yaml
kubectl get clusterissuer letsencrypt-prod        # READY=True
```

---

## Phase 3 — Ship the `meet` image to the cluster

The manifests reference `image: meet:latest` (`imagePullPolicy: IfNotPresent`).
Pick one:

**A. Registry (best for multi-node).** Build, push, and set the image ref:
```sh
docker build -t <registry>/meet:latest -f deploy/Dockerfile .
docker push <registry>/meet:latest
# point the two Deployments at it:
sed -i 's# meet:latest# <registry>/meet:latest#' deploy/k3s/40-meet-api.yaml deploy/k3s/41-meet-worker.yaml
```

**B. Air-gapped (no registry).** Build once, import into **every node's**
containerd (k3s uses containerd, not Docker):
```sh
docker build -t meet:latest -f deploy/Dockerfile .
docker save meet:latest -o /tmp/meet.tar
for n in <NODE1_IP> <NODE2_IP> <NODE3_IP>; do
  scp /tmp/meet.tar root@$n:/tmp/meet.tar
  ssh root@$n 'k3s ctr images import /tmp/meet.tar && rm /tmp/meet.tar'
done
```

---

## Phase 4 — Secrets & rendered configs

Nothing secret is committed. You create three objects in the cluster.

### 4a. `conference-secrets` (env-style)

```sh
cp deploy/k3s/11-secret.example.yaml deploy/k3s/secret.yaml
# Edit deploy/k3s/secret.yaml: fill every CHANGE_ME. Generate what you can:
#   openssl rand -hex 32   (JWT_SECRET, LIVEKIT_API_SECRET)
#   openssl rand -hex 24   (POSTGRES_PASSWORD — must match inside DATABASE_URL)
kubectl apply -f deploy/k3s/secret.yaml
```

### 4b. `livekit-config` + `egress-config` (mounted config files)

These embed the LiveKit API secret, so they are created from **rendered files**,
not committed manifests. Render them into `deploy/k3s/config/` — a subdirectory,
so the non-recursive `kubectl apply -f deploy/k3s/` in Phase 5 skips them (they
are LiveKit config, **not** Kubernetes objects). `config/` is gitignored.

```sh
mkdir -p deploy/k3s/config
```

`deploy/k3s/config/livekit.yaml`:
```yaml
port: 7880
log_level: info
rtc:
  tcp_port: 7881
  udp_port: 7882
  use_external_ip: true          # advertise node-1's public IP (via STUN)
  # If node-1 is behind NAT and STUN mis-detects, pin it:
  # node_ip: <NODE1_PUBLIC_IP>
redis:
  address: redis:6379            # in-cluster Service (no password — see 21-redis.yaml)
keys:
  <LIVEKIT_API_KEY>: <LIVEKIT_API_SECRET>
webhook:
  api_key: <LIVEKIT_API_KEY>
  urls:
    - http://meet-api:8080/api/v1/media/webhook   # internal Service, not the public domain
room:
  auto_create: false
  empty_timeout: 300
  departure_timeout: 20
  max_participants: 50
```

`deploy/k3s/config/egress.yaml`:
```yaml
redis:
  address: redis:6379
api_key: <LIVEKIT_API_KEY>
api_secret: <LIVEKIT_API_SECRET>
ws_url: ws://livekit-server:7880
insecure: true
cpu_cost:
  room_composite_cpu_cost: 3
  track_composite_cpu_cost: 1
  track_cpu_cost: 0.2
logging:
  level: info
```

Create the two secrets from those files:
```sh
kubectl -n conference create secret generic livekit-config --from-file=livekit.yaml=deploy/k3s/config/livekit.yaml
kubectl -n conference create secret generic egress-config  --from-file=egress.yaml=deploy/k3s/config/egress.yaml
```

> Apply the namespace first if it doesn't exist yet:
> `kubectl apply -f deploy/k3s/00-namespace.yaml`

---

## Phase 5 — Apply the manifests

Order matters only for the namespace; `kubectl apply` is idempotent, so applying
the whole folder is safe to re-run.

```sh
kubectl apply -f deploy/k3s/00-namespace.yaml
kubectl apply -f deploy/k3s/                       # applies everything (incl. your secret.yaml)
kubectl -n conference rollout status deploy/meet-api --timeout=180s
kubectl -n conference get pods -o wide
```

Expected: `postgres-0`, `redis`, `livekit-server` (on node-1), `livekit-egress`
(spread), `meet-api` (node-1), `meet-worker` (worker node) — all `Running`.

---

## Phase 6 — DNS, TLS, media

1. **DNS** → node-1 public IP: `ailab.im` and `livekit.ailab.im` (A records).
2. **TLS** is automatic: cert-manager answers the HTTP-01 challenge through
   Traefik and populates the `ailab-tls` / `livekit-tls` secrets. Watch it:
   ```sh
   kubectl -n conference get certificate         # READY=True within ~1–2 min
   kubectl -n conference describe certificate ailab-tls   # if it stalls
   ```
3. **Media** reaches `livekit-server` via **hostPort** on node-1
   (`7881/tcp`, `7882/udp`) — make sure those are open on node-1's public
   firewall, and that DNS/media both resolve to node-1.

---

## Phase 7 — End-to-end verification

```sh
curl -sI https://ailab.im/healthz                  # 200
curl -s  https://ailab.im/api/v1/openapi.yaml | head -1   # openapi: 3.1.0
curl -s  https://livekit.ailab.im/                 # OK
```

Then, in a browser: open `https://ailab.im`, register a company, create a room,
join from **two** browsers, start a recording, talk ~30s, stop, leave. Within a
minute or two the composite MP4 + transcript + summary appear on the session.
Follow the worker while you test:

```sh
kubectl -n conference logs -f deploy/meet-worker    # claim job → ffmpeg → upload → transcribe → summarize
```

---

## Scaling

| Need | Do |
|---|---|
| More simultaneous captures | `kubectl -n conference scale deploy/livekit-egress --replicas=N` |
| More render throughput | `kubectl -n conference scale deploy/meet-worker --replicas=N`, and/or add a node-3 agent labelled `conference.io/worker=true` (all workers share the Postgres queue) |
| More API capacity | `kubectl -n conference scale deploy/meet-api --replicas=N` (stateless; migrations are advisory-locked) |

> The single **SFU** does not horizontally scale in this manifest set (hostPort
> singleton). Scaling LiveKit itself means multi-node LiveKit with a per-pod
> `node_ip` and a load balancer — out of scope here; one SFU handles ~10 rooms
> on a few cores.

## Updating

```sh
# New app image:
docker build -t <registry>/meet:latest -f deploy/Dockerfile . && docker push <registry>/meet:latest
kubectl -n conference rollout restart deploy/meet-api deploy/meet-worker
# (air-gapped: re-import the tar on each node, then rollout restart)

# Changed config:
kubectl apply -f deploy/k3s/10-configmap.yaml && kubectl -n conference rollout restart deploy/meet-api deploy/meet-worker
```

## Rollback

```sh
kubectl -n conference rollout undo deploy/meet-api
kubectl -n conference rollout undo deploy/meet-worker
```

## Troubleshooting

| Symptom | Check |
|---|---|
| Pod `ImagePullBackOff` | Image not shipped to that node. Registry ref set (Phase 3A) or `ctr import` done on every node (3B)? |
| `meet-api` CrashLoop | `kubectl -n conference logs deploy/meet-api` — usually a bad `DATABASE_URL` (must match `POSTGRES_PASSWORD`) or a missing secret key. |
| Cert stuck `READY=False` | DNS must point at node-1 and `80/tcp` be open (HTTP-01). `kubectl -n conference describe certificate`. |
| Room won't connect / no media | `7882/udp` + `7881/tcp` open on **node-1**; `livekit-server` pod actually on node-1 (`kubectl -n conference get pod -l app=livekit-server -o wide`); `use_external_ip: true` or a pinned `node_ip`. |
| `wss://livekit.ailab.im` fails | Traefik upgrades WS automatically; check the `livekit` Ingress + cert, and that `livekit-server:7880` Service has endpoints. |
| Recording never finishes | `kubectl -n conference logs -f deploy/meet-worker`; is `meet-worker` scheduled (a `conference.io/worker=true` node exists)? Postgres reachable? |
| Transcription empty / wrong language | `TRANSCRIPTION_LANGUAGE=ru` in the ConfigMap — without it Whisper auto-detects and drops Russian speech. |

## Files

```
deploy/k3s/
  00-namespace.yaml         namespace `conference`
  10-configmap.yaml         non-secret env (shared by api + worker)
  11-secret.example.yaml    template → copy to secret.yaml, fill, apply (gitignored)
  20-postgres.yaml          Postgres 17 StatefulSet + headless Service (data node)
  21-redis.yaml             Redis Deployment + Service (data node, LiveKit-only)
  30-livekit-server.yaml    SFU Deployment (media node, hostPort) + Service
  31-livekit-egress.yaml    per-track capture workers (scalable, spread)
  40-meet-api.yaml          conference monolith Deployment + Service (workers off)
  41-meet-worker.yaml       `-worker` render/transcription/summary Deployment
  50-ingress.yaml           Traefik Ingress: ailab.im + livekit.ailab.im (TLS)
  60-clusterissuer.yaml     cert-manager Let's Encrypt issuer  (edit the email)
  .gitignore                keeps secret.yaml / livekit.yaml / egress.yaml out of git
```
