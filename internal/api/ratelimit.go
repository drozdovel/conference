package api

import (
	"fmt"
	"net/http"
	"time"

	"github.com/botassist/conference/internal/ratelimit"
)

func (s *Server) rateLimit(scope string, limit int, window time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := fmt.Sprintf("%s:%s", scope, ratelimit.ClientIP(r))
			ok, err := s.limiter.Allow(r.Context(), key, limit, window)
			if err != nil {
				s.log.Error("rate limit", "err", err, "scope", scope)
				writeError(w, http.StatusInternalServerError, "could not check request limit")
				return
			}
			if !ok {
				writeError(w, http.StatusTooManyRequests, "too many requests; try again later")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
