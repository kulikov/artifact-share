package model

import "time"

type ShareLink struct {
	ID                  string
	ArtifactID          string
	TokenHash           string
	CreatedBy           string
	CreatedAt           time.Time
	ExpiresAt           time.Time
	RedeemedAt          *time.Time
	RedeemedBrowserHash *string
	RedeemedIP          *string
	RedeemedUserAgent   *string
	RevokedAt           *time.Time
}

type ShareLinkDetail struct {
	ShareLink
	CreatedByEmail string
	CreatedByName  string
}
