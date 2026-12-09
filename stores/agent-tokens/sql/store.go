package sql //revive:disable:var-naming

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/kulikov/artifact-share/internal/errs"
	"github.com/kulikov/artifact-share/internal/sqldb"
	"github.com/kulikov/artifact-share/model"
	agenttokens "github.com/kulikov/artifact-share/stores/agent-tokens"
)

type AgentTokenStore struct {
	db sqldb.DBTemplate[model.AgentToken]
}

var _ agenttokens.Store = (*AgentTokenStore)(nil)

func NewAgentTokenStore(conn sqldb.DB, log *slog.Logger) *AgentTokenStore {
	return &AgentTokenStore{
		db: sqldb.NewTemplate[model.AgentToken](conn, log),
	}
}

func (s *AgentTokenStore) GetByTokenHash(ctx context.Context, tokenHash string) (*model.AgentToken, error) {
	res, err := s.db.QueryOne(ctx, "AgentTokenStore.GetByTokenHash", `
		SELECT * FROM agent_tokens WHERE token_hash = :token_hash;`, map[string]any{"token_hash": tokenHash})
	if err != nil && errors.Is(err, sqldb.ErrNoResults) {
		return nil, errs.NewNotFoundErrorf("agent token not found")
	}
	if err != nil {
		return nil, errs.WrapInternalServerErrorf(err, "failed to get agent token")
	}

	return res, nil
}

func (s *AgentTokenStore) Revoke(ctx context.Context, id string, revokedAt time.Time) error {
	err := s.db.Exec(ctx, "AgentTokenStore.Revoke", `
		UPDATE agent_tokens SET revoked_at = :revoked_at WHERE id = :id;`,
		map[string]any{"id": id, "revoked_at": revokedAt})
	if err != nil {
		return errs.WrapInternalServerErrorf(err, "failed to revoke agent token")
	}

	return nil
}

func (s *AgentTokenStore) UpdateLastUsedAt(ctx context.Context, id string, lastUsedAt time.Time) error {
	err := s.db.Exec(ctx, "AgentTokenStore.UpdateLastUsedAt", `
		UPDATE agent_tokens SET last_used_at = :last_used_at WHERE id = :id;`,
		map[string]any{"id": id, "last_used_at": lastUsedAt})
	if err != nil {
		return errs.WrapInternalServerErrorf(err, "failed to update agent token last_used_at")
	}

	return nil
}
