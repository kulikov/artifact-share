package model

import (
	"time"

	"github.com/lib/pq"
)

type OAuthClient struct {
	ID           string
	Name         string
	RedirectUris pq.StringArray
	CreatedAt    time.Time
}
