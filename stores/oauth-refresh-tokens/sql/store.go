package sql //revive:disable:var-naming

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/kulikov/artifact-share/internal/errs"
	"github.com/kulikov/artifact-share/internal/sqldb"
	"github.com/kulikov/artifact-share/model"
	oauthrefreshtokens "github.com/kulikov/artifact-share/stores/oauth-refresh-tokens"
)

type OAuthRefreshTokenStore struct {
	db sqldb.DBTemplate[model.OAuthRefreshToken]
}

var _ oauthrefreshtokens.Store = (*OAuthRefreshTokenStore)(nil)

func NewOAuthRefreshTokenStore(conn sqldb.DB, log *slog.Logger) *OAuthRefreshTokenStore {
	return &OAuthRefreshTokenStore{
		db: sqldb.NewTemplate[model.OAuthRefreshToken](conn, log),
	}
}

func (s *OAuthRefreshTokenStore) GetByHash(ctx context.Context, tokenHash string) (*model.OAuthRefreshToken, error) {
	res, err := s.db.QueryOne(ctx, "OAuthRefreshTokenStore.GetByHash", `
		SELECT * FROM oauth_refresh_tokens WHERE token_hash = :token_hash;`, map[string]any{"token_hash": tokenHash})
	if err != nil && errors.Is(err, sqldb.ErrNoResults) {
		return nil, errs.NewNotFoundErrorf("oauth refresh token not found")
	}
	if err != nil {
		return nil, errs.WrapInternalServerErrorf(err, "failed to get oauth refresh token")
	}

	return res, nil
}

func (s *OAuthRefreshTokenStore) Revoke(ctx context.Context, id string, revokedAt time.Time) error {
	err := s.db.Exec(ctx, "OAuthRefreshTokenStore.Revoke", `
		UPDATE oauth_refresh_tokens SET revoked_at = :revoked_at WHERE id = :id AND revoked_at IS NULL;`,
		map[string]any{"id": id, "revoked_at": revokedAt})
	if err != nil {
		return errs.WrapInternalServerErrorf(err, "failed to revoke oauth refresh token")
	}

	return nil
}
