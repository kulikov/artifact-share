-- +goose up
ALTER TABLE artifact_annotations ADD COLUMN IF NOT EXISTS deleted_at TIMESTAMPTZ;
ALTER TABLE artifact_annotations ADD COLUMN IF NOT EXISTS deleted_by TEXT REFERENCES users (id);

ALTER TABLE artifact_annotation_replies ADD COLUMN IF NOT EXISTS deleted_at TIMESTAMPTZ;
ALTER TABLE artifact_annotation_replies ADD COLUMN IF NOT EXISTS deleted_by TEXT REFERENCES users (id);
