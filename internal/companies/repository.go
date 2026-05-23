package companies

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const companyColumns = `id, name, summary_prompt, created_at, updated_at`

// Repository is the PostgreSQL-backed store for companies.
type Repository struct {
	pool *pgxpool.Pool
}

// NewRepository builds a company Repository over the given pool.
func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

// GetByID fetches a single company by primary key.
func (r *Repository) GetByID(ctx context.Context, id uuid.UUID) (Company, error) {
	row := r.pool.QueryRow(ctx,
		`SELECT `+companyColumns+` FROM companies WHERE id = $1`, id)
	return scanCompanyOrNotFound(row)
}

// UpdateName renames a company and returns the refreshed row.
func (r *Repository) UpdateName(ctx context.Context, id uuid.UUID, name string) (Company, error) {
	row := r.pool.QueryRow(ctx, `
		UPDATE companies SET name = $2, updated_at = now()
		WHERE id = $1
		RETURNING `+companyColumns, id, name)
	return scanCompanyOrNotFound(row)
}

// UpdateSummaryPrompt sets a company's AI-summary system prompt and returns the
// refreshed row. The empty string explicitly clears the override; readers must
// fall back to DefaultSummaryPrompt when it is empty.
func (r *Repository) UpdateSummaryPrompt(ctx context.Context, id uuid.UUID, prompt string) (Company, error) {
	row := r.pool.QueryRow(ctx, `
		UPDATE companies SET summary_prompt = $2, updated_at = now()
		WHERE id = $1
		RETURNING `+companyColumns, id, prompt)
	return scanCompanyOrNotFound(row)
}

func scanCompany(row scanner) (Company, error) {
	var c Company
	if err := row.Scan(&c.ID, &c.Name, &c.SummaryPrompt, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return Company{}, err
	}
	return c, nil
}

func scanCompanyOrNotFound(row scanner) (Company, error) {
	c, err := scanCompany(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Company{}, ErrNotFound
	}
	if err != nil {
		return Company{}, fmt.Errorf("scan company: %w", err)
	}
	return c, nil
}

type scanner interface {
	Scan(dest ...any) error
}
