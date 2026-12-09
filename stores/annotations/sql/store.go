package sql //revive:disable:var-naming

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"

	"github.com/kulikov/artifact-share/internal/errs"
	"github.com/kulikov/artifact-share/internal/sqldb"
	"github.com/kulikov/artifact-share/model"
	"github.com/kulikov/artifact-share/stores/annotations"
)

type AnnotationStore struct {
	conn    sqldb.DB
	details sqldb.DBTemplate[model.AnnotationDetail]
	replies sqldb.DBTemplate[model.AnnotationReplyDetail]
}

var _ annotations.Store = (*AnnotationStore)(nil)

func NewAnnotationStore(conn sqldb.DB, log *slog.Logger) *AnnotationStore {
	return &AnnotationStore{
		conn:    conn,
		details: sqldb.NewTemplate[model.AnnotationDetail](conn, log),
		replies: sqldb.NewTemplate[model.AnnotationReplyDetail](conn, log),
	}
}

const detailSelect = `
	SELECT n.*, COALESCE(c.email, g.email) AS created_by_email, COALESCE(c.name, '') AS created_by_name,
	       g.email AS guest_email, r.email AS resolved_by_email, r.name AS resolved_by_name
	FROM artifact_annotations n
	JOIN artifacts a ON a.id = n.artifact_id AND a.deleted_at IS NULL
	LEFT JOIN users c ON c.id = n.created_by
	LEFT JOIN share_guests g ON g.id = n.created_by_guest_id
	LEFT JOIN users r ON r.id = n.resolved_by`

const ownedByViewer = `
	AND (CAST(:guest_email AS TEXT) IS NULL OR (g.artifact_id = n.artifact_id AND g.email = CAST(:guest_email AS TEXT)))`

func (s *AnnotationStore) Create(ctx context.Context, annotation *model.Annotation, limit annotations.GuestLimit) error {
	return sqldb.WithTx(ctx, s.conn, func(tx *sqlx.Tx) error {
		var currentVersion int
		err := tx.GetContext(ctx, &currentVersion, `
			UPDATE artifacts SET last_viewed_at = now()
			WHERE id = $1 AND deleted_at IS NULL
			RETURNING current_version;`, annotation.ArtifactID)
		if errors.Is(err, sql.ErrNoRows) {
			return errs.NewNotFoundErrorf("artifact not found")
		}
		if err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to lock artifact")
		}

		if annotation.CreatedByGuestID != nil {
			if annotation.Version != currentVersion {
				return annotations.ErrVersionChanged
			}
			if err := guestQuota(ctx, tx, annotation.ArtifactID, *annotation.CreatedByGuestID, limit); err != nil {
				return err
			}
		}

		res, err := tx.ExecContext(ctx, `
			INSERT INTO artifact_annotations (id, artifact_id, version, quote, prefix, suffix, position, body, created_by, created_by_guest_id, created_via)
			SELECT $1, $2, CAST($3 AS INT), $4, $5, $6, CAST($7 AS INT), $8, $9, $10, $11
			WHERE EXISTS (
				SELECT 1 FROM artifact_versions
				WHERE artifact_id = $2 AND version = CAST($3 AS INT) AND deleted_at IS NULL
			);`,
			annotation.ID, annotation.ArtifactID, annotation.Version, annotation.Quote, annotation.Prefix, annotation.Suffix,
			annotation.Position, annotation.Body, annotation.CreatedBy, annotation.CreatedByGuestID, annotation.CreatedVia)
		if err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to insert annotation")
		}

		return requireAffected(res, "artifact version not found")
	})
}

func (s *AnnotationStore) Get(ctx context.Context, artifactID, id string, viewer *annotations.Guest) (*model.AnnotationDetail, error) {
	res, err := s.details.QueryOne(ctx, "AnnotationStore.Get", detailSelect+`
		WHERE n.artifact_id = :artifact_id AND n.id = :id AND n.deleted_at IS NULL`+ownedByViewer+`;`,
		map[string]any{"artifact_id": artifactID, "id": id, "guest_email": viewerEmail(viewer)})
	if err != nil && errors.Is(err, sqldb.ErrNoResults) {
		return nil, errs.NewNotFoundErrorf("annotation not found")
	}
	if err != nil {
		return nil, errs.WrapInternalServerErrorf(err, "failed to get annotation")
	}

	return res, nil
}

