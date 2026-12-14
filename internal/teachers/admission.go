package teachers

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

var errCallEnded = errors.New("call ended")

// Check the call again after provisioning: LiveKit may have been slow while
// another request archived the call. A listener must never create a room.
func (s *Server) ensureRoom(ctx context.Context, room string, capacity uint32, create bool) error {
	callID, _, ok := s.mediaRoom(room)
	if !ok {
		return errCallEnded
	}
	result := s.prepares.DoChan(fmt.Sprintf("%s/%d/%t", room, capacity, create), func() (any, error) {
		budget, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		active := func() error {
			var exists bool
			if err := s.db.QueryRow(budget, `SELECT EXISTS (SELECT 1 FROM rooms
				WHERE id = $1 AND teachers_mode IS NOT NULL AND status = 'active')`, callID).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				return errCallEnded
			}
			return nil
		}
		if err := active(); err != nil || !create {
			return nil, err
		}
		if err := s.lk.EnsureRoom(budget, room, capacity); err != nil {
			return nil, err
		}
		return nil, active()
	})
	select {
	case <-ctx.Done():
		return ctx.Err()
	case r := <-result:
		return r.Err
	}
}

type audience struct{ call, channel string }
type admission struct {
	mu      sync.Mutex
	pending map[audience]*batch
	queued  int
	workers chan struct{}
}
type batch struct {
	identities []string
	done       chan struct{}
	allowed    map[string]bool
	err        error
}

// Snapshot and detach before sending. A later reconnect cannot reuse a previous decision.
func (s *Server) checkJoin(ctx context.Context, key audience, id string) (bool, error) {
	if !validIdentity(id) {
		return false, nil
	}
	a := &s.admission
	a.mu.Lock()
	if a.queued >= 1024 {
		a.mu.Unlock()
		return false, errors.New("admission queue full")
	}
	a.queued++
	b := a.pending[key]
	if b == nil {
		if a.pending == nil {
			a.pending = make(map[audience]*batch)
			a.workers = make(chan struct{}, 8)
		}
		b = &batch{done: make(chan struct{})}
		a.pending[key] = b
		time.AfterFunc(10*time.Millisecond, func() { s.flushAudience(key, b) })
	}
	b.identities = append(b.identities, id)
	if len(b.identities) == 50 {
		delete(a.pending, key)
	}
	a.mu.Unlock()
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case <-b.done:
		return b.allowed[id], b.err
	}
}

func (s *Server) flushAudience(key audience, b *batch) {
	a := &s.admission
	a.mu.Lock()
	if a.pending[key] == b {
		delete(a.pending, key)
	}
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.queued -= len(b.identities)
		a.mu.Unlock()
		close(b.done)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	select {
	case <-ctx.Done():
		b.err = ctx.Err()
		return
	case a.workers <- struct{}{}:
	}
	defer func() { <-a.workers }()
	ids := make([]string, 0, len(b.identities))
	seen := make(map[string]bool)
	for _, id := range b.identities {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	b.allowed, b.err = s.allowedParticipants(ctx, key.call, key.channel, ids)
}

// Claim a periodic scan across replicas without holding a connection for the scan.
func (s *Server) claimScan(ctx context.Context, name string, seconds int) bool {
	budget, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	tag, err := s.db.Exec(budget, `INSERT INTO teachers_maintenance_leases(name,expires_at)
 VALUES($1,now()+make_interval(secs=>$2)) ON CONFLICT(name) DO UPDATE SET expires_at=EXCLUDED.expires_at
 WHERE teachers_maintenance_leases.expires_at<=now()`, s.roomPrefix+name, seconds)
	if err != nil {
		s.log.Warn("claim maintenance scan", "err", err)
		return name == "access"
	}
	return tag.RowsAffected() == 1
}
