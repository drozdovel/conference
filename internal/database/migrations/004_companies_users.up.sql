-- Multi-tenancy: a company owns users and rooms. The first user of a new
-- company is its admin; admins manage the company and add more users.

CREATE TABLE companies (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name       TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE users (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id    UUID NOT NULL REFERENCES companies (id) ON DELETE CASCADE,
    email         TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    name          TEXT NOT NULL,
    role          TEXT NOT NULL DEFAULT 'member' CHECK (role IN ('admin', 'member')),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX users_company_idx ON users (company_id);

-- Rooms become company-owned. The columns are nullable so rooms created before
-- multi-tenancy keep loading; new rooms always carry both.
ALTER TABLE rooms
    ADD COLUMN company_id UUID REFERENCES companies (id) ON DELETE CASCADE,
    ADD COLUMN owner_id   UUID REFERENCES users (id) ON DELETE SET NULL;

CREATE INDEX rooms_company_idx ON rooms (company_id);
