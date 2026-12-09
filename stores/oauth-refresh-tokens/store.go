package oauthrefreshtokens

import (
	"context"
	"time"

	"github.com/kulikov/artifact-share/model"
)

type Store interface {
	GetByHash(ctx context.Context, tokenHash string) (*model.OAuthRefreshToken, error)
	Revoke(ctx context.Context, id string, revokedAt time.Time) error
}
