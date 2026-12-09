-- +goose up
CREATE TABLE IF NOT EXISTS artifact_annotation_replies (
    id            TEXT        NOT NULL PRIMARY KEY,
    annotation_id TEXT        NOT NULL REFERENCES artifact_annotations (id) ON DELETE CASCADE,
    body          TEXT        NOT NULL,
    created_by    TEXT        NOT NULL REFERENCES users (id),
    created_via   TEXT        NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS artifact_annotation_replies_annotation_idx ON artifact_annotation_replies (annotation_id, created_at, id);
