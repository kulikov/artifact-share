-- +goose up
CREATE TABLE IF NOT EXISTS artifact_annotations (
    id           TEXT        NOT NULL PRIMARY KEY,
    artifact_id  TEXT        NOT NULL REFERENCES artifacts (id) ON DELETE CASCADE,
    version      INT         NOT NULL,
    quote        TEXT        NOT NULL,
    prefix       TEXT        NOT NULL,
    suffix       TEXT        NOT NULL,
    position     INT         NOT NULL,
    body         TEXT        NOT NULL,
    created_by   TEXT        NOT NULL REFERENCES users (id),
    created_via  TEXT        NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),

    resolved_at  TIMESTAMPTZ,
    resolved_by  TEXT        REFERENCES users (id)
);

CREATE INDEX IF NOT EXISTS artifact_annotations_artifact_idx ON artifact_annotations (artifact_id, created_at, id);
