-- API tokens become user-scoped: a token now acts as the user who owns it and
-- inherits that user's room permissions, instead of authorizing the whole
-- company. The created_by column (the minting user, previously nullable) is
-- repurposed as the mandatory owning user and renamed accordingly.
ALTER TABLE api_tokens RENAME COLUMN created_by TO user_id;

-- Backfill any token left without a user — its minter was deleted under the old
-- ON DELETE SET NULL — onto the company's founding admin, so it keeps working
-- under a real identity.
UPDATE api_tokens t SET user_id = (
    SELECT u.id FROM users u
    WHERE u.company_id = t.company_id AND u.role = 'admin'
    ORDER BY u.created_at
    LIMIT 1
) WHERE t.user_id IS NULL;

-- A token whose company has no admin at all cannot be given an owner; drop it.
DELETE FROM api_tokens WHERE user_id IS NULL;

ALTER TABLE api_tokens ALTER COLUMN user_id SET NOT NULL;

-- A user-scoped token must not outlive its user: replace ON DELETE SET NULL
-- with ON DELETE CASCADE.
ALTER TABLE api_tokens DROP CONSTRAINT IF EXISTS api_tokens_created_by_fkey;
ALTER TABLE api_tokens
    ADD CONSTRAINT api_tokens_user_id_fkey
    FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE;

CREATE INDEX api_tokens_user_idx ON api_tokens (user_id);