func (s *AnnotationStore) List(ctx context.Context, artifactID, status string, offset, limit int, viewer *annotations.Guest) ([]*model.AnnotationDetail, error) {
	res, err := s.details.Query(ctx, "AnnotationStore.List", detailSelect+`
		WHERE n.artifact_id = :artifact_id AND n.deleted_at IS NULL
		  AND (CAST(:status AS TEXT) = 'all' OR (CAST(:status AS TEXT) = 'open') = (n.resolved_at IS NULL))`+ownedByViewer+`
		ORDER BY n.created_at, n.id
		OFFSET CAST(:offset AS BIGINT)
		LIMIT CAST(:limit AS BIGINT);`,
		map[string]any{"artifact_id": artifactID, "status": status, "offset": offset, "limit": limit, "guest_email": viewerEmail(viewer)})
	if err != nil {
		return nil, errs.WrapInternalServerErrorf(err, "failed to list annotations")
	}

	return res, nil
}

func (s *AnnotationStore) CountOpen(ctx context.Context, artifactID string) (int, error) {
	var count int
	if err := s.conn.GetContext(ctx, &count, `
		SELECT count(*) FROM artifact_annotations n
		JOIN artifacts a ON a.id = n.artifact_id AND a.deleted_at IS NULL
		WHERE n.artifact_id = $1 AND n.resolved_at IS NULL AND n.deleted_at IS NULL AND n.created_by_guest_id IS NULL;`, artifactID); err != nil {
		return 0, errs.WrapInternalServerErrorf(err, "failed to count open annotations")
	}

	return count, nil
}

func (s *AnnotationStore) SetResolved(ctx context.Context, artifactID, id string, resolvedBy *string) error {
	res, err := s.conn.ExecContext(ctx, `
		WITH touched AS (
			UPDATE artifacts SET last_viewed_at = now()
			WHERE id = $1 AND deleted_at IS NULL
			RETURNING id
		)
		UPDATE artifact_annotations n
		SET resolved_at = CASE WHEN CAST($3 AS TEXT) IS NULL THEN NULL ELSE COALESCE(n.resolved_at, now()) END,
		    resolved_by = CASE WHEN CAST($3 AS TEXT) IS NULL THEN NULL ELSE COALESCE(n.resolved_by, $3) END
		FROM touched t
		WHERE n.artifact_id = t.id AND n.id = $2 AND n.deleted_at IS NULL;`, artifactID, id, resolvedBy)
	if err != nil {
		return errs.WrapInternalServerErrorf(err, "failed to update annotation")
	}

	return requireAffected(res, "annotation not found")
}

func (s *AnnotationStore) Delete(ctx context.Context, artifactID, id string, by annotations.Actor) error {
	userID, guestID, guestEmail := actorParams(by)
	res, err := s.conn.ExecContext(ctx, `
		WITH touched AS (
			UPDATE artifacts SET last_viewed_at = now()
			WHERE id = $1 AND deleted_at IS NULL
			RETURNING id
		)
		UPDATE artifact_annotations n
		SET deleted_at = now(), deleted_by = CAST($3 AS TEXT), deleted_by_guest_id = CAST($4 AS TEXT)
		FROM touched t
		WHERE n.artifact_id = t.id AND n.id = $2 AND n.deleted_at IS NULL
		  AND CASE WHEN CAST($4 AS TEXT) IS NULL
		      THEN n.created_by = CAST($3 AS TEXT) OR n.created_by_guest_id IS NOT NULL
		      ELSE EXISTS (
		          SELECT 1 FROM share_guests g
		          WHERE g.id = n.created_by_guest_id AND g.artifact_id = n.artifact_id AND g.email = CAST($5 AS TEXT))
		  END;`, artifactID, id, userID, guestID, guestEmail)
	if err != nil {
		return errs.WrapInternalServerErrorf(err, "failed to delete annotation")
	}

	err = requireAffected(res, "annotation not found")
	if err == nil || by.Guest != nil {
		return err
	}
	if _, err := s.Get(ctx, artifactID, id, nil); err != nil {
		return err
	}
	return annotations.ErrNotAuthor
}

