package model

import "time"

type AgentToken struct {
	ID         string
	UserID     string
	Name       string
	TokenHash  string
	ExpiresAt  time.Time
	RevokedAt  *time.Time
	LastUsedAt *time.Time
	CreatedAt  time.Time
}
