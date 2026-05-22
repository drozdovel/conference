package session

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	maxMessageRunes = 2000
	maxNameRunes    = 80

	defaultSessionLimit = 50
	maxSessionLimit     = 200

	// Bounds on a session's editable label.
	maxSessionNameRunes = 120
	maxTags             = 20
	maxTagRunes         = 40
)

// Service holds session and in-room chat business logic.
type Service struct {
	repo *Repository
}

// NewService builds a session Service.
func NewService(repo *Repository) *Service { return &Service{repo: repo} }

// EnsureLive returns the live session for a room, creating one if none exists.
// It is safe to call concurrently — a partial unique index guarantees a single
// live session per room.
func (s *Service) EnsureLive(ctx context.Context, roomID uuid.UUID, livekitRoom string) (Session, error) {
	existing, err := s.repo.LiveByRoom(ctx, livekitRoom)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return Session{}, err
	}

	created, err := s.repo.InsertLive(ctx, roomID, livekitRoom)
	if isUniqueViolation(err) {
		// A concurrent caller won the race — return their session.
		return s.repo.LiveByRoom(ctx, livekitRoom)
	}
	if err != nil {
		return Session{}, fmt.Errorf("insert session: %w", err)
	}
	return created, nil
}

// ActiveByRoom returns the live session for a room, or ErrNotFound.
func (s *Service) ActiveByRoom(ctx context.Context, livekitRoom string) (Session, error) {
	return s.repo.LiveByRoom(ctx, livekitRoom)
}

// End marks a room's live session as ended, returning ErrNotFound when the
// room has no live session.
func (s *Service) End(ctx context.Context, livekitRoom string) (Session, error) {
	return s.repo.EndByRoom(ctx, livekitRoom)
}

// ByID fetches a session by id.
func (s *Service) ByID(ctx context.Context, id uuid.UUID) (Session, error) {
	return s.repo.ByID(ctx, id)
}

// UpdateMeta sets a session's label — a free-text name and a tag set. A nil
// field is left unchanged. The name is trimmed; tags are trimmed, de-duplicated
// (case-insensitively) and capped. It returns ErrNotFound for an unknown id and
// ErrValidation for a rejected payload.
func (s *Service) UpdateMeta(ctx context.Context, id uuid.UUID, name *string, tags *[]string) (Session, error) {
	var cleanName *string
	if name != nil {
		trimmed := strings.TrimSpace(*name)
		if len([]rune(trimmed)) > maxSessionNameRunes {
			return Session{}, fmt.Errorf("%w: name must be at most %d characters", ErrValidation, maxSessionNameRunes)
		}
		cleanName = &trimmed
	}

	var cleanTags *[]string
	if tags != nil {
		normalized, err := normalizeTags(*tags)
		if err != nil {
			return Session{}, err
		}
		cleanTags = &normalized
	}

	if cleanName == nil && cleanTags == nil {
		return Session{}, fmt.Errorf("%w: nothing to update", ErrValidation)
	}
	return s.repo.UpdateMeta(ctx, id, cleanName, cleanTags)
}

// Delete permanently removes a meeting session together with its cascade-owned
// chat, transcript and participant records. The caller purges the session's
// recordings beforehand. It returns ErrNotFound for an unknown id.
func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	return s.repo.Delete(ctx, id)
}

// normalizeTags trims each tag, drops blanks, de-duplicates case-insensitively
// (keeping the first spelling) and enforces the per-tag and total caps. The
// result is always non-nil so an empty input clears the tag set.
func normalizeTags(tags []string) ([]string, error) {
	out := make([]string, 0, len(tags))
	seen := make(map[string]struct{}, len(tags))
	for _, raw := range tags {
		tag := strings.TrimSpace(raw)
		if tag == "" {
			continue
		}
		if len([]rune(tag)) > maxTagRunes {
			return nil, fmt.Errorf("%w: a tag must be at most %d characters", ErrValidation, maxTagRunes)
		}
		key := strings.ToLower(tag)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, tag)
	}
	if len(out) > maxTags {
		return nil, fmt.Errorf("%w: at most %d tags are allowed", ErrValidation, maxTags)
	}
	return out, nil
}