func (s *AnnotationStore) CreateReply(ctx context.Context, artifactID string, reply *model.AnnotationReply, viewer *annotations.Guest, limit annotations.GuestLimit) error {
	return sqldb.WithTx(ctx, s.conn, func(tx *sqlx.Tx) error {
		var locked string
		err := tx.GetContext(ctx, &locked, `
			UPDATE artifacts SET last_viewed_at = now()
			WHERE id = $1 AND deleted_at IS NULL
			RETURNING id;`, artifactID)
		if errors.Is(err, sql.ErrNoRows) {
			return errs.NewNotFoundErrorf("annotation not found")
		}
		if err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to lock artifact")
		}

		if viewer != nil {
			if err := guestQuota(ctx, tx, artifactID, viewer.ID, limit); err != nil {
				return err
			}
		}

		err = tx.GetContext(ctx, &reply.CreatedAt, `
			INSERT INTO artifact_annotation_replies (id, annotation_id, body, created_by, created_by_guest_id, created_via)
			SELECT $2, n.id, $4, $5, $6, $7
			FROM artifact_annotations n
			LEFT JOIN share_guests g ON g.id = n.created_by_guest_id
			WHERE n.artifact_id = $1 AND n.id = $3 AND n.deleted_at IS NULL
			  AND (CAST($8 AS TEXT) IS NULL OR (g.artifact_id = n.artifact_id AND g.email = CAST($8 AS TEXT)))
			RETURNING created_at;`,
			artifactID, reply.ID, reply.AnnotationID, reply.Body, reply.CreatedBy, reply.CreatedByGuestID, reply.CreatedVia, viewerEmail(viewer))
		if errors.Is(err, sql.ErrNoRows) {
			return errs.NewNotFoundErrorf("annotation not found")
		}
		if err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to insert annotation reply")
		}

		if viewer != nil {
			if _, err := tx.ExecContext(ctx, `
				UPDATE artifact_annotations SET resolved_at = NULL, resolved_by = NULL
				WHERE artifact_id = $1 AND id = $2 AND resolved_at IS NOT NULL;`, artifactID, reply.AnnotationID); err != nil {
				return errs.WrapInternalServerErrorf(err, "failed to reopen annotation")
			}
		}
		return nil
	})
}

func (s *AnnotationStore) ListReplies(ctx context.Context, artifactID string, annotationIDs []string, viewer *annotations.Guest) (map[string][]*model.AnnotationReplyDetail, error) {
	byAnnotation := map[string][]*model.AnnotationReplyDetail{}
	if len(annotationIDs) == 0 {
		return byAnnotation, nil
	}

	res, err := s.replies.Query(ctx, "AnnotationStore.ListReplies", `
		SELECT r.*, COALESCE(c.email, rg.email) AS created_by_email, COALESCE(c.name, '') AS created_by_name, rg.email AS guest_email
		FROM artifact_annotation_replies r
		JOIN artifact_annotations n ON n.id = r.annotation_id
		JOIN artifacts a ON a.id = n.artifact_id AND a.deleted_at IS NULL
		LEFT JOIN users c ON c.id = r.created_by
		LEFT JOIN share_guests rg ON rg.id = r.created_by_guest_id
		LEFT JOIN share_guests g ON g.id = n.created_by_guest_id
		WHERE n.artifact_id = :artifact_id AND n.id = ANY(CAST(:annotation_ids AS TEXT[]))
		  AND n.deleted_at IS NULL AND r.deleted_at IS NULL`+ownedByViewer+`
		ORDER BY r.created_at, r.id;`,
		map[string]any{"artifact_id": artifactID, "annotation_ids": pq.StringArray(annotationIDs), "guest_email": viewerEmail(viewer)})
	if err != nil {
		return nil, errs.WrapInternalServerErrorf(err, "failed to list annotation replies")
	}

	for _, r := range res {
		byAnnotation[r.AnnotationID] = append(byAnnotation[r.AnnotationID], r)
	}
	return byAnnotation, nil
}

