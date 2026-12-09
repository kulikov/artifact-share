package oauthclients

import (
	"context"
	"time"

	"github.com/kulikov/artifact-share/model"
)

type Store interface {
	Create(ctx context.Context, client *model.OAuthClient) (*model.OAuthClient, error)
	GetByID(ctx context.Context, id string) (*model.OAuthClient, error)
	DeleteUnused(ctx context.Context, olderThan time.Duration) (int64, error)
}
