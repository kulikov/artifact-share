package model

import "time"

const ArtifactIDPattern = `[a-z2-7]{12}`

const (
	ViewerKindMember = "member"
	ViewerKindGuest  = "guest"
	ViewerKindMCP    = "mcp"
)

type Artifact struct {
	ID             string
	Title          string
	CurrentVersion int
	CreatedBy      string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	LastViewedAt   *time.Time
	DeletedAt      *time.Time
	DeletedBy      *string
}

type ArtifactVersion struct {
	ArtifactID   string
	Version      int
	Title        string
	Content      string
	Note         *string
	RevertedFrom *int
	CreatedBy    string
	CreatedAt    time.Time
	DeletedAt    *time.Time
	DeletedBy    *string
}

type ArtifactVersionMeta struct {
	Version        int
	Title          string
	Note           *string
	RevertedFrom   *int
	CreatedByEmail string
	CreatedByName  string
	CreatedAt      time.Time
}

type ArtifactView struct {
	ID           int64
	ArtifactID   string
	Version      int
	ViewerKind   string
	UserID       *string
	ShareLinkID  *string
	ShareGuestID *string
	ViewedAt     time.Time
}

type RecentArtifact struct {
	ID             string
	Title          string
	CurrentVersion int
	UpdatedAt      time.Time
	UpdatedByEmail string
	UpdatedByName  string
	IsAuthor       bool
	PublishedAt    *time.Time
	OpenedAt       *time.Time
}

type ArtifactVersionDetail struct {
	ArtifactVersion
	CurrentVersion int
	CurrentTitle   string
	CreatedByEmail string
	CreatedByName  string
}
