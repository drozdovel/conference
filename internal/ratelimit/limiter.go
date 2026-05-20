// Package ratelimit provides a small PostgreSQL-backed fixed-window limiter.
package ratelimit

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Limiter stores counters in PostgreSQL, so limits apply across all API
// replicas rather than per-process memory.
type Limiter struct {
	pool *pgxpool.Pool
}

// New builds a limiter over the shared database pool.
func New(pool *pgxpool.Pool) *Limiter { return &Limiter{pool: pool} }

// Allow increments the counter for key and reports whether it remains within
// limit for the fixed window. limit <= 0 disables the limit.
func (l *Limiter) Allow(ctx context.Context, key string, limit int, window time.Duration) (bool, error) {
	if l == nil || limit <= 0 {
		return true, nil
	}
	now := time.Now().UTC()
	cutoff := now.Add(-window)

	var count int
	err := l.pool.QueryRow(ctx, `
		INSERT INTO request_limits (key, window_start, count)
		VALUES ($1, $2, 1)
		ON CONFLICT (key) DO UPDATE SET
			window_start = CASE
				WHEN request_limits.window_start < $3 THEN $2
				ELSE request_limits.window_start
			END,
			count = CASE
				WHEN request_limits.window_start < $3 THEN 1
				ELSE request_limits.count + 1
			END
		RETURNING count`, key, now, cutoff).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("rate limit %q: %w", key, err)
	}
	return count <= limit, nil
}

// ClientIP returns the best-effort caller IP after chi's RealIP middleware has
// normalized RemoteAddr. It falls back to forwarded headers for direct use in
// tests or alternate routers.
func ClientIP(r *http.Request) string {
	if ip := strings.TrimSpace(r.RemoteAddr); ip != "" {
		if host, _, err := net.SplitHostPort(ip); err == nil {
			return host
		}
		return ip
	}
	for _, header := range []string{"X-Real-IP", "X-Forwarded-For"} {
		raw := strings.TrimSpace(r.Header.Get(header))
		if raw == "" {
			continue
		}
		if first, _, ok := strings.Cut(raw, ","); ok {
			return strings.TrimSpace(first)
		}
		return raw
	}
	return "unknown"
}
