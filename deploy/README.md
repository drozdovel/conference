# Deploy — Conference platform (production)

Target host: **146.185.235.152** (CapRover). Domain: **ailab.im**.

This folder holds everything needed to stand the platform up on a fresh server
or move it to another one.

> ## 📗 Step-by-step runbooks (start here)
>
> Two self-contained, agent-executable runbooks — hand either to Claude / Codex
> with root SSH to fresh servers ("here are the servers, deploy"):
>
> - **[DEPLOY_CAPROVER.md](DEPLOY_CAPROVER.md)** — reproduce the **current
>   production** topology exactly: CapRover on M1 + a WireGuard-linked recording
>   box M2. This is the authoritative description of what runs today.
> - **[DEPLOY_K3S.md](DEPLOY_K3S.md)** — the same app on a **k3s** cluster
>   (2–3 nodes) with plain Kubernetes manifests ([`k3s/`](k3s/)) instead of
>   CapRover. Drops the WireGuard mesh + socat bridges in favour of the cluster
>   network.
>
> The sections below are background/reference for the CapRover path; the runbook
> supersedes them where they differ (e.g. the app is named `meet`, not
> `conference`, and recording is split across M1+M2).

## Architecture

```
                          ┌─────────────────────────── 146.185.235.152 ───────────────────────────┐
  browser                 │                                                                       │
    │  https://ailab.im    │   CapRover (Docker Swarm)              docker compose (this folder)    │
    ├─────────────────────▶│   ┌──────────────────────┐            ┌──────────────────────────┐    │
    │                      │   │ conference (monolith)│            │ livekit-server (SFU)     │    │
    │  wss://livekit       │   │  Go API + React SPA  │            │  signaling :7880         │    │
    ├─────────────────────▶│   ├──────────────────────┤            │  media  :7881/tcp        │◀───┼── media
    │                      │   │ livekit (Caddy proxy)│───────────▶│         :7882/udp        │◀───┼── (UDP)
    │                      │   ├──────────────────────┤            ├──────────────────────────┤    │
    │                      │   │ pg · redis (one-click)│◀──────────│ egress (recorder)        │    │
    │                      │   └──────────────────────┘            └──────────────────────────┘    │
    │                      │            all containers share `captain-overlay-network`             │
                           └───────────────────────────────────────────────────────────────────────┘
```

- **conference** — one container serving the HTTP API *and* the built SPA
  (`deploy/Dockerfile`). CapRover app, custom domain `ailab.im`.
- **livekit-server + egress** — `docker compose` stack (`deploy/livekit/`), run
  directly on the host for full control of the WebRTC media ports and the
  headless-Chrome capability.
- **livekit** — a tiny Caddy reverse-proxy CapRover app (`deploy/livekit-proxy/`)
  that terminates HTTPS for `wss://livekit.ailab.im` and forwards to the SFU.
- **pg / redis** — existing CapRover one-click apps, reused as-is.

Everything talks over CapRover's `captain-overlay-network`, so services resolve
each other by name (`srv-captain--pg`, `srv-captain--redis`, `livekit-server`,
`srv-captain--conference`). Only LiveKit media ports are published on the host.

## Already done on 146.185.235.152

- CapRover installed (Docker CE 29.5.2).
- DNS: `ailab.im`, `conference.ailab.im`, `livekit.ailab.im` → 146.185.235.152.
- `srv-captain--pg` (Postgres 17) and `srv-captain--redis` running.

## Secrets

`deploy/conference.env` and `deploy/livekit/.env` hold the real production
values and are **gitignored**. The `*.example` files are the committed
templates. `LIVEKIT_API_KEY` / `LIVEKIT_API_SECRET` must be identical in both
env files.

---

## 0. CapRover root domain + HTTPS

In the CapRover dashboard (`http://146.185.235.152:3000`):

1. **Settings → root domain** — set a root domain, e.g. `cap.ailab.im` (point
   a wildcard `*.cap.ailab.im` at the server first if you want per-app
   subdomains). Enable HTTPS and force HTTPS for the dashboard.
