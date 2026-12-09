package model

import "time"

type OAuthRefreshToken struct {
	ID             string
	ClientID       string
	UserID         string
	TokenHash      string
	AccessTokenID  string
	Scope          *string
	ExpiresAt      time.Time
	RevokedAt      *time.Time
	RotatedFrom    *string
	FamilyID       string
	GrantExpiresAt time.Time
	CreatedAt      time.Time
}
