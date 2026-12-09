package sql //revive:disable:var-naming

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/kulikov/artifact-share/internal/errs"
	"github.com/kulikov/artifact-share/internal/sqldb"
	"github.com/kulikov/artifact-share/model"
	"github.com/kulikov/artifact-share/stores/artifacts"
)

type ArtifactStore struct {
	conn      sqldb.DB
	artifacts sqldb.DBTemplate[model.Artifact]
	details   sqldb.DBTemplate[model.ArtifactVersionDetail]
	metas     sqldb.DBTemplate[model.ArtifactVersionMeta]
	recent    sqldb.DBTemplate[model.RecentArtifact]
}

var _ artifacts.Store = (*ArtifactStore)(nil)

func NewArtifactStore(conn sqldb.DB, log *slog.Logger) *ArtifactStore {
	return &ArtifactStore{
		conn:      conn,
		artifacts: sqldb.NewTemplate[model.Artifact](conn, log),
		details:   sqldb.NewTemplate[model.ArtifactVersionDetail](conn, log),
		metas:     sqldb.NewTemplate[model.ArtifactVersionMeta](conn, log),
		recent:    sqldb.NewTemplate[model.RecentArtifact](conn, log),
	}
}

func (s *ArtifactStore) Create(ctx context.Context, artifact *model.Artifact, first *model.ArtifactVersion) (*model.ArtifactVersion, error) {
	var created model.ArtifactVersion

	err := sqldb.WithTx(ctx, s.conn, func(tx *sqlx.Tx) error {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO artifacts (id, title, current_version, created_by)
			VALUES ($1, $2, 1, $3);`,
			artifact.ID, first.Title, artifact.CreatedBy); err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to insert artifact")
		}

		row := tx.QueryRowxContext(ctx, `
			INSERT INTO artifact_versions (artifact_id, version, title, content, note, reverted_from, created_by)
			VALUES ($1, 1, $2, $3, $4, NULL, $5)
			RETURNING *;`,
			artifact.ID, first.Title, first.Content, first.Note, first.CreatedBy)
		if err := row.StructScan(&created); err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to insert first artifact version")
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return &created, nil
}

func (s *ArtifactStore) GetByID(ctx context.Context, id string) (*model.Artifact, error) {
	res, err := s.artifacts.QueryOne(ctx, "ArtifactStore.GetByID", `
		SELECT * FROM artifacts WHERE id = :id AND deleted_at IS NULL;`, map[string]any{"id": id})
	if err != nil && errors.Is(err, sqldb.ErrNoResults) {
		return nil, errs.NewNotFoundErrorf("artifact not found")
	}
	if err != nil {
		return nil, errs.WrapInternalServerErrorf(err, "failed to get artifact")
	}

	return res, nil
}

func (s *ArtifactStore) GetVersion(ctx context.Context, artifactID string, version *int) (*model.ArtifactVersionDetail, error) {
	res, err := s.details.QueryOne(ctx, "ArtifactStore.GetVersion", `
		SELECT v.*, a.current_version, a.title AS current_title, u.email AS created_by_email, u.name AS created_by_name
		FROM artifact_versions v
		JOIN artifacts a ON a.id = v.artifact_id
		JOIN users u ON u.id = v.created_by
		WHERE v.artifact_id = :artifact_id
		  AND v.version = COALESCE(CAST(:version AS INT), a.current_version)
		  AND v.deleted_at IS NULL
		  AND a.deleted_at IS NULL;`,
		map[string]any{"artifact_id": artifactID, "version": version})
	if err != nil && errors.Is(err, sqldb.ErrNoResults) {
		return nil, errs.NewNotFoundErrorf("artifact version not found")
	}
	if err != nil {
		return nil, errs.WrapInternalServerErrorf(err, "failed to get artifact version")
	}

	return res, nil
}

func (s *ArtifactStore) ListVersions(ctx context.Context, artifactID string, beforeVersion *int, limit int) ([]*model.ArtifactVersionMeta, error) {
	res, err := s.metas.Query(ctx, "ArtifactStore.ListVersions", `
		SELECT v.version, v.title, v.note, v.reverted_from, v.created_at,
		       u.email AS created_by_email, u.name AS created_by_name
		FROM artifact_versions v
		JOIN artifacts a ON a.id = v.artifact_id AND a.deleted_at IS NULL
		JOIN users u ON u.id = v.created_by
		WHERE v.artifact_id = :artifact_id
		  AND v.deleted_at IS NULL
		  AND (CAST(:before_version AS INT) IS NULL OR v.version < CAST(:before_version AS INT))
		ORDER BY v.version DESC
		LIMIT CAST(:limit AS BIGINT);`,
		map[string]any{"artifact_id": artifactID, "before_version": beforeVersion, "limit": limit})
	if err != nil {
		return nil, errs.WrapInternalServerErrorf(err, "failed to list artifact versions")
	}

	return res, nil
}

func (s *ArtifactStore) ListRecent(ctx context.Context, userID string, since time.Time) ([]*model.RecentArtifact, error) {
	res, err := s.recent.Query(ctx, "ArtifactStore.ListRecent", `
		WITH published AS (
			SELECT artifact_id, max(created_at) AS published_at
			FROM artifact_versions
			WHERE created_by = :user_id AND created_at >= CAST(:since AS TIMESTAMPTZ) AND deleted_at IS NULL
			GROUP BY artifact_id
		), opened AS (
			SELECT artifact_id, max(viewed_at) AS opened_at
			FROM artifact_views
			WHERE user_id = :user_id AND viewed_at >= CAST(:since AS TIMESTAMPTZ)
			GROUP BY artifact_id
		)

		SELECT a.id, a.title, a.current_version, a.created_by = :user_id AS is_author,
		       cv.created_at AS updated_at, u.email AS updated_by_email, u.name AS updated_by_name,
		       p.published_at, o.opened_at
		FROM artifacts a
		JOIN artifact_versions cv ON cv.artifact_id = a.id AND cv.version = a.current_version
		JOIN users u ON u.id = cv.created_by
		LEFT JOIN published p ON p.artifact_id = a.id
		LEFT JOIN opened o ON o.artifact_id = a.id
		WHERE a.deleted_at IS NULL
		  AND (p.artifact_id IS NOT NULL OR o.artifact_id IS NOT NULL)
		ORDER BY greatest(p.published_at, o.opened_at) DESC;`,
		map[string]any{"user_id": userID, "since": since})
	if err != nil {
		return nil, errs.WrapInternalServerErrorf(err, "failed to list recent artifacts")
	}

	return res, nil
}

func (s *ArtifactStore) AppendVersion(ctx context.Context, artifactID string, baseVersion int, version *model.ArtifactVersion) (*model.ArtifactVersion, error) {
	var appended model.ArtifactVersion

	err := sqldb.WithTx(ctx, s.conn, func(tx *sqlx.Tx) error {
		current, err := lockArtifact(ctx, tx, artifactID)
		if err != nil {
			return err
		}

		if current != baseVersion {
			return artifacts.ErrVersionConflict
		}

		row := tx.QueryRowxContext(ctx, `
			INSERT INTO artifact_versions (artifact_id, version, title, content, note, reverted_from, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			RETURNING *;`,
			artifactID, current+1, version.Title, version.Content, version.Note, version.RevertedFrom, version.CreatedBy)
		if err := row.StructScan(&appended); err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to insert artifact version")
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE artifacts SET current_version = $1, title = $2, updated_at = now() WHERE id = $3;`,
			appended.Version, appended.Title, artifactID); err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to advance current_version")
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return &appended, nil
}

func (s *ArtifactStore) Delete(ctx context.Context, id, deletedBy string) error {
	res, err := s.conn.ExecContext(ctx, `
		UPDATE artifacts SET deleted_at = now(), deleted_by = $2
		WHERE id = $1 AND deleted_at IS NULL;`, id, deletedBy)
	if err != nil {
		return errs.WrapInternalServerErrorf(err, "failed to delete artifact")
	}

	return requireAffected(res, "artifact not found")
}

func (s *ArtifactStore) DeleteVersion(ctx context.Context, artifactID string, version int, deletedBy string, move artifacts.AnnotationMover) error {
	return sqldb.WithTx(ctx, s.conn, func(tx *sqlx.Tx) error {
		current, err := lockArtifact(ctx, tx, artifactID)
		if err != nil {
			return err
		}

		if version == current {
			return artifacts.ErrVersionIsCurrent
		}

		res, err := tx.ExecContext(ctx, `
			UPDATE artifact_versions SET deleted_at = now(), deleted_by = $3
			WHERE artifact_id = $1 AND version = $2 AND deleted_at IS NULL;`, artifactID, version, deletedBy)
		if err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to delete artifact version")
		}
		if err := requireAffected(res, "artifact version not found"); err != nil {
			return err
		}

		var moving []*model.Annotation
		if err := tx.SelectContext(ctx, &moving, `
			SELECT * FROM artifact_annotations WHERE artifact_id = $1 AND version = $2 FOR UPDATE;`, artifactID, version); err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to read annotations of the deleted version")
		}

		if len(moving) > 0 && move != nil {
			var deletedContent, currentContent string
			if err := tx.GetContext(ctx, &deletedContent, `SELECT content FROM artifact_versions WHERE artifact_id = $1 AND version = $2;`, artifactID, version); err != nil {
				return errs.WrapInternalServerErrorf(err, "failed to read the deleted version")
			}
			if err := tx.GetContext(ctx, &currentContent, `SELECT content FROM artifact_versions WHERE artifact_id = $1 AND version = $2;`, artifactID, current); err != nil {
				return errs.WrapInternalServerErrorf(err, "failed to read the current version")
			}

			move(moving, deletedContent, currentContent)
			for _, a := range moving {
				if _, err := tx.ExecContext(ctx, `
					UPDATE artifact_annotations SET version = $3, quote = $4, prefix = $5, suffix = $6, position = $7
					WHERE artifact_id = $1 AND id = $2;`,
					artifactID, a.ID, current, a.Quote, a.Prefix, a.Suffix, a.Position); err != nil {
					return errs.WrapInternalServerErrorf(err, "failed to move annotation %s", a.ID)
				}
			}
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE artifact_annotations SET version = $3, quote = '', prefix = '', suffix = '', position = 0
			WHERE artifact_id = $1 AND version = $2;`, artifactID, version, current); err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to detach annotations of the deleted version")
		}

		return nil
	})
}

func (s *ArtifactStore) RecordView(ctx context.Context, view *model.ArtifactView) error {
	switch view.ViewerKind {
	case model.ViewerKindMember, model.ViewerKindGuest, model.ViewerKindMCP:
	default:
		return errs.NewBadRequestErrorf("unknown viewer kind %q", view.ViewerKind)
	}

	if _, err := s.conn.ExecContext(ctx, `
		WITH viewed AS (
			UPDATE artifacts SET last_viewed_at = now()
			WHERE id = $1 AND deleted_at IS NULL
			RETURNING id
		)
		INSERT INTO artifact_views (artifact_id, version, viewer_kind, user_id, share_link_id, share_guest_id)
		SELECT id, $2, $3, $4, $5, $6 FROM viewed;`,
		view.ArtifactID, view.Version, view.ViewerKind, view.UserID, view.ShareLinkID, view.ShareGuestID); err != nil {
		return errs.WrapInternalServerErrorf(err, "failed to record artifact view")
	}

	return nil
}

func (s *ArtifactStore) SoftDeleteIdle(ctx context.Context, idleFor time.Duration) (int64, error) {
	res, err := s.conn.ExecContext(ctx, `
		UPDATE artifacts SET deleted_at = now()
		WHERE deleted_at IS NULL
		  AND greatest(updated_at, last_viewed_at) < now() - make_interval(secs => $1);`,
		idleFor.Seconds())
	if err != nil {
		return 0, errs.WrapInternalServerErrorf(err, "failed to soft-delete idle artifacts")
	}

	return res.RowsAffected()
}

func (s *ArtifactStore) PurgeDeleted(ctx context.Context, deletedFor time.Duration) (purged, versions int64, err error) {
	var ids []string
	if err := s.conn.SelectContext(ctx, &ids, `
		SELECT id FROM artifacts WHERE deleted_at < now() - make_interval(secs => $1);`, deletedFor.Seconds()); err != nil {
		return 0, 0, errs.WrapInternalServerErrorf(err, "failed to list purgeable artifacts")
	}

	for _, id := range ids {
		if err := s.purgeArtifact(ctx, id); err != nil {
			return purged, 0, err
		}
		purged++
	}

	res, err := s.conn.ExecContext(ctx, `
		DELETE FROM artifact_versions WHERE deleted_at < now() - make_interval(secs => $1);`, deletedFor.Seconds())
	if err != nil {
		return purged, 0, errs.WrapInternalServerErrorf(err, "failed to purge deleted artifact versions")
	}
	versions, err = res.RowsAffected()
	if err != nil {
		return purged, 0, errs.WrapInternalServerErrorf(err, "failed to count purged artifact versions")
	}

	return purged, versions, nil
}

func (s *ArtifactStore) purgeArtifact(ctx context.Context, id string) error {
	return sqldb.WithTx(ctx, s.conn, func(tx *sqlx.Tx) error {
		var locked string
		if err := tx.GetContext(ctx, &locked, `SELECT id FROM artifacts WHERE id = $1 AND deleted_at IS NOT NULL FOR UPDATE;`, id); err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to lock deleted artifact %s", id)
		}

		for _, table := range []string{"artifact_views", "share_links", "artifact_annotations", "artifact_versions"} {
			if _, err := tx.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %s WHERE artifact_id = $1;`, table), id); err != nil {
				return errs.WrapInternalServerErrorf(err, "failed to purge %s of artifact %s", table, id)
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM artifacts WHERE id = $1;`, id); err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to purge artifact %s", id)
		}

		return nil
	})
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

func lockArtifact(ctx context.Context, tx *sqlx.Tx, id string) (int, error) {
	var current int
	if err := tx.GetContext(ctx, &current, `SELECT current_version FROM artifacts WHERE id = $1 AND deleted_at IS NULL FOR UPDATE;`, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, errs.NewNotFoundErrorf("artifact not found")
		}
		return 0, errs.WrapInternalServerErrorf(err, "failed to lock artifact")
	}
	return current, nil
}
