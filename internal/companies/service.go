package companies

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

const (
	minNameLength = 2
	maxNameLength = 120
)

// Service holds company business logic.
type Service struct {
	repo *Repository
}

// NewService builds a company Service.
func NewService(repo *Repository) *Service {
	return &Service{repo: repo}
}

// GetByID fetches a company by id.
func (s *Service) GetByID(ctx context.Context, id uuid.UUID) (Company, error) {
	return s.repo.GetByID(ctx, id)
}

// Rename validates and applies a new company name.
func (s *Service) Rename(ctx context.Context, id uuid.UUID, name string) (Company, error) {
	clean, err := ValidateName(name)
	if err != nil {
		return Company{}, err
	}
	return s.repo.UpdateName(ctx, id, clean)
}

// ValidateName trims and length-checks a company name, returning the cleaned
// value. It is exported so registration can validate the name before a company
// row exists.
func ValidateName(name string) (string, error) {
	clean := strings.TrimSpace(name)
	if len(clean) < minNameLength || len(clean) > maxNameLength {
		return "", fmt.Errorf("%w: company name must be %d..%d characters",
			ErrValidation, minNameLength, maxNameLength)
	}
	return clean, nil
}
