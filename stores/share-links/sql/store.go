package sql //revive:disable:var-naming

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/kulikov/artifact-share/internal/errs"
	"github.com/kulikov/artifact-share/internal/sqldb"
	"github.com/kulikov/artifact-share/model"
	sharelinks "github.com/kulikov/artifact-share/stores/share-links"
)

type ShareLinkStore struct {
	links   sqldb.DBTemplate[model.ShareLink]
	details sqldb.DBTemplate[model.ShareLinkDetail]
}

var _ sharelinks.Store = (*ShareLinkStore)(nil)

func NewShareLinkStore(conn sqldb.DB, log *slog.Logger) *ShareLinkStore {
	return &ShareLinkStore{
		links:   sqldb.NewTemplate[model.ShareLink](conn, log),
		details: sqldb.NewTemplate[model.ShareLinkDetail](conn, log),
	}
}

func (s *ShareLinkStore) Create(ctx context.Context, link *model.ShareLink) (*model.ShareLink, error) {
	res, err := s.links.QueryOne(ctx, "ShareLinkStore.Create", `
		WITH locked AS (
			SELECT id FROM artifacts WHERE id = :artifact_id AND deleted_at IS NULL FOR UPDATE
		)
		INSERT INTO share_links (id, artifact_id, token_hash, created_by, expires_at)
		SELECT CAST(:id AS TEXT), locked.id, CAST(:token_hash AS TEXT), CAST(:created_by AS TEXT), CAST(:expires_at AS TIMESTAMPTZ) FROM locked
		RETURNING *;`, link)
	if err != nil && errors.Is(err, sqldb.ErrNoResults) {
		return nil, errs.NewNotFoundErrorf("artifact not found")
	}
	if err != nil && sqldb.ViolateConstraintsError(err, "share_links_token_hash_uniq") {
		return nil, errs.NewConflictErrorf("share link token hash collision")
	}
	if err != nil {
		return nil, errs.WrapInternalServerErrorf(err, "failed to insert share link")
	}

	return res, nil
}

func (s *ShareLinkStore) GetByTokenHash(ctx context.Context, tokenHash string) (*model.ShareLink, error) {
	res, err := s.links.QueryOne(ctx, "ShareLinkStore.GetByTokenHash", `
		SELECT l.* FROM share_links l
		JOIN artifacts a ON a.id = l.artifact_id AND a.deleted_at IS NULL
		WHERE l.token_hash = :token_hash;`, map[string]any{"token_hash": tokenHash})
	if err != nil && errors.Is(err, sqldb.ErrNoResults) {
		return nil, errs.NewNotFoundErrorf("share link not found")
	}
	if err != nil {
		return nil, errs.WrapInternalServerErrorf(err, "failed to get share link")
	}

	return res, nil
}

func (s *ShareLinkStore) ListByArtifact(ctx context.Context, artifactID string) ([]*model.ShareLinkDetail, error) {
	res, err := s.details.Query(ctx, "ShareLinkStore.ListByArtifact", `
		SELECT l.*, u.email AS created_by_email, u.name AS created_by_name
		FROM share_links l
		JOIN artifacts a ON a.id = l.artifact_id AND a.deleted_at IS NULL
		JOIN users u ON u.id = l.created_by
		WHERE l.artifact_id = :artifact_id
		ORDER BY l.created_at DESC;`, map[string]any{"artifact_id": artifactID})
	if err != nil {
		return nil, errs.WrapInternalServerErrorf(err, "failed to list share links")
	}

	return res, nil
}

func (s *ShareLinkStore) Redeem(ctx context.Context, params sharelinks.RedeemParams) (*model.ShareLink, error) {
	res, err := s.links.QueryOne(ctx, "ShareLinkStore.Redeem", `
		UPDATE share_links
		SET redeemed_at = now(), redeemed_browser_hash = :browser_hash,
		    redeemed_ip = :ip, redeemed_user_agent = :user_agent
		WHERE token_hash = :token_hash
		  AND redeemed_at IS NULL
		  AND revoked_at IS NULL
		  AND expires_at > now()
		RETURNING *;`,
		map[string]any{"token_hash": params.TokenHash, "browser_hash": params.BrowserHash, "ip": params.IP, "user_agent": params.UserAgent})
	if err != nil && errors.Is(err, sqldb.ErrNoResults) {
		return nil, errs.NewNotFoundErrorf("no redeemable share link")
	}
	if err != nil {
		return nil, errs.WrapInternalServerErrorf(err, "failed to redeem share link")
	}

	return res, nil
}

func (s *ShareLinkStore) Revoke(ctx context.Context, artifactID, id string) (*model.ShareLink, error) {
	res, err := s.links.QueryOne(ctx, "ShareLinkStore.Revoke", `
		UPDATE share_links l SET revoked_at = COALESCE(l.revoked_at, now())
		FROM artifacts a
		WHERE l.id = :id
		  AND l.artifact_id = :artifact_id
		  AND a.id = l.artifact_id
		  AND a.deleted_at IS NULL
		RETURNING l.*;`, map[string]any{"id": id, "artifact_id": artifactID})
	if err != nil && errors.Is(err, sqldb.ErrNoResults) {
		return nil, errs.NewNotFoundErrorf("share link not found")
	}
	if err != nil {
		return nil, errs.WrapInternalServerErrorf(err, "failed to revoke share link")
	}

	return res, nil
}

func (s *ShareLinkStore) FindGrant(ctx context.Context, browserHash, artifactID string, redeemedSince time.Time) (*model.ShareLink, error) {
	res, err := s.links.QueryOne(ctx, "ShareLinkStore.FindGrant", `
		SELECT l.* FROM share_links l
		JOIN artifacts a ON a.id = l.artifact_id AND a.deleted_at IS NULL
		WHERE l.redeemed_browser_hash = :browser_hash
		  AND l.artifact_id = :artifact_id
		  AND l.revoked_at IS NULL
		  AND l.redeemed_at > :since
		ORDER BY l.redeemed_at DESC
		LIMIT 1;`, map[string]any{"browser_hash": browserHash, "artifact_id": artifactID, "since": redeemedSince})
	if err != nil && errors.Is(err, sqldb.ErrNoResults) {
		return nil, nil
	}
	if err != nil {
		return nil, errs.WrapInternalServerErrorf(err, "failed to check share link grant")
	}

	return res, nil
}

func (s *ShareLinkStore) HasAnyGrant(ctx context.Context, browserHash string, redeemedSince time.Time) (bool, error) {
	res, err := s.links.Query(ctx, "ShareLinkStore.HasAnyGrant", `
		SELECT l.* FROM share_links l
		JOIN artifacts a ON a.id = l.artifact_id AND a.deleted_at IS NULL
		WHERE l.redeemed_browser_hash = :browser_hash
		  AND l.revoked_at IS NULL
		  AND l.redeemed_at > :since
		LIMIT 1;`, map[string]any{"browser_hash": browserHash, "since": redeemedSince})
	if err != nil {
		return false, errs.WrapInternalServerErrorf(err, "failed to check share link grants")
	}

	return len(res) > 0, nil
}
