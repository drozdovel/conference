# syntax=docker/dockerfile:1
#
# Conference — monolith image: one container serves the HTTP API *and* the
# built React SPA (the Go server reads it from ./public). Deployed to CapRover
# via the repository-root /captain-definition.

# ── 1. Frontend ─────────────────────────────────────────────────────────────
FROM node:22-alpine AS web
WORKDIR /web
# Manifests first — `npm ci` is cached until dependencies actually change.
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
# Vite is configured to emit to ../public (web/vite.config.ts) -> /public.
RUN npm run build

# ── 2. Backend ──────────────────────────────────────────────────────────────
FROM golang:1.26 AS api
WORKDIR /build
# Manifests first — module download is cached until go.mod/go.sum change.
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Pure-Go build (pgx, chi, server-sdk-go, aws-sdk-go) — no CGO. Produces a
# fully static binary; SQL migrations and the OpenAPI spec are embedded.
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /server ./cmd/server

# ── 3. Runtime ──────────────────────────────────────────────────────────────
FROM alpine:3.21
# ca-certificates: outbound TLS (S3 storage, transcription provider).
# tzdata: correct timestamps.  wget: container HEALTHCHECK probe.
# ffmpeg: required by internal/transcription/audio.go to strip silence from
# per-participant audio before transcription — without it Whisper opens its
# decode window on silence and hallucinates text instead of the real speech.
RUN apk add --no-cache ca-certificates tzdata wget ffmpeg && \
    adduser -D -u 10001 app

WORKDIR /app
COPY --from=api /server /usr/local/bin/conference
COPY --from=web /public ./public

USER app
# Listens on :8080 (HTTP_ADDR). Other config comes from env vars; database
# migrations run automatically on startup.
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=5s --start-period=25s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8080/healthz >/dev/null 2>&1 || exit 1

ENTRYPOINT ["conference"]
