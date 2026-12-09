package sql //revive:disable:var-naming

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/lib/pq"

	"github.com/kulikov/artifact-share/internal/errs"
	"github.com/kulikov/artifact-share/internal/sqldb"
	"github.com/kulikov/artifact-share/model"
	oauthclients "github.com/kulikov/artifact-share/stores/oauth-clients"
)

type OAuthClientStore struct {
	conn sqldb.DB
	db   sqldb.DBTemplate[model.OAuthClient]
}

var _ oauthclients.Store = (*OAuthClientStore)(nil)

func NewOAuthClientStore(conn sqldb.DB, log *slog.Logger) *OAuthClientStore {
	return &OAuthClientStore{
		conn: conn,
		db:   sqldb.NewTemplate[model.OAuthClient](conn, log),
	}
}

func (s *OAuthClientStore) Create(ctx context.Context, client *model.OAuthClient) (*model.OAuthClient, error) {
	if client.RedirectUris == nil {
		client.RedirectUris = pq.StringArray{}
	}

	res, err := s.db.QueryOne(ctx, "OAuthClientStore.Create", `
		INSERT INTO oauth_clients (id, name, redirect_uris)
		VALUES (:id, :name, :redirect_uris)
		RETURNING *;`, client)
	if err != nil {
		return nil, errs.WrapInternalServerErrorf(err, "failed to insert oauth client")
	}

	return res, nil
}

func (s *OAuthClientStore) GetByID(ctx context.Context, id string) (*model.OAuthClient, error) {
	res, err := s.db.QueryOne(ctx, "OAuthClientStore.GetByID", `
		SELECT * FROM oauth_clients WHERE id = :id;`, map[string]any{"id": id})
	if err != nil && errors.Is(err, sqldb.ErrNoResults) {
		return nil, errs.NewNotFoundErrorf("oauth client not found")
	}
	if err != nil {
		return nil, errs.WrapInternalServerErrorf(err, "failed to get oauth client")
	}

	return res, nil
}

func (s *OAuthClientStore) DeleteUnused(ctx context.Context, olderThan time.Duration) (int64, error) {
	res, err := s.conn.ExecContext(ctx, `
		DELETE FROM oauth_clients c
		WHERE c.created_at < now() - make_interval(secs => $1)
		  AND NOT EXISTS (SELECT 1 FROM oauth_codes WHERE client_id = c.id)
		  AND NOT EXISTS (SELECT 1 FROM oauth_refresh_tokens WHERE client_id = c.id);`, olderThan.Seconds())
	if err != nil {
		return 0, errs.WrapInternalServerErrorf(err, "failed to delete unused oauth clients")
	}

	return res.RowsAffected()
}
