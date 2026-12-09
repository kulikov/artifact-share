package sharelinks

import (
	"context"
	"time"

	"github.com/kulikov/artifact-share/model"
)

type RedeemParams struct {
	TokenHash   string
	BrowserHash string
	IP          *string
	UserAgent   *string
}

type Store interface {
	Create(ctx context.Context, link *model.ShareLink) (*model.ShareLink, error)
	GetByTokenHash(ctx context.Context, tokenHash string) (*model.ShareLink, error)
	ListByArtifact(ctx context.Context, artifactID string) ([]*model.ShareLinkDetail, error)
	Redeem(ctx context.Context, params RedeemParams) (*model.ShareLink, error)
	Revoke(ctx context.Context, artifactID, id string) (*model.ShareLink, error)
	FindGrant(ctx context.Context, browserHash, artifactID string, redeemedSince time.Time) (*model.ShareLink, error)
	HasAnyGrant(ctx context.Context, browserHash string, redeemedSince time.Time) (bool, error)
}
