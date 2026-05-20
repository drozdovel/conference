// Package users owns user accounts: registration, authentication and the
// company team. Every user belongs to exactly one company.
package users

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

// Domain errors returned by the users package.
var (
	ErrNotFound           = errors.New("user not found")
	ErrValidation         = errors.New("validation failed")
	ErrEmailTaken         = errors.New("email already registered")
	ErrInvalidCredentials = errors.New("invalid email or password")
	ErrLastAdmin          = errors.New("cannot remove the company's last admin")
)

// Role is a user's permission level within their company.
type Role string

const (
	// RoleAdmin can manage the company and add users.
	RoleAdmin Role = "admin"
	// RoleMember can create and view rooms but not manage the team.
	RoleMember Role = "member"
)

// Valid reports whether r is a recognised role.
func (r Role) Valid() bool { return r == RoleAdmin || r == RoleMember }

// User is an account belonging to one company. PasswordHash never leaves the
// server: the json:"-" tag keeps it out of every API response.
type User struct {
	ID           uuid.UUID `json:"id"`
	CompanyID    uuid.UUID `json:"companyId"`
	Email        string    `json:"email"`
	Name         string    `json:"name"`
	Role         Role      `json:"role"`
	PasswordHash string    `json:"-"`
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

// RegisterInput is the payload for registering a brand-new company together
// with its first user, who becomes the company admin.
type RegisterInput struct {
	CompanyName string
	Name        string
	Email       string
	Password    string
}

// CreateInput is the payload for an admin adding a user to an existing company.
type CreateInput struct {
	CompanyID uuid.UUID
	Name      string
	Email     string
	Password  string
	Role      Role
}

// UpdateInput carries optional user-field updates; a nil field is left
// unchanged. It is used by an admin editing a team member.
type UpdateInput struct {
	Name *string
	Role *Role
}
