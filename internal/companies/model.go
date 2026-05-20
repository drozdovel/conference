// Package companies owns company (tenant) records. A company groups users and
// rooms; every authenticated request is scoped to exactly one company.
package companies

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

// ErrNotFound is returned when a company lookup matches no row.
var ErrNotFound = errors.New("company not found")

// ErrValidation indicates a caller-supplied payload was rejected.
var ErrValidation = errors.New("validation failed")

// Company is a tenant: it owns users and rooms.
type Company struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}
