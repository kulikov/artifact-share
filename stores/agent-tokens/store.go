package agenttokens

import (
	"context"
	"time"

	"github.com/kulikov/artifact-share/model"
)

type Store interface {
	GetByTokenHash(ctx context.Context, tokenHash string) (*model.AgentToken, error)
	Revoke(ctx context.Context, id string, revokedAt time.Time) error
	UpdateLastUsedAt(ctx context.Context, id string, lastUsedAt time.Time) error
}
