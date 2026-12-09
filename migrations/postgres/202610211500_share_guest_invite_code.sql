-- +goose up
ALTER TABLE share_guests
    ADD COLUMN IF NOT EXISTS invite_code_hash TEXT,
    ADD COLUMN IF NOT EXISTS invite_expires_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS invite_redeemed_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS invite_redeemed_browser_hash TEXT;

CREATE INDEX IF NOT EXISTS share_guests_invite_code_idx ON share_guests (artifact_id, invite_code_hash) WHERE invite_code_hash IS NOT NULL;
