-- +goose up
CREATE INDEX IF NOT EXISTS artifact_views_user_idx
    ON artifact_views (user_id, viewed_at) WHERE user_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS artifact_versions_created_by_idx
    ON artifact_versions (created_by, created_at);
