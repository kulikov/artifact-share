-- +goose up
ALTER TABLE artifact_annotations
    ALTER COLUMN created_by DROP NOT NULL,
    ADD COLUMN IF NOT EXISTS created_by_guest_id TEXT REFERENCES share_guests (id),
    ADD COLUMN IF NOT EXISTS deleted_by_guest_id TEXT REFERENCES share_guests (id),
    DROP CONSTRAINT IF EXISTS artifact_annotations_author_check,
    ADD CONSTRAINT artifact_annotations_author_check CHECK (num_nonnulls(created_by, created_by_guest_id) = 1);

ALTER TABLE artifact_annotation_replies
    ALTER COLUMN created_by DROP NOT NULL,
    ADD COLUMN IF NOT EXISTS created_by_guest_id TEXT REFERENCES share_guests (id),
    ADD COLUMN IF NOT EXISTS deleted_by_guest_id TEXT REFERENCES share_guests (id),
    DROP CONSTRAINT IF EXISTS artifact_annotation_replies_author_check,
    ADD CONSTRAINT artifact_annotation_replies_author_check CHECK (num_nonnulls(created_by, created_by_guest_id) = 1);

CREATE INDEX IF NOT EXISTS artifact_annotations_guest_idx
    ON artifact_annotations (created_by_guest_id, created_at) WHERE created_by_guest_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS artifact_annotation_replies_guest_idx
    ON artifact_annotation_replies (created_by_guest_id, created_at) WHERE created_by_guest_id IS NOT NULL;
