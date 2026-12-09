-- +goose up
ALTER TABLE artifacts ADD COLUMN IF NOT EXISTS deleted_at TIMESTAMPTZ;
ALTER TABLE artifacts ADD COLUMN IF NOT EXISTS deleted_by TEXT REFERENCES users (id);
ALTER TABLE artifacts ADD COLUMN IF NOT EXISTS last_viewed_at TIMESTAMPTZ;

ALTER TABLE artifact_versions ADD COLUMN IF NOT EXISTS deleted_at TIMESTAMPTZ;
ALTER TABLE artifact_versions ADD COLUMN IF NOT EXISTS deleted_by TEXT REFERENCES users (id);

CREATE TABLE IF NOT EXISTS artifact_views (
    id             BIGSERIAL   PRIMARY KEY,
    artifact_id    TEXT        NOT NULL,
    version        INT         NOT NULL,
    viewer_kind    TEXT        NOT NULL,
    user_id        TEXT        REFERENCES users (id),
    share_link_id  TEXT,
    viewed_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS artifact_views_artifact_idx ON artifact_views (artifact_id, viewed_at);
