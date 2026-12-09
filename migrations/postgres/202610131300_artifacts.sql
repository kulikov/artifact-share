-- +goose up
CREATE TABLE IF NOT EXISTS artifacts (
    id               TEXT        NOT NULL PRIMARY KEY,
    title            TEXT        NOT NULL,
    current_version  INT         NOT NULL,
    created_by       TEXT        NOT NULL REFERENCES users (id),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS artifacts_updated_at_idx ON artifacts (updated_at DESC);

CREATE TABLE IF NOT EXISTS artifact_versions (
    artifact_id    TEXT        NOT NULL REFERENCES artifacts (id),
    version        INT         NOT NULL,
    title          TEXT        NOT NULL,
    content        TEXT        NOT NULL,
    note           TEXT,
    reverted_from  INT,
    created_by     TEXT        NOT NULL REFERENCES users (id),
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),

    PRIMARY KEY (artifact_id, version)
);

CREATE TABLE IF NOT EXISTS share_links (
    id           TEXT        NOT NULL PRIMARY KEY,
    artifact_id  TEXT        NOT NULL REFERENCES artifacts (id),
    token_hash   TEXT        NOT NULL,
    created_by   TEXT        NOT NULL REFERENCES users (id),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at   TIMESTAMPTZ NOT NULL,

    redeemed_at            TIMESTAMPTZ,
    redeemed_browser_hash  TEXT,
    redeemed_ip            TEXT,
    redeemed_user_agent    TEXT,
    revoked_at             TIMESTAMPTZ,

    CONSTRAINT share_links_token_hash_uniq UNIQUE (token_hash)
);

CREATE INDEX IF NOT EXISTS share_links_artifact_idx ON share_links (artifact_id, created_at DESC);

CREATE INDEX IF NOT EXISTS share_links_browser_idx ON share_links (redeemed_browser_hash) WHERE redeemed_browser_hash IS NOT NULL;
