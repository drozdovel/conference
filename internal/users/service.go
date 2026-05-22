package users

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"

	"github.com/botassist/conference/internal/companies"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

const (
	minPasswordLength = 8
	maxPasswordLength = 72 // bcrypt ignores input beyond 72 bytes
	maxNameLength     = 120
)

// dummyHash is compared against when a login email is unknown, so an attacker
// cannot tell "no such account" from "wrong password" by response timing.
var dummyHash = mustHash("not-a-real-password-placeholder")

// Service holds user business logic: registration, login and team management.
type Service struct {
	repo *Repository
}

// NewService builds a user Service.
func NewService(repo *Repository) *Service {
	return &Service{repo: repo}
}

// Register creates a brand-new company and its first user, who becomes the
// company admin, and returns both.
func (s *Service) Register(ctx context.Context, in RegisterInput) (companies.Company, User, error) {
	companyName, err := companies.ValidateName(in.CompanyName)
	if err != nil {
		return companies.Company{}, User{}, err
	}
	name, err := validateName(in.Name)
	if err != nil {
		return companies.Company{}, User{}, err
	}
	email, err := validateEmail(in.Email)
	if err != nil {
		return companies.Company{}, User{}, err
	}
	if err := validatePassword(in.Password); err != nil {
		return companies.Company{}, User{}, err
	}

	hash, err := hashPassword(in.Password)
	if err != nil {
		return companies.Company{}, User{}, err
	}

	return s.repo.RegisterCompany(ctx, companyName, User{
		Email:        email,
		Name:         name,
		Role:         RoleAdmin,
		PasswordHash: hash,
	})
}

// Create adds a user to an existing company. It is used by a company admin.
func (s *Service) Create(ctx context.Context, in CreateInput) (User, error) {
	if in.CompanyID == uuid.Nil {
		return User{}, fmt.Errorf("%w: company is required", ErrValidation)
	}
	name, err := validateName(in.Name)
	if err != nil {
		return User{}, err
	}
	email, err := validateEmail(in.Email)
	if err != nil {
		return User{}, err
	}
	if err := validatePassword(in.Password); err != nil {
		return User{}, err
	}
	role := in.Role
	if role == "" {
		role = RoleMember
	}
	if !role.Valid() {
		return User{}, fmt.Errorf("%w: role must be 'admin' or 'member'", ErrValidation)
	}

	hash, err := hashPassword(in.Password)
	if err != nil {
		return User{}, err
	}

	return s.repo.Insert(ctx, User{
		CompanyID:    in.CompanyID,
		Email:        email,
		Name:         name,
		Role:         role,
		PasswordHash: hash,
	})
}

// Authenticate verifies an email/password pair and returns the user. It always
// runs a bcrypt comparison — even for an unknown email — so response timing
// does not reveal whether an account exists.
func (s *Service) Authenticate(ctx context.Context, email, password string) (User, error) {
	user, err := s.repo.GetByEmail(ctx, normalizeEmail(email))
	if errors.Is(err, ErrNotFound) {
		_ = bcrypt.CompareHashAndPassword([]byte(dummyHash), []byte(password))
		return User{}, ErrInvalidCredentials
	}
	if err != nil {
		return User{}, err
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		return User{}, ErrInvalidCredentials
	}
	return user, nil
}

// GetByID fetches a user by id.
func (s *Service) GetByID(ctx context.Context, id uuid.UUID) (User, error) {
	return s.repo.GetByID(ctx, id)
}

// ListByCompany returns every user in a company.
func (s *Service) ListByCompany(ctx context.Context, companyID uuid.UUID) ([]User, error) {
	return s.repo.ListByCompany(ctx, companyID)
}

// AllInCompany reports whether every id in userIDs belongs to the company — the
// guard for a private room's access list.
func (s *Service) AllInCompany(ctx context.Context, companyID uuid.UUID, userIDs []uuid.UUID) (bool, error) {
	return s.repo.AllInCompany(ctx, companyID, userIDs)
}

// Update applies a partial update to a user in the caller's company. It
// validates the supplied fields and refuses to demote the company's last
// admin, which would leave the company unmanageable.
func (s *Service) Update(ctx context.Context, companyID, id uuid.UUID, in UpdateInput) (User, error) {
	current, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return User{}, err
	}
	if current.CompanyID != companyID {
		return User{}, ErrNotFound
	}

	clean := UpdateInput{}
	if in.Name != nil {
		name, err := validateName(*in.Name)
		if err != nil {
			return User{}, err
		}
		clean.Name = &name
	}
	if in.Role != nil {
		role := *in.Role
		if !role.Valid() {
			return User{}, fmt.Errorf("%w: role must be 'admin' or 'member'", ErrValidation)
		}
		if current.Role == RoleAdmin && role == RoleMember {
			clean.Role = &role
			return s.repo.UpdateGuarded(ctx, companyID, id, clean)
		}
		clean.Role = &role
	}
	return s.repo.Update(ctx, companyID, id, clean)
}

// Delete removes a user from the caller's company. It refuses to delete the
// company's last admin.
func (s *Service) Delete(ctx context.Context, companyID, id uuid.UUID) error {
	user, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return err
	}
	if user.CompanyID != companyID {
		return ErrNotFound
	}
	if user.Role == RoleAdmin {
		return s.repo.DeleteGuarded(ctx, companyID, id)
	}
	return s.repo.Delete(ctx, companyID, id)
}

// guardLastAdmin returns ErrLastAdmin when the company has only one admin left,
// so a demotion or deletion cannot leave it with none.
func (s *Service) guardLastAdmin(ctx context.Context, companyID uuid.UUID) error {
	count, err := s.repo.CountAdmins(ctx, companyID)
	if err != nil {
		return err
	}
	if count <= 1 {
		return ErrLastAdmin
	}
	return nil
}

func validateName(name string) (string, error) {
	clean := strings.TrimSpace(name)
	if clean == "" || len(clean) > maxNameLength {
		return "", fmt.Errorf("%w: name must be 1..%d characters", ErrValidation, maxNameLength)
	}
	return clean, nil
}

func validateEmail(email string) (string, error) {
	normalized := normalizeEmail(email)
	addr, err := mail.ParseAddress(normalized)
	if err != nil || addr.Address != normalized {
		return "", fmt.Errorf("%w: a valid email address is required", ErrValidation)
	}
	return normalized, nil
}

func validatePassword(password string) error {
	if len(password) < minPasswordLength || len(password) > maxPasswordLength {
		return fmt.Errorf("%w: password must be %d..%d characters",
			ErrValidation, minPasswordLength, maxPasswordLength)
	}
	return nil
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func hashPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	return string(hash), nil
}

func mustHash(password string) string {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		panic(fmt.Sprintf("bcrypt dummy hash: %v", err))
	}
	return string(hash)
}
