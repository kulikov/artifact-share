-- +goose up
ALTER TABLE oauth_refresh_tokens ADD COLUMN IF NOT EXISTS family_id TEXT;
ALTER TABLE oauth_refresh_tokens ADD COLUMN IF NOT EXISTS grant_expires_at TIMESTAMPTZ;

WITH RECURSIVE chain AS (
    SELECT id, id AS root FROM oauth_refresh_tokens WHERE rotated_from IS NULL
    UNION ALL
    SELECT t.id, c.root FROM oauth_refresh_tokens t JOIN chain c ON t.rotated_from = c.id
)
UPDATE oauth_refresh_tokens t SET family_id = chain.root FROM chain WHERE t.id = chain.id AND t.family_id IS NULL;

UPDATE oauth_refresh_tokens SET family_id = id WHERE family_id IS NULL;
UPDATE oauth_refresh_tokens SET grant_expires_at = expires_at WHERE grant_expires_at IS NULL;

ALTER TABLE oauth_refresh_tokens ALTER COLUMN family_id SET NOT NULL;
ALTER TABLE oauth_refresh_tokens ALTER COLUMN grant_expires_at SET NOT NULL;

CREATE INDEX IF NOT EXISTS oauth_refresh_tokens_family_idx ON oauth_refresh_tokens (family_id);
