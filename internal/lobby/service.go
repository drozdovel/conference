package lobby

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// maxNameRunes bounds a guest's display name, matching the limit the join
// handler enforces elsewhere.
const maxNameRunes = 80

// Service holds waiting-room business logic.
type Service struct {
	repo *Repository
}

// NewService builds a lobby Service.
func NewService(repo *Repository) *Service { return &Service{repo: repo} }

// Create records a new pending lobby request for a guest waiting to enter a
// room.
func (s *Service) Create(ctx context.Context, roomID uuid.UUID, displayName string) (Request, error) {
	if roomID == uuid.Nil {
		return Request{}, fmt.Errorf("%w: room is required", ErrValidation)
	}
	name := strings.TrimSpace(displayName)
	if name == "" {
		return Request{}, fmt.Errorf("%w: a display name is required", ErrValidation)
	}
	if len([]rune(name)) > maxNameRunes {
		return Request{}, fmt.Errorf("%w: name too long", ErrValidation)
	}
	return s.repo.Insert(ctx, roomID, name)
}

// Get fetches a lobby request by id, or returns ErrNotFound.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (Request, error) {
	return s.repo.ByID(ctx, id)
}

// ListPending returns a room's pending lobby requests, oldest first.
func (s *Service) ListPending(ctx context.Context, roomID uuid.UUID) ([]Request, error) {
	return s.repo.ListPending(ctx, roomID)
}

// Decide admits or denies a pending lobby request. It returns ErrNotFound when
// the request does not exist or has already been decided.
func (s *Service) Decide(ctx context.Context, id uuid.UUID, admit bool) (Request, error) {
	status := StatusDenied
	if admit {
		status = StatusAdmitted
	}
	return s.repo.SetStatus(ctx, id, status)
}
