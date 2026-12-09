package model

import "time"

type ShareGuest struct {
	ID                        string
	ArtifactID                string
	Email                     string
	SourceLinkID              *string
	RequestedAt               *time.Time
	RequestedIP               *string
	RequestedUserAgent        *string
	InvitedBy                 *string
	ApprovedAt                *time.Time
	ApprovedBy                *string
	DeniedAt                  *time.Time
	DeniedBy                  *string
	RevokedAt                 *time.Time
	RevokedBy                 *string
	NotifiedAt                *time.Time
	AccessMailedAt            *time.Time
	CreatedAt                 time.Time
	InviteCodeHash            *string
	InviteExpiresAt           *time.Time
	InviteRedeemedAt          *time.Time
	InviteRedeemedBrowserHash *string
}

type ShareGuestDetail struct {
	ShareGuest
	InvitedByEmail       *string
	InvitedByName        *string
	ApprovedByEmail      *string
	ApprovedByName       *string
	SourceLinkCreatedAt  *time.Time
	SourceLinkRedeemedAt *time.Time
	SourceLinkByEmail    *string
	SourceLinkByName     *string
}

type ShareGuestBrowser struct {
	GuestID     string
	BrowserHash string
	VerifiedAt  time.Time
	IP          *string
	UserAgent   *string
}

type ShareGuestCode struct {
	ID           string
	ArtifactID   string
	Email        string
	BrowserHash  string
	SourceLinkID *string
	CodeHash     string
	Attempts     int
	CreatedAt    time.Time
	ExpiresAt    time.Time
	ConsumedAt   *time.Time
	IP           *string
}

type ShareGuestRequestMail struct {
	ArtifactID string
	GuestEmail string
	ToEmail    string
}
