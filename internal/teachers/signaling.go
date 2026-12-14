package teachers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/livekit/protocol/auth"
)

func (s *Server) signaling(target *url.URL) http.HandlerFunc {
	proxy := &httputil.ReverseProxy{Rewrite: func(request *httputil.ProxyRequest) {
		request.SetURL(target)
		request.Out.Header.Del("Cookie")
	}}
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		token := r.URL.Query().Get("access_token")
		if token == "" {
			token = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		}
		if len(token) > 8192 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		verifier, err := auth.ParseAPIToken(token)
		if err != nil || verifier.APIKey() != s.cfg.LiveKit.APIKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, grants, err := verifier.Verify(s.cfg.LiveKit.APISecret)
		if err != nil || grants.Video == nil || !grants.Video.RoomJoin {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		callID, channel, ownRoom := s.mediaRoom(grants.Video.Room)
		if !ownRoom {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		select {
		case s.sockets <- struct{}{}:
			defer func() { <-s.sockets }()
		default:
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		allowed, err := s.checkJoin(r.Context(), audience{callID, channel}, verifier.Identity())
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if !allowed {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		proxy.ServeHTTP(w, r)
	}
}

func validIdentity(identity string) bool {
	kind, id, found := strings.Cut(identity, ":")
	_, err := uuid.Parse(id)
	return found && len(id) == 36 && err == nil && (kind == "account" || kind == "guest")
}

func (s *Server) allowedParticipants(ctx context.Context, callID, channel string, identities []string) (map[string]bool, error) {
	if _, err := uuid.Parse(callID); err != nil {
		return nil, err
	}
	for _, id := range identities {
		if !validIdentity(id) {
			return nil, fmt.Errorf("invalid media identity")
		}
	}
	body, err := json.Marshal(struct {
		CallID     string   `json:"callId"`
		Identities []string `json:"identities"`
		Channel    string   `json:"channel,omitempty"`
	}{callID, identities, channel})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(s.cfg.TeachersCallWebhookURL, "/")+"/participants", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.cfg.TeachersCallWebhookToken)
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errTransient, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == 502 || resp.StatusCode == 503 || resp.StatusCode == 504 {
			return nil, fmt.Errorf("%w: HTTP %d", errTransient, resp.StatusCode)
		}
		return nil, fmt.Errorf("participant authorization returned HTTP %d", resp.StatusCode)
	}
	var permitted []string
	if err := json.NewDecoder(resp.Body).Decode(&permitted); err != nil {
		return nil, err
	}
	allowed := make(map[string]bool, len(permitted))
	for _, identity := range permitted {
		allowed[identity] = true
	}
	return allowed, nil
}

var errTransient = errors.New("participant authorization unavailable")

func (s *Server) watchAccess(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !s.claimScan(ctx, "access", 4) {
				continue
			}
			if err := s.recheckRooms(ctx); err != nil && ctx.Err() == nil {
				s.log.Warn("recheck call access", "err", err)
			}
		}
	}
}

func (s *Server) recheckRooms(ctx context.Context) error {
	list, cancel := context.WithTimeout(ctx, 4*time.Second)
	rooms, err := s.lk.ListRooms(list)
	cancel()
	if err != nil {
		return err
	}
	var g sync.WaitGroup
	defer g.Wait()
	gate := make(chan struct{}, 4)
	for _, room := range rooms {
		callID, channel, ownRoom := s.mediaRoom(room.Name)
		if !ownRoom || room.NumParticipants == 0 {
			continue
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case gate <- struct{}{}:
		}
		g.Go(func() {
			defer func() { <-gate }()
			if err := s.recheckRoom(ctx, room.Name, callID, channel); err != nil {
				s.log.Warn("recheck room access", "room", room.Name, "err", err)
			}
		})
	}
	return nil
}

func (s *Server) recheckRoom(ctx context.Context, room, callID, channel string) error {
	list, stop := context.WithTimeout(ctx, 4*time.Second)
	participants, err := s.lk.ListParticipants(list, room)
	stop()
	if err != nil {
		return err
	}
	humans := make([]string, 0, len(participants))
	for _, participant := range participants {
		if isHuman(participant) && validIdentity(participant.Identity) {
			humans = append(humans, participant.Identity)
		}
	}
	if len(humans) == 0 && len(participants) == 0 {
		return nil
	}
	allowed := map[string]bool{}
	if len(humans) != 0 {
		budget, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		allowed, err = s.allowedParticipants(budget, callID, channel, humans)
		if errors.Is(err, errTransient) && budget.Err() == nil {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(100 * time.Millisecond):
			}
			allowed, err = s.allowedParticipants(budget, callID, channel, humans)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			s.log.Warn("call access unavailable", "room", room, "err", err)
		}
	}
	for _, p := range participants {
		if isHuman(p) && !allowed[p.Identity] {
			budget, stop := context.WithTimeout(ctx, 3*time.Second)
			err := s.lk.RemoveParticipant(budget, room, p.Identity)
			stop()
			if err != nil && !roomMissing(err) {
				s.log.Warn("disconnect revoked participant", "room", room, "err", err)
			}
		}
	}
	return nil
}