2. Change the default dashboard password.

## 1. Conference app (monolith)

1. **Apps → Create A New App** → name `conference`. Leave "has persistent data"
   off (state lives in Postgres + S3).
2. **App Configs → Environmental Variables** → bulk-edit, paste the contents of
   `deploy/conference.env`. Save & Update.
3. Deploy the image. From a checkout of this repo on your machine:
   ```sh
   npm i -g caprover            # once
   caprover login               # point at http://146.185.235.152:3000
   caprover deploy              # uses /captain-definition -> deploy/Dockerfile
   ```
   (Or: **Deployment → upload a tarball** of the repo, or wire up Git.)
4. **HTTP Settings** → add custom domain `ailab.im` → **Enable HTTPS** → **Force
   HTTPS**. Container HTTP port stays `8080`.

The build compiles the SPA (`web/` → `public/`) and the Go binary into one
image; the server serves the SPA for all non-API routes. DB migrations run
automatically on startup against the `postgres` database.

## 2. LiveKit media stack

Copy this folder to the server and bring the stack up:

```sh
scp -r deploy/livekit root@146.185.235.152:/opt/conference-livekit
ssh root@146.185.235.152
cd /opt/conference-livekit
# .env is gitignored — copy it up separately, or recreate from .env.example:
#   cp .env.example .env  &&  edit
docker compose up -d
docker compose logs -f          # check: "starting LiveKit server"
```

The stack joins `captain-overlay-network`, reuses `srv-captain--redis`, and
publishes `7881/tcp` + `7882/udp` on the host.

## 3. LiveKit TLS proxy

Deploy `deploy/livekit-proxy/` as a CapRover app so `wss://livekit.ailab.im`
gets a certificate:

1. **Create A New App** → name `livekit` (must match — Caddy upstream and the
   compose alias depend on it being reachable on the overlay).
2. Deploy from `deploy/livekit-proxy/`:
   ```sh
   cd deploy/livekit-proxy && caprover deploy
   ```
   (Or upload the folder as a tarball.)
3. **HTTP Settings** → custom domain `livekit.ailab.im` → **Enable HTTPS** →
   **Force HTTPS** → turn **ON** "Websocket Support". Container HTTP port `80`.

## 4. Firewall

Open the media ports for inbound WebRTC (ufw is currently inactive — verify any
provider-side firewall too):

```sh
# only if ufw is enabled — and keep SSH open:
ufw allow 22/tcp
ufw allow 7881/tcp
ufw allow 7882/udp
```

## 5. Verify

```sh
curl -sI https://ailab.im/healthz                       # 200
curl -s  https://ailab.im/api/v1/openapi.yaml | head    # API reachable
curl -sI https://ailab.im/                              # SPA index.html
curl -s  https://livekit.ailab.im/                      # LiveKit: "OK"
```

Then open `https://ailab.im`, create a room, and join from two browsers —
camera/mic require the HTTPS origin, and media should connect over UDP 7882.
Start a recording to exercise egress.

---

## Updating

- **Conference app** — `caprover deploy` again (rebuilds the image).
- **LiveKit stack** — `docker compose pull && docker compose up -d` after
  bumping `LIVEKIT_VERSION` / `EGRESS_VERSION` in `.env`.
- **LiveKit proxy** — rarely changes; `caprover deploy` from `livekit-proxy/`.

## Rollback

- Conference app: CapRover keeps previous versions — **Deployment → revert**.
- LiveKit: pin the previous tag in `.env` and `docker compose up -d`.

## Notes

- The conference app needs no Redis — rate limiting uses Postgres. Redis is
  only for the LiveKit stack.
- Egress writes recordings straight to S3; the backend passes the storage
  target per request, so no S3 credentials live in the LiveKit stack.
- Webhooks go to the internal address `srv-captain--conference:8080`, not the
  public domain — no pointless round-trip through the reverse proxy.
