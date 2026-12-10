# syntax=docker/dockerfile:1
FROM golang:1.27.5 AS build
WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /teachers-calls ./cmd/server

FROM alpine:3.21
RUN apk add --no-cache ca-certificates ffmpeg && adduser -D -u 10001 app
COPY --from=build /teachers-calls /usr/local/bin/teachers-calls
USER app
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=25s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8080/healthz >/dev/null 2>&1 || exit 1
ENTRYPOINT ["teachers-calls"]
