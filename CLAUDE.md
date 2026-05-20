# CLAUDE.md

Guidance for working in this repository.

## What this is

A self-hosted video conferencing MVP on LiveKit: a Go API + a React SPA.
Multi-tenant — every user belongs to a company, and all data is company-scoped.
See `README.md` for setup and architecture.

## Build & verify

```sh
go build ./...      # backend compiles
go vet ./...        # backend static checks
cd web && npm run build   # frontend type-checks (tsc) + builds (vite)
```

Run the backend with `make run` (it applies DB migrations on startup) and the
frontend with `make web-dev`.

## Layout & conventions

- **Backend** (`cmd/`, `internal/`): Go 1.26, chi router, pgx/v5 (pgxpool),
  `slog` logging, `server-sdk-go/v2` for LiveKit. Migrations are embedded SQL in
  `internal/database/migrations` and run automatically at startup.
- **Frontend** (`web/`): React 19, Vite, Tailwind v4 (CSS-based config in
  `src/index.css`), shadcn-style components under `src/components/ui`. Dark
  theme only. Path alias `@/` → `web/src/`.
- **Package naming**: the internal `internal/livekit` package is imported as
  `lk` wherever `github.com/livekit/protocol/livekit` is also used — keep that
  alias to avoid the name clash.
- A room's slug is used as the LiveKit room name and as the S3 key prefix for
  its recordings. Keep that identity intact.
- **MCP endpoint** (`internal/mcpserver`): the admin API exposed to MCP clients
  such as Claude Code, mounted at `POST /mcp` on the API server itself — no
  separate process or port. It is a Streamable-HTTP MCP service and a thin
  in-process client of `/api/v1`. It holds no credential of its own — each
  inbound MCP request must carry an `Authorization: Bearer` token (a `cft_` API
  token), which is forwarded to the API as the caller's identity.

## API surface

The whole HTTP API is versioned under `/api/v1` (only `/healthz` sits at the
root). A hand-written OpenAPI 3.1 spec is served at `GET /api/v1/openapi.yaml`
and rendered by Swagger UI at `GET /api/v1/docs` — both public (a contract is
not a secret).

- Public: `POST /api/v1/auth/register`, `POST /api/v1/auth/login`,
  `GET /api/v1/rooms/{slug}`, `POST /api/v1/rooms/{slug}/join`, room chat,
  `POST /api/v1/media/webhook`, `GET /api/v1/docs` + `openapi.yaml`.
- Authenticated (Bearer): `GET /api/v1/auth/me`; under `/api/v1/admin` —
  company read/rename, team list/create/update/delete, API tokens
  list/mint/revoke, rooms CRUD + `reactivate`, participant
  `mute`/`remove`, recording `start`/`stop`/`active`, recordings listing,
  presigned URLs, per-room and company-wide meeting sessions
  (`GET /admin/sessions?from&to&roomId&status`). Mutations are admin-only.

## Tenancy & auth

Every company is a tenant: `companies` own `users` (roles `admin`/`member`) and
`rooms` (migration 004 added `rooms.company_id`/`owner_id`). The session JWT
carries the user id (subject), `cid` (company) and `role`. `requireAuth` accepts
either that JWT or a long-lived API token (prefix `cft_`, stored SHA-256-hashed
in `api_tokens`, company-scoped and revocable — migration 005); both yield the
same request `identity`. `requireRole` gates admin-only mutations.
Scope every company-owned query by `company_id`: room lookups by id already are,
so id-addressed resources (sessions, recording files) verify their room's
company via `ensureRoomInCompany`. The public join path (`GetBySlug`) stays
unscoped — slugs are globally unique.

## Recording model

`recording_sessions` (one active per room, enforced by a partial unique index)
own `recording_files`: one `composite_video` (MP4) plus one `participant_audio`
(OGG/Opus) per participant. Webhooks (`track_published`, `egress_*`,
`room_finished`) keep file state in sync; handlers must stay idempotent.

## House rules

- Immutability: never mutate; build new objects/slices.
- Validate all input at boundaries; parameterized SQL only.
- No hardcoded secrets — config comes from env via `internal/config`. The keys
  in `deployments/` and `.env.example` are dev placeholders, clearly marked.
- Small focused files (<800 lines), small functions (<50 lines), early returns.
- Error messages to clients must not leak internals; log detail server-side.
