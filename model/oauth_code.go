package model

import "time"

type OAuthCode struct {
	ID             string
	CodeHash       string
	ClientID       string
	UserID         string
	RedirectUri    string
	CodeChallenge  string
	Scope          *string
	AccessTokenID  *string
	RefreshTokenID *string
	ExpiresAt      time.Time
	ConsumedAt     *time.Time
	CreatedAt      time.Time
}