// HasLiveByRoom reports whether a room currently has a live session.
func (s *Service) HasLiveByRoom(ctx context.Context, roomID uuid.UUID) (bool, error) {
	return s.repo.HasLiveByRoom(ctx, roomID)
}

// ListLiveStartedBefore returns every live session older than the given
// instant — the input to the sweeper that closes meetings whose LiveKit room
// emptied without firing a room_finished webhook.
func (s *Service) ListLiveStartedBefore(ctx context.Context, before time.Time) ([]Session, error) {
	return s.repo.ListLiveStartedBefore(ctx, before)
}

// ListByCompany returns a page of a company's meeting sessions matching the
// filter, excluding sessions of private rooms the user cannot reach. Limit and
// Offset are clamped to a sane range before the query runs.
func (s *Service) ListByCompany(ctx context.Context, companyID, userID uuid.UUID, f Filter) (Page, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = defaultSessionLimit
	}
	if limit > maxSessionLimit {
		limit = maxSessionLimit
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	query := Filter{
		RoomID:        f.RoomID,
		Status:        f.Status,
		Search:        f.Search,
		From:          f.From,
		To:            f.To,
		MinDurationMS: f.MinDurationMS,
		MaxDurationMS: f.MaxDurationMS,
		Limit:         limit,
		Offset:        offset,
	}
	items, total, err := s.repo.ListByCompany(ctx, companyID, userID, query)
	if err != nil {
		return Page{}, err
	}
	if items == nil {
		items = []Summary{}
	}
	return Page{Items: items, Total: total, Limit: limit, Offset: offset}, nil
}

// Messages lists a session's chat.
func (s *Service) Messages(ctx context.Context, sessionID uuid.UUID) ([]ChatMessage, error) {
	return s.repo.MessagesBySession(ctx, sessionID)
}

// RegisterParticipant records a participant in a meeting session so the name
// the backend issued can be resolved later — notably for transcript speaker
// attribution, which must not depend on LiveKit echoing the name back.
func (s *Service) RegisterParticipant(ctx context.Context, roomSessionID uuid.UUID, identity, displayName string) error {
	identity = strings.TrimSpace(identity)
	if identity == "" {
		return fmt.Errorf("%w: missing participant identity", ErrValidation)
	}
	return s.repo.UpsertParticipant(ctx, roomSessionID, identity, strings.TrimSpace(displayName))
}

// ParticipantNames returns a meeting session's identity → display name map.
func (s *Service) ParticipantNames(ctx context.Context, roomSessionID uuid.UUID) (map[string]string, error) {
	return s.repo.ParticipantNames(ctx, roomSessionID)
}

// MeetingParticipants lists a meeting session's attendees with their join
// times — used to place each participant's audio track on the timeline.
func (s *Service) MeetingParticipants(ctx context.Context, roomSessionID uuid.UUID) ([]Participant, error) {
	return s.repo.Participants(ctx, roomSessionID)
}

// PostMessage validates and stores a chat message in a room's live session,
// creating the session if it does not exist yet.
func (s *Service) PostMessage(ctx context.Context, roomID uuid.UUID, livekitRoom, identity, name, body string) (ChatMessage, error) {
	identity = strings.TrimSpace(identity)
	name = strings.TrimSpace(name)
	body = strings.TrimSpace(body)

	if identity == "" {
		return ChatMessage{}, fmt.Errorf("%w: missing sender identity", ErrValidation)
	}
	if body == "" || len([]rune(body)) > maxMessageRunes {
		return ChatMessage{}, fmt.Errorf("%w: message must be 1..%d characters", ErrValidation, maxMessageRunes)
	}
	if len([]rune(name)) > maxNameRunes {
		return ChatMessage{}, fmt.Errorf("%w: name too long", ErrValidation)
	}

	sess, err := s.EnsureLive(ctx, roomID, livekitRoom)
	if err != nil {
		return ChatMessage{}, err
	}
	return s.repo.InsertMessage(ctx, ChatMessage{
		RoomSessionID:       sess.ID,
		ParticipantIdentity: identity,
		ParticipantName:     name,
		Body:                body,
	})
}
