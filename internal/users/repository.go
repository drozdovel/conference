package users

import (
	"context"
	"errors"
	"fmt"

	"github.com/botassist/conference/internal/companies"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const userColumns = `id, company_id, email, name, role, password_hash, created_at, updated_at`

// Repository is the PostgreSQL-backed store for users.
type Repository struct {
	pool *pgxpool.Pool
}

// NewRepository builds a user Repository over the given pool.
func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

// RegisterCompany creates a company and its first (admin) user in a single
// transaction, so a half-registered tenant — a company with no user, or a user
// with no company — can never exist.
func (r *Repository) RegisterCompany(ctx context.Context, companyName string, admin User) (companies.Company, User, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return companies.Company{}, User{}, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // rollback after commit is a no-op

	var company companies.Company
	err = tx.QueryRow(ctx, `
		INSERT INTO companies (name) VALUES ($1)
		RETURNING id, name, created_at, updated_at`, companyName,
	).Scan(&company.ID, &company.Name, &company.CreatedAt, &company.UpdatedAt)
	if err != nil {
		return companies.Company{}, User{}, fmt.Errorf("insert company: %w", err)
	}

	row := tx.QueryRow(ctx, `
		INSERT INTO users (company_id, email, name, role, password_hash)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING `+userColumns,
		company.ID, admin.Email, admin.Name, admin.Role, admin.PasswordHash)
	user, err := scanUser(row)
	if err != nil {
		if isUniqueViolation(err) {
			return companies.Company{}, User{}, ErrEmailTaken
		}
		return companies.Company{}, User{}, fmt.Errorf("insert admin user: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return companies.Company{}, User{}, fmt.Errorf("commit tx: %w", err)
	}
	return company, user, nil
}

// Insert persists a new user row belonging to an existing company.
func (r *Repository) Insert(ctx context.Context, u User) (User, error) {
	row := r.pool.QueryRow(ctx, `
		INSERT INTO users (company_id, email, name, role, password_hash)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING `+userColumns,
		u.CompanyID, u.Email, u.Name, u.Role, u.PasswordHash)
	user, err := scanUser(row)
	if err != nil {
		if isUniqueViolation(err) {
			return User{}, ErrEmailTaken
		}
		return User{}, fmt.Errorf("insert user: %w", err)
	}
	return user, nil
}

// GetByEmail fetches a user by email — used for login.
func (r *Repository) GetByEmail(ctx context.Context, email string) (User, error) {
	row := r.pool.QueryRow(ctx,
		`SELECT `+userColumns+` FROM users WHERE email = $1`, email)
	return scanUserOrNotFound(row)
}

// GetByID fetches a user by primary key.
func (r *Repository) GetByID(ctx context.Context, id uuid.UUID) (User, error) {
	row := r.pool.QueryRow(ctx,
		`SELECT `+userColumns+` FROM users WHERE id = $1`, id)
	return scanUserOrNotFound(row)
}

// ListByCompany returns every user in a company, oldest first (so the founding
// admin leads the list).
func (r *Repository) ListByCompany(ctx context.Context, companyID uuid.UUID) ([]User, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+userColumns+` FROM users
		WHERE company_id = $1 ORDER BY created_at`, companyID)
	if err != nil {
		return nil, fmt.Errorf("query users: %w", err)
	}
	defer rows.Close()

	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// AllInCompany reports whether every id in userIDs belongs to a user of the
// given company. Duplicate ids are tolerated; an empty input is trivially true.
func (r *Repository) AllInCompany(ctx context.Context, companyID uuid.UUID, userIDs []uuid.UUID) (bool, error) {
	seen := make(map[uuid.UUID]struct{}, len(userIDs))
	ids := make([]string, 0, len(userIDs))
	for _, id := range userIDs {
		if id == uuid.Nil {
			return false, nil
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id.String())
	}
	if len(ids) == 0 {
		return true, nil
	}
	var n int
	err := r.pool.QueryRow(ctx,
		`SELECT count(*) FROM users WHERE company_id = $1 AND id = ANY($2::uuid[])`,
		companyID, ids).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("count users in company: %w", err)
	}
	return n == len(ids), nil
}

// Update applies a partial update to a user and returns the refreshed row,
// scoped to one company. A nil field in UpdateInput leaves that column
// unchanged.
func (r *Repository) Update(ctx context.Context, companyID, id uuid.UUID, in UpdateInput) (User, error) {
	return r.update(ctx, r.pool, companyID, id, in)
}

// UpdateGuarded applies an update under a company-scoped advisory transaction
// lock after verifying the company would still have at least one admin.
func (r *Repository) UpdateGuarded(ctx context.Context, companyID, id uuid.UUID, in UpdateInput) (User, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return User{}, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	if err := lockCompany(ctx, tx, companyID); err != nil {
		return User{}, err
	}
	count, err := countAdmins(ctx, tx, companyID)
	if err != nil {
		return User{}, err
	}
	if count <= 1 {
		return User{}, ErrLastAdmin
	}
	user, err := r.update(ctx, tx, companyID, id, in)
	if err != nil {
		return User{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, fmt.Errorf("commit tx: %w", err)
	}
	return user, nil
}

func (r *Repository) update(ctx context.Context, q queryer, companyID, id uuid.UUID, in UpdateInput) (User, error) {
	var role *string
	if in.Role != nil {
		roleStr := string(*in.Role)
		role = &roleStr
	}
	row := q.QueryRow(ctx, `
		UPDATE users SET
			name       = COALESCE($3, name),
			role       = COALESCE($4, role),
			updated_at = now()
		WHERE id = $1 AND company_id = $2
		RETURNING `+userColumns,
		id, companyID, in.Name, role)
	return scanUserOrNotFound(row)
}

// Delete removes a user row, scoped to one company. It returns ErrNotFound when
// no row matches.
func (r *Repository) Delete(ctx context.Context, companyID, id uuid.UUID) error {
	return r.delete(ctx, r.pool, companyID, id)
}

// DeleteGuarded removes a user under a company-scoped advisory transaction
// lock after verifying the company would still have at least one admin.
func (r *Repository) DeleteGuarded(ctx context.Context, companyID, id uuid.UUID) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	if err := lockCompany(ctx, tx, companyID); err != nil {
		return err
	}
	count, err := countAdmins(ctx, tx, companyID)
	if err != nil {
		return err
	}
	if count <= 1 {
		return ErrLastAdmin
	}
	if err := r.delete(ctx, tx, companyID, id); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}

func (r *Repository) delete(ctx context.Context, q execer, companyID, id uuid.UUID) error {
	tag, err := q.Exec(ctx,
		`DELETE FROM users WHERE id = $1 AND company_id = $2`, id, companyID)
	if err != nil {
		return fmt.Errorf("delete user: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// CountAdmins returns how many admins a company currently has — used to guard
// against demoting or deleting its last one.
func (r *Repository) CountAdmins(ctx context.Context, companyID uuid.UUID) (int, error) {
	return countAdmins(ctx, r.pool, companyID)
}

func lockCompany(ctx context.Context, q execer, companyID uuid.UUID) error {
	if _, err := q.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, companyID.String()); err != nil {
		return fmt.Errorf("lock company: %w", err)
	}
	return nil
}

func countAdmins(ctx context.Context, q queryer, companyID uuid.UUID) (int, error) {
	var n int
	err := q.QueryRow(ctx,
		`SELECT count(*) FROM users WHERE company_id = $1 AND role = 'admin'`,
		companyID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count admins: %w", err)
	}
	return n, nil
}

// isUniqueViolation reports whether err is a PostgreSQL unique-constraint error
// (SQLSTATE 23505) — used to detect a duplicate email.
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func scanUser(row scanner) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.CompanyID, &u.Email, &u.Name, &u.Role,
		&u.PasswordHash, &u.CreatedAt, &u.UpdatedAt)
	if err != nil {
		return User{}, err
	}
	return u, nil
}

func scanUserOrNotFound(row scanner) (User, error) {
	u, err := scanUser(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("scan user: %w", err)
	}
	return u, nil
}

type scanner interface {
	Scan(dest ...any) error
}

type queryer interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

type execer interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}
