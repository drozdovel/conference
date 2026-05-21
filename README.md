# Conference

Self-hosted video conferencing MVP built on [LiveKit](https://livekit.io). A Go
backend manages companies, users and rooms, mints join tokens, and orchestrates
call recording to S3; a React SPA provides the workspace and the in-call UI.

## Features

- **Accounts & teams** — register a company and sign in by email; admins add
  teammates. Everyone in a company shares its rooms and recordings.
- **Workspace** — create one-off conferences and permanent ("always-open")
  rooms with descriptions; archive rooms; browse recordings.
- **Room UI** — name-based join with a camera/mic pre-join check, custom video
  grid, screen share, and host controls.
- **Host controls** — mute or remove participants, start/stop recording.
- **Recording** — a composite MP4 plus a separate audio track per participant
  (suited for transcription with per-speaker attribution), uploaded to S3.
- **Programmatic admin** — a versioned `/api/v1` HTTP API with OpenAPI 3.1 docs,
  plus an MCP server that drives the whole company from Claude Code: add users,
  create rooms, query past sessions by date.
- **Scaling-ready** — stateless Go API, Redis-coordinated LiveKit, separate
  egress workers, S3 storage, idempotent webhooks.

## Architecture

```
React SPA ──HTTP──▶ Go API ──▶ Postgres        (companies, users, rooms, recordings)
    │                  │
    │                  ├──▶ LiveKit server ◀──▶ Redis
    │                  └──▶ LiveKit egress ──▶ S3   (composite MP4 + per-participant audio)
    └──────WebRTC─────────▶ LiveKit server
                           │
                  webhooks ▶ Go API   (track_published, egress_*, room_finished)
```

The LiveKit room name equals the room slug everywhere — including S3 recording
key prefixes — so a room is identifiable across all three systems.

## Prerequisites

- Go 1.26+
- Node.js 20+ / npm
- Docker + Docker Compose (for Postgres, Redis, LiveKit, egress)
- ffmpeg — strips silence from recordings before transcription; if absent,
  transcription still runs but its accuracy drops sharply

## Quick start

```sh
# 1. Configuration
cp .env.example .env          # then edit JWT_SECRET, S3_* ...

# 2. Infrastructure (postgres + redis + livekit + egress)
make docker-up

# 3. Backend (runs DB migrations on startup, serves :8080)
make run

# 4. Frontend dev server (:5173, proxies /api -> :8080)
make web-dev
```

Open <http://localhost:5173>, register your company, create a room, then
"Join as host" or share the guest link.

## Configuration

All backend settings come from environment variables (see `.env.example`):

| Variable | Purpose |
| --- | --- |
| `HTTP_ADDR` | API listen address (default `:8080`) |
| `CORS_ORIGINS` | Comma-separated SPA origins allowed by CORS |
| `DATABASE_URL` | Postgres connection string |
| `DATABASE_MAX_CONNS` | Per-process Postgres pool size; tune for replica count / PgBouncer |
| `JWT_SECRET` | Signs user session JWTs (32+ random chars) |
| `LIVEKIT_API_URL` | Server-side LiveKit endpoint |
| `LIVEKIT_WS_URL` | Public signaling URL handed to browsers |
| `LIVEKIT_API_KEY` / `LIVEKIT_API_SECRET` | Must match `deployments/livekit.yaml` and `deployments/egress.yaml` |
| `ROOM_*` | Room empty/departure timeouts, max participants |
| `S3_*` | Recording storage; recording is disabled until `S3_ACCESS_KEY`/`S3_SECRET_KEY` are set |

> The keys in `deployments/livekit.yaml` and `.env.example` are **development
> placeholders** — generate fresh credentials before any non-local deployment.

## Recording

Recording requires S3 credentials. When configured, starting a recording:

1. starts a **room-composite egress** → `recordings/<room>/<session>/composite.mp4`;
2. starts a **track egress** for each participant's audio →
   `recordings/<room>/<session>/audio-<identity>.ogg`.

Participants who join mid-recording are picked up via the `track_published`
webhook. Recording files and their S3 keys are tracked in Postgres; the admin
panel issues short-lived presigned download URLs.

## API & MCP access

The HTTP API is versioned under `/api/v1`. A hand-written OpenAPI 3.1 spec
describes every route; browse it with Swagger UI at
<http://localhost:8080/api/v1/docs>.

Beyond the 12-hour session JWT the SPA uses, the admin panel can mint
**long-lived API tokens** (Settings → API tokens). A token is company-scoped,
carries a role, can optionally expire, and is revocable; the secret (prefix
`cft_`) is shown once and stored only as a SHA-256 hash.

The API server also exposes an [MCP](https://modelcontextprotocol.io) endpoint
at `/mcp` (built in `internal/mcpserver`) — it surfaces the admin API to Claude
Code as tools: add users, create rooms, list past meeting sessions for a date
range, inspect recordings and transcripts. No separate process or port.

It is a Streamable-HTTP MCP service and holds no credential of its own. Point
Claude Code at it with an `.mcp.json` that carries an API token (minted in the
SPA, Settings → API tokens) in the `Authorization` header:

```json
{
  "mcpServers": {
    "conference": {
      "type": "http",
      "url": "http://localhost:8080/mcp",
      "headers": { "Authorization": "Bearer cft_..." }
    }
  }
}
```

The token rides in the header on every request and is never stored on the
server. The admin panel (Settings → API tokens) shows this same snippet.

## Project layout

```
cmd/server/        entrypoint, graceful shutdown
internal/config/   env loading + validation
internal/database/ pgx pool, embedded SQL migrations
internal/companies/company (tenant) model, repository, service
internal/users/    user accounts: registration, auth, team management
internal/apitokens/long-lived API tokens: mint, hash, verify, revoke
internal/rooms/    room model, repository, service
internal/recording/recording model, repository, orchestration service
internal/livekit/  room service client, join tokens, egress
internal/storage/  S3 presigner (minio-go)
internal/api/      chi router, handlers, auth, webhook receiver, OpenAPI spec
internal/mcpserver/MCP endpoint mounted at /mcp: admin API exposed as tools
deployments/       livekit.yaml, egress.yaml
web/               React 19 + Vite + Tailwind v4 SPA
```

## Make targets

| Target | Description |
| --- | --- |
| `make run` | Run the API server (applies migrations on startup) |
| `make build` | Build the API binary to `bin/server` |
| `make migrate` | Apply DB migrations and exit |
| `make tidy` | `go mod tidy` |
| `make docker-up` / `docker-down` / `docker-logs` | Manage infra |
| `make web-dev` / `web-build` | Frontend dev server / production build |
| `make e2e-api` | Start local infra + API and run the basic HTTP API e2e flow |

## Production notes

The production deployment is served from **`ailab.im`** — a single origin fronts
the SPA, the `/api/v1` HTTP API, the `/mcp` endpoint and the Swagger docs.

- Rotate `LIVEKIT_API_KEY`/`SECRET` and `JWT_SECRET`.
- Serve the built SPA (`web/dist`) behind a CDN or reverse proxy; point it at the
  API origin and set `CORS_ORIGINS=https://ailab.im` on the API.
- Build the SPA with `VITE_PUBLIC_URL=https://ailab.im` — committed in
  `web/.env.production`, so `npm run build` picks it up automatically. Vite bakes
  it into the bundle; it is the origin the Cabinet's MCP and docs links target.
- The LiveKit webhook target in `deployments/livekit.yaml` is an **internal**
  address — LiveKit reaches the API directly, not through `ailab.im`. In a
  containerised deployment use the API's compose service name, e.g.
  `http://api:8080/api/v1/media/webhook`.
- LiveKit and egress need a publicly reachable signaling URL and UDP ports;
  the bundled compose file is for local development only.
- Scale by running multiple API instances and additional egress workers;
  LiveKit coordinates through Redis. Database migrations take a Postgres
  advisory lock, and transcription jobs are claimed through Postgres so multiple
  API replicas can run the background worker safely.
