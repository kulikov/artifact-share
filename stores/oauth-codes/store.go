package oauthcodes

import (
	"context"

	"github.com/kulikov/artifact-share/model"
)

type Store interface {
	Create(ctx context.Context, code *model.OAuthCode) (*model.OAuthCode, error)
}
