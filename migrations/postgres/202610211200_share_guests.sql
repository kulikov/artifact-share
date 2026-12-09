-- +goose up
CREATE TABLE IF NOT EXISTS share_guests (
    id                    TEXT        NOT NULL PRIMARY KEY,
    artifact_id           TEXT        NOT NULL REFERENCES artifacts (id) ON DELETE CASCADE,
    email                 TEXT        NOT NULL,
    source_link_id        TEXT        REFERENCES share_links (id) ON DELETE SET NULL,
    requested_at          TIMESTAMPTZ,
    requested_ip          TEXT,
    requested_user_agent  TEXT,
    invited_by            TEXT        REFERENCES users (id),
    approved_at           TIMESTAMPTZ,
    approved_by           TEXT        REFERENCES users (id),
    denied_at             TIMESTAMPTZ,
    denied_by             TEXT        REFERENCES users (id),
    revoked_at            TIMESTAMPTZ,
    revoked_by            TEXT        REFERENCES users (id),
    notified_at           TIMESTAMPTZ,
    access_mailed_at      TIMESTAMPTZ,
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS share_guests_open_uniq ON share_guests (artifact_id, email) WHERE denied_at IS NULL AND revoked_at IS NULL;

CREATE INDEX IF NOT EXISTS share_guests_artifact_idx ON share_guests (artifact_id, created_at DESC);

CREATE TABLE IF NOT EXISTS share_guest_browsers (
    guest_id      TEXT        NOT NULL REFERENCES share_guests (id) ON DELETE CASCADE,
    browser_hash  TEXT        NOT NULL,
    verified_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    ip            TEXT,
    user_agent    TEXT,

    PRIMARY KEY (guest_id, browser_hash)
);

CREATE INDEX IF NOT EXISTS share_guest_browsers_browser_idx ON share_guest_browsers (browser_hash);

CREATE TABLE IF NOT EXISTS share_guest_codes (
    id              TEXT        NOT NULL PRIMARY KEY,
    artifact_id     TEXT        NOT NULL REFERENCES artifacts (id) ON DELETE CASCADE,
    email           TEXT        NOT NULL,
    browser_hash    TEXT        NOT NULL,
    source_link_id  TEXT        REFERENCES share_links (id) ON DELETE SET NULL,
    code_hash       TEXT        NOT NULL,
    attempts        INT         NOT NULL DEFAULT 0,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at      TIMESTAMPTZ NOT NULL,
    consumed_at     TIMESTAMPTZ,
    ip              TEXT
);

CREATE INDEX IF NOT EXISTS share_guest_codes_email_idx ON share_guest_codes (email, created_at);

CREATE INDEX IF NOT EXISTS share_guest_codes_artifact_idx ON share_guest_codes (artifact_id, created_at);

CREATE INDEX IF NOT EXISTS share_guest_codes_ip_idx ON share_guest_codes (ip, created_at) WHERE ip IS NOT NULL;

ALTER TABLE artifact_views ADD COLUMN IF NOT EXISTS share_guest_id TEXT REFERENCES share_guests (id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS artifact_views_share_guest_idx ON artifact_views (share_guest_id) WHERE share_guest_id IS NOT NULL;
