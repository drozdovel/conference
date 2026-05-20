package apitokens

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const tokenColumns = `id, company_id, created_by, name, token_prefix, role,
	last_used_at, expires_at, revoked_at, created_at`

// Repository is the PostgreSQL-backed store for API tokens.
type Repository struct {
	pool *pgxpool.Pool
}

// NewRepository builds an API token Repository over the given pool.
func NewRepository(pool *pgxpool.Pool) *Repository { return &Repository{pool: pool} }

// Insert persists a new token. hash is the SHA-256 digest of the secret; the
// secret itself is never stored.
func (r *Repository) Insert(ctx context.Context, t Token, hash string) (Token, error) {
	row := r.pool.QueryRow(ctx, `
		INSERT INTO api_tokens
			(company_id, created_by, name, token_hash, token_prefix, role, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING `+tokenColumns,
		t.CompanyID, nullUUID(t.CreatedBy), t.Name, hash, t.Prefix, t.Role, t.ExpiresAt)
	token, err := scanToken(row)
	if err != nil {
		return Token{}, fmt.Errorf("insert api token: %w", err)
	}
	return token, nil
}

// ActiveByHash returns the token with the given secret hash, but only when it
// is neither revoked nor expired. A missing, revoked or expired token all yield
// ErrNotFound, so a caller cannot tell them apart.
func (r *Repository) ActiveByHash(ctx context.Context, hash string) (Token, error) {
	row := r.pool.QueryRow(ctx, `
		SELECT `+tokenColumns+` FROM api_tokens
		WHERE token_hash = $1
		  AND revoked_at IS NULL
		  AND (expires_at IS NULL OR expires_at > now())`, hash)
	return scanTokenOrNotFound(row)
}

// ListByCompany returns a company's tokens, newest first.
func (r *Repository) ListByCompany(ctx context.Context, companyID uuid.UUID) ([]Token, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+tokenColumns+` FROM api_tokens
		WHERE company_id = $1 ORDER BY created_at DESC`, companyID)
	if err != nil {
		return nil, fmt.Errorf("query api tokens: %w", err)
	}
	defer rows.Close()

	var out []Token
	for rows.Next() {
		t, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// TouchLastUsed records that a token was just used. Callers treat its error as
// best-effort: a metadata write must never fail an authenticated request.
func (r *Repository) TouchLastUsed(ctx context.Context, id uuid.UUID) error {
	_, err := r.pool.Exec(ctx,
		`UPDATE api_tokens
		 SET last_used_at = now()
		 WHERE id = $1
		   AND (last_used_at IS NULL OR last_used_at < now() - interval '1 minute')`, id)
	if err != nil {
		return fmt.Errorf("touch api token: %w", err)
	}
	return nil
}

// Revoke marks a token revoked, scoped to one company. An already-revoked token
// keeps its original revoked_at.
func (r *Repository) Revoke(ctx context.Context, companyID, id uuid.UUID) (Token, error) {
	row := r.pool.QueryRow(ctx, `
		UPDATE api_tokens
		SET revoked_at = COALESCE(revoked_at, now())
		WHERE id = $1 AND company_id = $2
		RETURNING `+tokenColumns, id, companyID)
	return scanTokenOrNotFound(row)
}

// nullUUID converts an optional UUID into a pgx-friendly nullable value, so a
// nil pointer is stored as SQL NULL rather than the zero UUID.
func nullUUID(id *uuid.UUID) uuid.NullUUID {
	if id == nil {
		return uuid.NullUUID{}
	}
	return uuid.NullUUID{UUID: *id, Valid: true}
}

type scanner interface {
	Scan(dest ...any) error
}

func scanToken(row scanner) (Token, error) {
	var t Token
	var createdBy uuid.NullUUID
	err := row.Scan(&t.ID, &t.CompanyID, &createdBy, &t.Name, &t.Prefix,
		&t.Role, &t.LastUsedAt, &t.ExpiresAt, &t.RevokedAt, &t.CreatedAt)
	if err != nil {
		return Token{}, err
	}
	if createdBy.Valid {
		id := createdBy.UUID
		t.CreatedBy = &id
	}
	return t, nil
}

func scanTokenOrNotFound(row scanner) (Token, error) {
	t, err := scanToken(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Token{}, ErrNotFound
	}
	if err != nil {
		return Token{}, fmt.Errorf("scan api token: %w", err)
	}
	return t, nil
}