func (s *AnnotationStore) DeleteReply(ctx context.Context, artifactID, annotationID, id string, by annotations.Actor) error {
	userID, guestID, guestEmail := actorParams(by)
	res, err := s.conn.ExecContext(ctx, `
		WITH touched AS (
			UPDATE artifacts SET last_viewed_at = now()
			WHERE id = $1 AND deleted_at IS NULL
			RETURNING id
		)
		UPDATE artifact_annotation_replies r
		SET deleted_at = now(), deleted_by = CAST($4 AS TEXT), deleted_by_guest_id = CAST($5 AS TEXT)
		FROM artifact_annotations n, touched t
		WHERE n.artifact_id = t.id AND n.id = $2 AND n.deleted_at IS NULL
		  AND r.annotation_id = n.id AND r.id = $3 AND r.deleted_at IS NULL
		  AND CASE WHEN CAST($5 AS TEXT) IS NULL
		      THEN r.created_by = CAST($4 AS TEXT) OR r.created_by_guest_id IS NOT NULL
		      ELSE EXISTS (
		          SELECT 1 FROM share_guests rg, share_guests g
		          WHERE rg.id = r.created_by_guest_id AND g.id = n.created_by_guest_id
		            AND rg.artifact_id = n.artifact_id AND g.artifact_id = n.artifact_id
		            AND rg.email = CAST($6 AS TEXT) AND g.email = CAST($6 AS TEXT))
		  END;`,
		artifactID, annotationID, id, userID, guestID, guestEmail)
	if err != nil {
		return errs.WrapInternalServerErrorf(err, "failed to delete annotation reply")
	}

	err = requireAffected(res, "reply not found")
	if err == nil || by.Guest != nil {
		return err
	}

	var exists bool
	if err := s.conn.GetContext(ctx, &exists, `
		SELECT EXISTS (
			SELECT 1 FROM artifact_annotation_replies r
			JOIN artifact_annotations n ON n.id = r.annotation_id
			JOIN artifacts a ON a.id = n.artifact_id AND a.deleted_at IS NULL
			WHERE n.artifact_id = $1 AND n.id = $2 AND r.id = $3 AND n.deleted_at IS NULL AND r.deleted_at IS NULL
		);`, artifactID, annotationID, id); err != nil {
		return errs.WrapInternalServerErrorf(err, "failed to check annotation reply")
	}
	if !exists {
		return errs.NewNotFoundErrorf("reply not found")
	}
	return annotations.ErrNotAuthor
}

func (s *AnnotationStore) PurgeDeleted(ctx context.Context, deletedFor time.Duration) (purgedAnnotations, purgedReplies int64, err error) {
	res, err := s.conn.ExecContext(ctx, `
		DELETE FROM artifact_annotation_replies WHERE deleted_at < now() - make_interval(secs => $1);`, deletedFor.Seconds())
	if err != nil {
		return 0, 0, errs.WrapInternalServerErrorf(err, "failed to purge deleted annotation replies")
	}
	if purgedReplies, err = res.RowsAffected(); err != nil {
		return 0, 0, errs.WrapInternalServerErrorf(err, "failed to count purged annotation replies")
	}

	res, err = s.conn.ExecContext(ctx, `
		DELETE FROM artifact_annotations WHERE deleted_at < now() - make_interval(secs => $1);`, deletedFor.Seconds())
	if err != nil {
		return 0, purgedReplies, errs.WrapInternalServerErrorf(err, "failed to purge deleted annotations")
	}
	if purgedAnnotations, err = res.RowsAffected(); err != nil {
		return 0, purgedReplies, errs.WrapInternalServerErrorf(err, "failed to count purged annotations")
	}

	return purgedAnnotations, purgedReplies, nil
}

func guestQuota(ctx context.Context, tx *sqlx.Tx, artifactID, guestID string, limit annotations.GuestLimit) error {
	var used int
	err := tx.GetContext(ctx, &used, `
		SELECT
			(SELECT count(*) FROM artifact_annotations n
			 JOIN share_guests g ON g.id = n.created_by_guest_id
			 WHERE g.artifact_id = me.artifact_id AND g.email = me.email AND n.created_at > now() - make_interval(secs => $3))
		  + (SELECT count(*) FROM artifact_annotation_replies r
			 JOIN share_guests g ON g.id = r.created_by_guest_id
			 WHERE g.artifact_id = me.artifact_id AND g.email = me.email AND r.created_at > now() - make_interval(secs => $3))
		FROM share_guests me
		WHERE me.id = $2 AND me.artifact_id = $1;`, artifactID, guestID, limit.Window.Seconds())
	if errors.Is(err, sql.ErrNoRows) {
		return errs.NewNotFoundErrorf("annotation not found")
	}
	if err != nil {
		return errs.WrapInternalServerErrorf(err, "failed to count guest annotations")
	}

	if used >= limit.Max {
		return annotations.ErrGuestLimit
	}
	return nil
}

func viewerEmail(viewer *annotations.Guest) *string {
	if viewer == nil {
		return nil
	}
	return &viewer.Email
}

func actorParams(by annotations.Actor) (userID, guestID, guestEmail *string) {
	if by.Guest != nil {
		return nil, &by.Guest.ID, &by.Guest.Email
	}
	return &by.UserID, nil, nil
}

func requireAffected(res sql.Result, notFound string) error {
	affected, err := res.RowsAffected()
	if err != nil {
		return errs.WrapInternalServerErrorf(err, "failed to count affected rows")
	}
	if affected == 0 {
		return errs.NewNotFoundErrorf("%s", notFound)
	}
	return nil
}
