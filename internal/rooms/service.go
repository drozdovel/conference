package rooms

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"
)

// ErrValidation indicates a caller-supplied payload was rejected.
var ErrValidation = errors.New("validation failed")

const (
	slugAlphabet      = "abcdefghijklmnopqrstuvwxyz0123456789"
	slugLength        = 9
	slugMaxAttempts   = 5
	maxNameLength     = 120
	maxDescLength     = 2000
	maxPasswordLength = 100
	defaultMaxPeople  = 50
	hardMaxPeople     = 500
)

// slugPattern accepts a 3..40 character slug of lowercase letters, digits and
// hyphens that starts and ends with an alphanumeric. It is permissive enough
// for the auto-generated random slugs and for human-chosen ones like
// "alexey-personal".
var slugPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{1,38}[a-z0-9])$`)

// validateSlug reports whether a caller-supplied slug is well-formed.
func validateSlug(slug string) error {
	if !slugPattern.MatchString(slug) {
		return fmt.Errorf(
			"%w: slug must be 3..40 characters of lowercase letters, digits and hyphens",
			ErrValidation)
	}
	return nil
}

// ValidatePasswordLobby enforces that a room's password and waiting room travel
// together: a waiting room requires a password, and a password requires a
// waiting room. password is expected to be already trimmed.
func ValidatePasswordLobby(password string, waitingRoom bool) error {
	if (password != "") != waitingRoom {
		return fmt.Errorf(
			"%w: a waiting room requires a password, and a password requires a waiting room",
			ErrValidation)
	}
	return nil
}

// dedupeUUIDs returns ids with the nil UUID and duplicates removed, preserving
// first-seen order. It returns nil for an empty result.
func dedupeUUIDs(ids []uuid.UUID) []uuid.UUID {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[uuid.UUID]struct{}, len(ids))
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if id == uuid.Nil {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// Service holds room business logic.
type Service struct {
	repo *Repository
}

// NewService builds a room Service.
func NewService(repo *Repository) *Service {
	return &Service{repo: repo}
}

// Create validates the input, allocates a unique slug and persists the room
// under the caller's company.
func (s *Service) Create(ctx context.Context, in CreateInput) (Room, error) {
	if in.CompanyID == uuid.Nil {
		return Room{}, fmt.Errorf("%w: company is required", ErrValidation)
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || len(name) > maxNameLength {
		return Room{}, fmt.Errorf("%w: name must be 1..%d characters", ErrValidation, maxNameLength)
	}
	if len(in.Description) > maxDescLength {
		return Room{}, fmt.Errorf("%w: description too long", ErrValidation)
	}
	maxPeople := in.MaxParticipants
	if maxPeople <= 0 {
		maxPeople = defaultMaxPeople
	}
	if maxPeople > hardMaxPeople {
		return Room{}, fmt.Errorf("%w: maxParticipants exceeds %d", ErrValidation, hardMaxPeople)
	}

	password := strings.TrimSpace(in.Password)
	if len(password) > maxPasswordLength {
		return Room{}, fmt.Errorf("%w: password must be at most %d characters", ErrValidation, maxPasswordLength)
	}
	if err := ValidatePasswordLobby(password, in.WaitingRoom); err != nil {
		return Room{}, err
	}
	passwordHash, err := HashPassword(password)
	if err != nil {
		return Room{}, err
	}

	slug, err := s.resolveSlug(ctx, in.Slug)
	if err != nil {
		return Room{}, err
	}

	room := Room{
		Slug:            slug,
		Name:            name,
		Description:     strings.TrimSpace(in.Description),
		Status:          StatusActive,
		PasswordHash:    passwordHash,
		WaitingRoom:     in.WaitingRoom,
		PrivateSessions: in.PrivateSessions,
		ScheduledAt:     in.ScheduledAt,
		MaxParticipants: maxPeople,
	}
	companyID := in.CompanyID
	room.CompanyID = &companyID
	if in.OwnerID != uuid.Nil {
		ownerID := in.OwnerID
		room.OwnerID = &ownerID
	}
	created, err := s.repo.Insert(ctx, room, dedupeUUIDs(in.MemberIDs))
	if err != nil {
		return Room{}, err
	}
	return s.withMembers(ctx, created)
}

// List returns every room in a company that the given user may reach.
func (s *Service) List(ctx context.Context, companyID, userID uuid.UUID) ([]Room, error) {
	return s.repo.List(ctx, companyID, userID)
}

// GetByID fetches a room by id within a company, denying it (as ErrNotFound)
// when the room is private and the user is neither its owner nor a member.
func (s *Service) GetByID(ctx context.Context, companyID, userID, id uuid.UUID) (Room, error) {
	room, err := s.repo.GetByID(ctx, companyID, userID, id)
	if err != nil {
		return Room{}, err
	}
	return s.withMembers(ctx, room)
}

// withMembers populates a room's private-session access list, so every
// single-room read returns a complete Room.
func (s *Service) withMembers(ctx context.Context, room Room) (Room, error) {
	members, err := s.repo.ListMembers(ctx, room.ID)
	if err != nil {
		return Room{}, fmt.Errorf("list room members: %w", err)
	}
	room.MemberIDs = members
	return room, nil
}

// GetByIDUnscoped fetches a room by id with no company scope. It is reserved
// for the room-host control path, which authorizes by a room-scoped token.
func (s *Service) GetByIDUnscoped(ctx context.Context, id uuid.UUID) (Room, error) {
	return s.repo.GetByIDUnscoped(ctx, id)
}

// GetBySlug fetches a room by slug.
func (s *Service) GetBySlug(ctx context.Context, slug string) (Room, error) {
	return s.repo.GetBySlug(ctx, strings.TrimSpace(slug))
}

// Update applies a partial update after validating the supplied fields, scoped
// to the caller's company and to rooms the user may reach. The password ⇄
// waiting-room coupling is checked by the caller, which knows the room's
// pre-update state.
func (s *Service) Update(ctx context.Context, companyID, userID, id uuid.UUID, in UpdateInput) (Room, error) {
	if in.Slug != nil {
		trimmed := strings.TrimSpace(*in.Slug)
		if err := validateSlug(trimmed); err != nil {
			return Room{}, err
		}
		in.Slug = &trimmed
	}
	if in.Name != nil {
		trimmed := strings.TrimSpace(*in.Name)
		if trimmed == "" || len(trimmed) > maxNameLength {
			return Room{}, fmt.Errorf("%w: name must be 1..%d characters", ErrValidation, maxNameLength)
		}
		in.Name = &trimmed
	}
	if in.Description != nil && len(*in.Description) > maxDescLength {
		return Room{}, fmt.Errorf("%w: description too long", ErrValidation)
	}
	if in.Password != nil {
		trimmed := strings.TrimSpace(*in.Password)
		if len(trimmed) > maxPasswordLength {
			return Room{}, fmt.Errorf("%w: password must be at most %d characters", ErrValidation, maxPasswordLength)
		}
		hash, err := HashPassword(trimmed)
		if err != nil {
			return Room{}, err
		}
		in.Password = &hash
	}
	if in.MaxParticipants != nil && (*in.MaxParticipants <= 0 || *in.MaxParticipants > hardMaxPeople) {
		return Room{}, fmt.Errorf("%w: maxParticipants must be 1..%d", ErrValidation, hardMaxPeople)
	}
	if in.MemberIDs != nil {
		deduped := dedupeUUIDs(*in.MemberIDs)
		in.MemberIDs = &deduped
	}
	updated, err := s.repo.Update(ctx, companyID, userID, id, in)
	if err != nil {
		return Room{}, err
	}
	return s.withMembers(ctx, updated)
}

// Archive soft-deletes a room: it stays in the database but is no longer
// joinable. It is scoped to the caller's company and to rooms the user may
// reach.
func (s *Service) Archive(ctx context.Context, companyID, userID, id uuid.UUID) (Room, error) {
	room, err := s.repo.SetStatus(ctx, companyID, userID, id, StatusArchived)
	if err != nil {
		return Room{}, err
	}
	return s.withMembers(ctx, room)
}

// Reactivate restores an archived room to active, making it joinable again. It
// is scoped to the caller's company and to rooms the user may reach.
func (s *Service) Reactivate(ctx context.Context, companyID, userID, id uuid.UUID) (Room, error) {
	room, err := s.repo.SetStatus(ctx, companyID, userID, id, StatusActive)
	if err != nil {
		return Room{}, err
	}
	return s.withMembers(ctx, room)
}

// resolveSlug returns the slug to persist for a new room: a caller-supplied one
// (after validating its shape and confirming it is free) or a freshly allocated
// random slug when the caller did not provide one.
func (s *Service) resolveSlug(ctx context.Context, supplied string) (string, error) {
	supplied = strings.TrimSpace(supplied)
	if supplied == "" {
		return s.allocateSlug(ctx)
	}
	if err := validateSlug(supplied); err != nil {
		return "", err
	}
	exists, err := s.repo.SlugExists(ctx, supplied)
	if err != nil {
		return "", fmt.Errorf("check slug: %w", err)
	}
	if exists {
		return "", fmt.Errorf("%w: slug already taken", ErrValidation)
	}
	return supplied, nil
}

func (s *Service) allocateSlug(ctx context.Context) (string, error) {
	for attempt := 0; attempt < slugMaxAttempts; attempt++ {
		slug, err := randomSlug()
		if err != nil {
			return "", err
		}
		exists, err := s.repo.SlugExists(ctx, slug)
		if err != nil {
			return "", fmt.Errorf("check slug: %w", err)
		}
		if !exists {
			return slug, nil
		}
	}
	return "", fmt.Errorf("could not allocate a unique slug after %d attempts", slugMaxAttempts)
}

func randomSlug() (string, error) {
	buf := make([]byte, slugLength)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("read random: %w", err)
	}
	out := make([]byte, slugLength)
	for i, b := range buf {
		out[i] = slugAlphabet[int(b)%len(slugAlphabet)]
	}
	return string(out), nil
}
