package sql //revive:disable:var-naming

import (
	"context"
	"log/slog"

	"github.com/kulikov/artifact-share/internal/errs"
	"github.com/kulikov/artifact-share/internal/sqldb"
	"github.com/kulikov/artifact-share/model"
	oauthcodes "github.com/kulikov/artifact-share/stores/oauth-codes"
)

type OAuthCodeStore struct {
	db sqldb.DBTemplate[model.OAuthCode]
}

var _ oauthcodes.Store = (*OAuthCodeStore)(nil)

func NewOAuthCodeStore(conn sqldb.DB, log *slog.Logger) *OAuthCodeStore {
	return &OAuthCodeStore{
		db: sqldb.NewTemplate[model.OAuthCode](conn, log),
	}
}

func (s *OAuthCodeStore) Create(ctx context.Context, code *model.OAuthCode) (*model.OAuthCode, error) {
	res, err := s.db.QueryOne(ctx, "OAuthCodeStore.Create", `
		INSERT INTO oauth_codes (id, code_hash, client_id, user_id, redirect_uri, code_challenge, scope, expires_at)
		VALUES (:id, :code_hash, :client_id, :user_id, :redirect_uri, :code_challenge, :scope, :expires_at)
		RETURNING *;`, code)
	if err != nil && sqldb.ViolateConstraintsError(err, "oauth_codes_code_hash_uniq") {
		return nil, errs.NewConflictErrorf("oauth code hash collision")
	}
	if err != nil {
		return nil, errs.WrapInternalServerErrorf(err, "failed to insert oauth code")
	}

	return res, nil
}
