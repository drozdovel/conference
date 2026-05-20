-- API tokens: long-lived bearer credentials for programmatic admin access
-- (Claude Code / the MCP server). Each token is scoped to one company and
-- carries a role, exactly like a user session JWT — so the same requireAuth /
-- requireRole gates apply unchanged.
CREATE TABLE api_tokens (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id   UUID NOT NULL REFERENCES companies (id) ON DELETE CASCADE,
    -- The admin who minted the token. Nullable so the token survives that
    -- user's deletion (ON DELETE SET NULL).
    created_by   UUID REFERENCES users (id) ON DELETE SET NULL,
    name         TEXT NOT NULL,
    -- SHA-256 hex digest of the secret. The secret itself is shown once at
    -- creation and never stored.
    token_hash   TEXT NOT NULL UNIQUE,
    -- A short, non-secret prefix of the token, shown in the UI so an admin can
    -- tell tokens apart.
    token_prefix TEXT NOT NULL,
    role         TEXT NOT NULL DEFAULT 'admin' CHECK (role IN ('admin', 'member')),
    last_used_at TIMESTAMPTZ,
    -- NULL means the token never expires.
    expires_at   TIMESTAMPTZ,
    -- Set when an admin revokes the token; a revoked token can never be used.
    revoked_at   TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX api_tokens_company_idx ON api_tokens (company_id);
