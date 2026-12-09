package oauthrefreshtokens

import (
	"context"

	"github.com/kulikov/artifact-share/model"
)

type Store interface {
	GetByHash(ctx context.Context, tokenHash string) (*model.OAuthRefreshToken, error)
}
