-- +goose up
CREATE TABLE IF NOT EXISTS users (
    id             TEXT        NOT NULL PRIMARY KEY,
    email          TEXT        NOT NULL,
    name           TEXT        NOT NULL,
    picture        TEXT,
    last_login_at  TIMESTAMPTZ,
    disabled_at    TIMESTAMPTZ,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT users_email_uniq UNIQUE (email)
);

CREATE TABLE IF NOT EXISTS agent_tokens (
    id            TEXT        NOT NULL PRIMARY KEY,
    user_id       TEXT        NOT NULL REFERENCES users (id),
    name          TEXT        NOT NULL,
    token_hash    TEXT        NOT NULL,
    expires_at    TIMESTAMPTZ NOT NULL,
    revoked_at    TIMESTAMPTZ,
    last_used_at  TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT agent_tokens_token_hash_uniq UNIQUE (token_hash)
);

CREATE TABLE IF NOT EXISTS oauth_clients (
    id             TEXT        NOT NULL PRIMARY KEY,
    name           TEXT        NOT NULL,
    redirect_uris  TEXT[]      NOT NULL DEFAULT '{}',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS oauth_refresh_tokens (
    id                TEXT        NOT NULL PRIMARY KEY,
    client_id         TEXT        NOT NULL REFERENCES oauth_clients (id),
    user_id           TEXT        NOT NULL REFERENCES users (id),
    token_hash        TEXT        NOT NULL,
    access_token_id   TEXT        NOT NULL REFERENCES agent_tokens (id),
    scope             TEXT,
    expires_at        TIMESTAMPTZ NOT NULL,
    revoked_at        TIMESTAMPTZ,
    rotated_from      TEXT        REFERENCES oauth_refresh_tokens (id),
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT oauth_refresh_tokens_token_hash_uniq UNIQUE (token_hash)
);

CREATE INDEX IF NOT EXISTS oauth_refresh_tokens_user_client_idx ON oauth_refresh_tokens (user_id, client_id);

CREATE TABLE IF NOT EXISTS oauth_codes (
    id                TEXT        NOT NULL PRIMARY KEY,
    code_hash         TEXT        NOT NULL,
    client_id         TEXT        NOT NULL REFERENCES oauth_clients (id),
    user_id           TEXT        NOT NULL REFERENCES users (id),
    redirect_uri      TEXT        NOT NULL,
    code_challenge    TEXT        NOT NULL,
    scope             TEXT,
    access_token_id   TEXT        REFERENCES agent_tokens (id),
    refresh_token_id  TEXT        REFERENCES oauth_refresh_tokens (id),
    expires_at        TIMESTAMPTZ NOT NULL,
    consumed_at       TIMESTAMPTZ,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT oauth_codes_code_hash_uniq UNIQUE (code_hash)
);
