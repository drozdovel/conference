# Deploy on CapRover — the current production topology

> **Audience: an AI coding agent (Claude / Codex) with root SSH to fresh servers.**
> This is a self-contained runbook. Follow it top to bottom. Every step has a
> command and a verification. It reproduces **exactly** what runs in production
> today (verified 2026-07-17 against `146.185.235.152` + `146.185.235.222`).
>
> If you were given servers where CapRover is **already installed**, skip to
> [Phase 2](#phase-2--wireguard-m1--m2). If nothing is installed, start at
> [Phase 1](#phase-1--m1-base-caprover--postgres--redis).

---

## 0. What you are building

A two-box split. **M1** runs the live call + the app; **M2** runs the heavy
recording render. They are wired by a private WireGuard tunnel.

```
                       Internet (browsers)
                            │
            https://ailab.im│  wss://livekit.ailab.im   media UDP 7882 / TCP 7881
                            ▼            ▼                        ▼
┌───────────────────────── M1  146.185.235.152  (8 vCPU / 8 GB) ─────────────────────────┐
│  CapRover (Docker Swarm, single node)                                                  │
│    captain-nginx        :80/:443  ── TLS ingress + Let's Encrypt (certbot)             │
│    srv-captain--meet    :8080     ── conference monolith (Go API + React SPA)  ⇐ ailab.im
│    srv-captain--livekit :80       ── Caddy WSS proxy               ⇐ livekit.ailab.im  │
│    srv-captain--pg      Postgres 17   (db `postgres`)                                  │
│    srv-captain--redis   Redis                                                          │
│    srv-captain--logs    Dozzle (log viewer)                                            │
│                                                                                        │
│  docker compose  /opt/conference-livekit                                               │
│    livekit-server   SFU   signaling :7880 (internal)  media 7881/tcp + 7882/udp (host) │
│    egress           1 replica — per-track captures only (EGRESS_REPLICAS=1)            │
│                                                                                        │
│  docker compose  /opt/conference-wg-bridge                                             │
│    pg-bridge / redis-bridge / livekit-bridge   socat → publish pg/redis/7880           │
│                                                on 10.13.13.1 (WG IP) only              │
│  wg0  10.13.13.1/24  :51820                                                            │
└────────────────────────────────────────────────────────────────────────────────────────┘
                            │  WireGuard 10.13.13.0/24
┌───────────────────────── M2  146.185.235.222  (8 vCPU / 8 GB) ─────────────────────────┐
│  docker compose  /opt/conference-recording                                             │
│    egress        per-track captures (reaches M1 redis+SFU over WG)                     │
│    meet-worker   `conference -worker` — claims composite_jobs, ffmpeg render,          │
│                  transcription + summary. Reaches M1 pg/redis/SFU over WG.             │
│  wg0  10.13.13.2/24                                                                    │
└────────────────────────────────────────────────────────────────────────────────────────┘
```

**Why the split?** A live room-composite recording is a headless-Chrome render:
~4 CPU cores for the whole meeting. 10 meetings would need 40 cores. So M1 no
longer renders live. Instead, during the call each track is captured cheaply,
and **after** the call M2 renders the composite from those captures with ffmpeg.
Bursts queue in Postgres (`composite_jobs`) and never get lost.

### The recording / transcription / summary pipeline

1. **In call** — browser ⇄ SFU on M1 over WebRTC (UDP 7882). When a host starts
   recording, the M1 API dispatches **per-track egress** jobs through Redis. The
   egress workers on **M1 and M2** each capture participant tracks: cameras /
   screen-shares → H.264 MP4 (`TrackComposite`), microphones → Opus/OGG
   (`TrackEgress`). Files are written straight to S3. `track_published` webhooks
   hit the M1 API to keep `recording_files` in sync.
2. **After the call** — the M1 API inserts a row into `composite_jobs`. The
   **meet-worker on M2** claims it (`FOR UPDATE SKIP LOCKED`), downloads the
   captures from S3, runs one ffmpeg render (`FFMPEG_THREADS=6`) → a single
   composite MP4 → S3, then deletes the raw captures.
3. **Transcription + summary** — still on M2's worker: per-participant Whisper
   transcription (provider `groq.bot-service.ru`, `whisper-large-v3`, forced
   `ru`), then a Markdown summary (provider `polza.ai`, `qwen/qwen3-30b-a3b`).
   Results are stored in Postgres and shown in the cabinet.

**Two toggles make M1 an enqueue-only node** (both set on the `meet` app):

| Env on `meet` | Value | Effect |
|---|---|---|
| `RECORDING_LIVE_COMPOSITE_ENABLED` | `false` | No live headless-Chrome render; only per-track captures. |
| `RECORDING_INPROCESS_WORKERS_ENABLED` | `false` | M1 API never runs ffmpeg; it only enqueues. M2 is the sole renderer. |

---

## 1. Inputs you need before starting

Collect these. Do not invent them; ask the operator if missing.

| Input | Current production value | Notes |
|---|---|---|
| M1 public IP | `146.185.235.152` | Live-call + app host. |
| M2 public IP | `146.185.235.222` | Recording host. |
| App domain | `ailab.im` | A-record → M1. |
| LiveKit signaling domain | `livekit.ailab.im` | A-record → M1. |
| CapRover root domain | e.g. `cap.ailab.im` | Wildcard `*.cap.ailab.im` → M1 (for the dashboard + per-app subdomains). |
| S3 endpoint / bucket / region / prefix | `https://s3.bot-assist.online` · `botamin-conference` · `ru-central1` · `record/` | Path-style. |
| Transcription base URL / model | `https://groq.bot-service.ru/openai/v1` · `whisper-large-v3` | OpenAI-spec Whisper. Force `ru`. |
| Summary base URL / model | `https://api.polza.ai/api/v1` · `qwen/qwen3-30b-a3b` | OpenAI-spec chat. |

### Secrets to have on hand (never commit these)

Generate the ones that can be generated; obtain the rest from the operator /
existing servers. On the **current** servers they live in:
`meet` CapRover env editor · `/opt/conference-livekit/.env` (M1) ·
`/opt/conference-recording/.env` (M2).

| Secret | How to get it |
|---|---|
| `JWT_SECRET` | Generate: `openssl rand -hex 32`. Must be identical everywhere the app/worker run. |
| `LIVEKIT_API_KEY` / `LIVEKIT_API_SECRET` | Generate a key/secret pair (`livekit-server generate-keys`, or `APIkey=$(openssl rand -hex 6)` + `secret=$(openssl rand -hex 32)`). **Identical** on M1 SFU, M1 app, M2. |
| `REDIS_PASSWORD` | The CapRover `redis` one-click password (Postgres/Redis one-click apps set one). |
| `PG_PASSWORD` | The CapRover `pg` one-click password. |
| `AWS_ACCESS_KEY_ID` / `AWS_SECRET_ACCESS_KEY` | S3 credentials from the operator. |
| `TRANSCRIPTION_API_KEY` | Whisper provider key. |
| `SUMMARY_API_KEY` / `COMMON_API_KEY` | Summary provider key. `COMMON_*` is the shared fallback the app uses on M1. |

> **House rule:** none of these values belong in git. `deploy/*.env` and
> `deploy/livekit/.env` are `.gitignore`d. The `*.example` files are templates.

---

## Phase 1 — M1 base (CapRover + Postgres + Redis)

Skip if CapRover is already installed (`docker ps | grep captain-captain`).

```sh
# On M1 as root. Docker first (CapRover needs it).
curl -fsSL https://get.docker.com | sh

# CapRover. Needs ports 80/443/3000/996/7946/4789/2377 open.
docker run -p 80:80 -p 443:443 -p 3000:3000 \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -v /captain:/captain caprover/caprover
```

Then from your workstation:

```sh
npm i -g caprover
caprover serversetup     # point at http://<M1-IP>:3000, set root domain cap.ailab.im, enable HTTPS, change password
```

DNS to set (all → M1 IP): `ailab.im`, `livekit.ailab.im`, `*.cap.ailab.im`.

**One-click apps** (CapRover dashboard → Apps → One-Click Apps/Databases):

1. Install **PostgreSQL** → name it `pg`, image tag `17`. Note the password (`PG_PASSWORD`).
2. Install **Redis** → name it `redis`. Note the password (`REDIS_PASSWORD`).

Create the app database (the app uses db `postgres`, which the one-click already
creates — nothing extra needed; migrations run on app startup).

**Verify:**
```sh
docker service ls | grep -E 'srv-captain--(pg|redis)'   # both 1/1
```

---

## Phase 2 — WireGuard M1 ↔ M2

A private `10.13.13.0/24` mesh. The recording box reaches M1's Postgres, Redis
and LiveKit signaling over this tunnel — none of those ports touch the public
internet.

### On M1

```sh
apt update && apt install -y wireguard
mkdir -p /etc/wireguard && cd /etc/wireguard && umask 077
wg genkey | tee m1.key | wg pubkey > m1.pub    # then generate M2's on M2 first, or fill in after

cat > /etc/wireguard/wg0.conf <<CFG
[Interface]
Address     = 10.13.13.1/24
ListenPort  = 51820
PrivateKey  = $(cat m1.key)

[Peer]
PublicKey  = <M2_PUBLIC_KEY>
AllowedIPs = 10.13.13.2/32
CFG

systemctl enable --now wg-quick@wg0
```

### On M2

```sh
apt update && apt install -y wireguard
mkdir -p /etc/wireguard && cd /etc/wireguard && umask 077
wg genkey | tee m2.key | wg pubkey > m2.pub

cat > /etc/wireguard/wg0.conf <<CFG
[Interface]
Address    = 10.13.13.2/24
PrivateKey = $(cat m2.key)

[Peer]
PublicKey           = <M1_PUBLIC_KEY>
Endpoint            = 146.185.235.152:51820
AllowedIPs          = 10.13.13.0/24
PersistentKeepalive = 25
CFG

systemctl enable --now wg-quick@wg0
```

Put M2's pubkey into M1's `[Peer]` and M1's pubkey into M2's `[Peer]`, then
`systemctl restart wg-quick@wg0` on both.

**Firewall:** allow `51820/udp` between M1 and M2 (provider firewall, if any).

**Verify:**
```sh
wg show                 # both ends: a peer + a recent handshake
ping -c3 10.13.13.2     # from M1
ping -c3 10.13.13.1     # from M2
```

---

## Phase 3 — M1 LiveKit media stack (docker compose, alongside CapRover)

The SFU + egress run as a **plain compose project**, not a CapRover app —
CapRover's UI can't publish raw UDP media ports or grant `SYS_ADMIN`.

```sh
# On M1. Copy deploy/livekit/ from the repo to the server.
mkdir -p /opt/conference-livekit
# scp -r deploy/livekit/* root@146.185.235.152:/opt/conference-livekit/
cd /opt/conference-livekit
cp .env.example .env      # then fill in the values below
```

`/opt/conference-livekit/.env` (real production values, gitignored):

```ini
LIVEKIT_VERSION=v1.12.0
EGRESS_VERSION=v1.12.0
REDIS_PASSWORD=<REDIS_PASSWORD>
LIVEKIT_API_KEY=<LIVEKIT_API_KEY>
LIVEKIT_API_SECRET=<LIVEKIT_API_SECRET>
CONFERENCE_WEBHOOK_URL=http://srv-captain--meet:8080/api/v1/media/webhook
EGRESS_REPLICAS=1
```

> `EGRESS_REPLICAS=1` because the live-composite path is retired — this egress
> only does cheap per-track captures. Capture load is shared with M2's egress.

```sh
docker compose up -d
docker compose logs -f livekit-server   # expect "starting LiveKit server"
```

The stack joins CapRover's `captain-overlay-network`, so it resolves
`srv-captain--redis` and `srv-captain--meet` by name, and publishes
`7881/tcp` + `7882/udp` on the host.

**Firewall:** open `7881/tcp` and `7882/udp` inbound (WebRTC media).

---

## Phase 4 — M1 WireGuard bridges (expose pg / redis / SFU to M2)

Postgres, Redis and the SFU signaling port live inside Docker overlay networks
and are **not** on M1's public interface. Publish them to M1's **WG IP only**
via tiny `socat` bridges.

```sh
mkdir -p /opt/conference-wg-bridge && cd /opt/conference-wg-bridge
```

`/opt/conference-wg-bridge/docker-compose.yml`:

```yaml
name: conference-wg-bridge
services:
  pg-bridge:
    image: alpine/socat:latest
    restart: unless-stopped
    command: ["-d", "TCP-LISTEN:5432,fork,reuseaddr", "TCP:srv-captain--pg:5432"]
    ports: ["10.13.13.1:5432:5432"]
    networks: { caprover: {} }
  redis-bridge:
    image: alpine/socat:latest
    restart: unless-stopped
    command: ["-d", "TCP-LISTEN:6379,fork,reuseaddr", "TCP:srv-captain--redis:6379"]
    ports: ["10.13.13.1:6379:6379"]
    networks: { caprover: {} }
  livekit-bridge:
    image: alpine/socat:latest
    restart: unless-stopped
    command: ["-d", "TCP-LISTEN:7880,fork,reuseaddr", "TCP:livekit-server:7880"]
    ports: ["10.13.13.1:7880:7880"]
    networks: { caprover: {} }
networks:
  caprover:
    external: true
    name: captain-overlay-network
```

```sh
docker compose up -d
```

**Verify from M2** (over the tunnel):
```sh
nc -vz 10.13.13.1 5432 && nc -vz 10.13.13.1 6379 && nc -vz 10.13.13.1 7880
```

---

## Phase 5 — M1 conference app (CapRover app `meet`)

> ⚠️ The app is named **`meet`** in production (not `conference`). The LiveKit
> webhook URL and internal DNS depend on this name (`srv-captain--meet`). Keep it.

1. **Apps → Create A New App** → name `meet`. Leave "has persistent data" **off**
   (all state is in Postgres + S3).
2. **App Configs → Environmental Variables** → bulk-edit, paste the block below
   (fill in secrets). Save & Update.
3. **Deploy the image** from a repo checkout on your workstation:
   ```sh
   caprover login          # http://<M1-IP>:3000
   caprover deploy         # uses /captain-definition → deploy/Dockerfile
   ```
4. **HTTP Settings** → add custom domain `ailab.im` → **Enable HTTPS** → **Force
   HTTPS**. Container HTTP port stays **8080**.

`meet` environment variables (exact production set):

```ini
HTTP_ADDR=:8080
CORS_ORIGINS=https://listolet.ru
APP_CALLS_WEBHOOK_URL=http://<private-teachers-api>/internal/v1/calls/events
APP_CALLS_TOKEN=<CONTROL_SECRET>
APP_CALLS_WEBHOOK_TOKEN=<CALLBACK_SECRET>
DATABASE_URL=postgres://postgres:<PG_PASSWORD>@srv-captain--pg:5432/postgres?sslmode=disable
DATABASE_MAX_CONNS=10
JWT_SECRET=<JWT_SECRET>

LIVEKIT_API_URL=http://livekit-server:7880
LIVEKIT_WS_URL=wss://livekit.ailab.im
LIVEKIT_API_KEY=<LIVEKIT_API_KEY>
LIVEKIT_API_SECRET=<LIVEKIT_API_SECRET>
ROOM_EMPTY_TIMEOUT=300
ROOM_DEPARTURE_TIMEOUT=20
ROOM_MAX_PARTICIPANTS=50

AWS_ACCESS_KEY_ID=<S3_KEY>
AWS_SECRET_ACCESS_KEY=<S3_SECRET>
AWS_DEFAULT_REGION=ru-central1
S3_ENDPOINT_URL=https://s3.bot-assist.online
S3_BUCKET=botamin-conference
S3_PREFIX=record/
S3_FORCE_PATH_STYLE=true

TRANSCRIPTION_BASE_URL=https://groq.bot-service.ru/openai/v1
TRANSCRIPTION_API_KEY=<TRANSCRIPTION_API_KEY>
TRANSCRIPTION_MODEL=whisper-large-v3
TRANSCRIPTION_LANGUAGE=ru
TRANSCRIPTION_MODE=tracks
ELEVENLABS_API_BASE=https://elevenlabs.botamin-proxy.ru
ELEVENLABS_API_KEY=<ELEVENLABS_API_KEY>

# Summary uses the shared COMMON_* aggregator on M1.
COMMON_BASE_URL=https://api.polza.ai/api/v1
COMMON_API_KEY=<COMMON_API_KEY>

# The two toggles that make M1 enqueue-only (M2 renders):
RECORDING_LIVE_COMPOSITE_ENABLED=false
RECORDING_INPROCESS_WORKERS_ENABLED=false
```

The build compiles the SPA (`web/` → `/public`) and the Go binary into one image
(`deploy/Dockerfile`); the server serves the SPA for all non-API routes. DB
migrations run automatically on startup (Postgres advisory lock — safe with
replicas).

---

## Phase 6 — M1 LiveKit TLS proxy (CapRover app `livekit`)

Browsers need `wss://livekit.ailab.im`. A tiny Caddy reverse-proxy CapRover app
terminates HTTPS and forwards signaling to the Go Teachers Calls service.

1. **Apps → One-Click Apps/Databases** → paste `deploy/livekit-proxy/caprover-one-click.yml`
   → name the app **`livekit`** → upstream `srv-captain--meet:8080`. Keep the SFU signaling port private.
2. **HTTP Settings** → custom domain `livekit.ailab.im` → **Enable HTTPS** →
   **Force HTTPS** → turn **ON "Websocket Support"**. Container HTTP port `80`.

**Verify:**
```sh
curl -s -o /dev/null -w '%{http_code}\n' https://livekit.ailab.im/rtc/validate  # 401 without admission
```

---

## Phase 7 — M2 recording stack (egress + render worker)

```sh
# On M2 as root.
curl -fsSL https://get.docker.com | sh

# A checkout is needed only to build the app image locally.
git clone <repo-url> /opt/conference

mkdir -p /opt/conference-recording
# scp -r deploy/recording/* root@146.185.235.222:/opt/conference-recording/
cd /opt/conference-recording
cp .env.example .env       # fill in the values below
```

`/opt/conference-recording/.env`:

```ini
EGRESS_VERSION=v1.12.0
MEET_IMAGE=meet:local
PG_PASSWORD=<PG_PASSWORD>
REDIS_PASSWORD=<REDIS_PASSWORD>
LIVEKIT_API_KEY=<LIVEKIT_API_KEY>
LIVEKIT_API_SECRET=<LIVEKIT_API_SECRET>
JWT_SECRET=<JWT_SECRET>

S3_BUCKET=botamin-conference
S3_PREFIX=record/
AWS_ACCESS_KEY_ID=<S3_KEY>
AWS_SECRET_ACCESS_KEY=<S3_SECRET>

TRANSCRIPTION_BASE_URL=https://groq.bot-service.ru/openai/v1
TRANSCRIPTION_API_KEY=<TRANSCRIPTION_API_KEY>
TRANSCRIPTION_MODEL=whisper-large-v3
TRANSCRIPTION_LANGUAGE=ru
TRANSCRIPTION_MODE=tracks
ELEVENLABS_API_KEY=<ELEVENLABS_API_KEY>

SUMMARY_BASE_URL=https://api.polza.ai/api/v1
SUMMARY_API_KEY=<SUMMARY_API_KEY>
SUMMARY_MODEL=qwen/qwen3-30b-a3b
```

Build the image and start the stack:

```sh
docker build -t meet:local -f /opt/conference/deploy/Dockerfile /opt/conference
docker compose up -d
docker compose logs -f meet-worker    # expect worker loops, no DB connection errors
```

The M2 egress registers with the M1 SFU over WG and starts receiving per-track
dispatches. The worker connects to M1 Postgres (`10.13.13.1:5432`) and claims
`composite_jobs`.

**Verify M2 reaches M1:**
```sh
docker compose exec meet-worker sh -c 'nc -vz 10.13.13.1 5432 && nc -vz 10.13.13.1 6379 && nc -vz 10.13.13.1 7880'
```

---

## Phase 8 — End-to-end verification

```sh
curl -sI https://ailab.im/healthz                  # 200
curl -s  https://ailab.im/api/v1/openapi.yaml | head -1   # openapi: 3.1.0
curl -sI https://ailab.im/                         # SPA index.html
curl -s  https://livekit.ailab.im/                 # OK
```

Then, in a browser:
1. Open `https://ailab.im`, register a company, create a room.
2. Join from **two** browsers (camera/mic need the HTTPS origin; media connects
   over UDP 7882).
3. Start a recording, talk for ~30s, stop, leave the room.
4. Within a minute or two the composite MP4 + transcript + summary appear on the
   session in the cabinet. Watch `docker compose logs -f meet-worker` on M2 —
   you should see it claim the job, run ffmpeg, upload, transcribe, summarize.

If the session stays "processing", check M2 worker logs and the WG tunnel first.

---

## Updating

| Component | How |
|---|---|
| `meet` app (M1) | `caprover deploy` again (rebuilds the image). Or CapRover Deployment → upload tarball / wire up Git. |
| LiveKit stack (M1) | Bump `LIVEKIT_VERSION`/`EGRESS_VERSION` in `/opt/conference-livekit/.env`, then `docker compose pull && docker compose up -d`. |
| LiveKit proxy (M1) | Rarely changes; `caprover deploy` from `deploy/livekit-proxy/`. |
| M2 recording stack | `git -C /opt/conference pull && docker build -t meet:local -f /opt/conference/deploy/Dockerfile /opt/conference && docker compose up -d` in `/opt/conference-recording`. |

## Rollback

- `meet` app: CapRover keeps previous versions — **Deployment → revert**.
- LiveKit / recording: pin the previous image tag in the relevant `.env` and
  `docker compose up -d`.

## Troubleshooting

| Symptom | Look at |
|---|---|
| Room won't connect / no video | `7882/udp` + `7881/tcp` open? SFU `use_external_ip: true`? `docker logs conference-livekit-livekit-server-1`. |
| `wss://livekit.ailab.im` fails | `livekit` CapRover app: HTTPS + **Websocket Support** ON. Upstream `livekit-server:7880` reachable on the overlay. |
| Recording never finishes | WG tunnel (`wg show`), M2 `meet-worker` logs, `composite_jobs` rows in Postgres. Is `RECORDING_INPROCESS_WORKERS_ENABLED=false` on M1? |
| Transcription empty / wrong language | `TRANSCRIPTION_LANGUAGE=ru` must be set on M2's worker — without it Whisper auto-detects and drops Russian speech. |
| Webhooks not firing | `CONFERENCE_WEBHOOK_URL=http://srv-captain--meet:8080/...` (internal name, not the public domain). |

## Notes

- The `meet` app needs **no Redis** — rate limiting uses Postgres. Redis serves
  only the LiveKit stack.
- Egress writes recordings straight to S3; the backend passes the storage target
  per request, so **no S3 credentials live in the LiveKit stack** on M1.
- Adding render capacity = add **M3** (`10.13.13.3`) to the WG mesh running the
  same `deploy/recording/` stack; both workers pull from the shared queue.
