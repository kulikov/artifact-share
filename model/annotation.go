package model

import "time"

const (
	AnnotationStatusOpen     = "open"
	AnnotationStatusResolved = "resolved"
	AnnotationStatusAll      = "all"
)

type Annotation struct {
	ID               string
	ArtifactID       string
	Version          int
	Quote            string
	Prefix           string
	Suffix           string
	Position         int
	Body             string
	CreatedBy        *string
	CreatedVia       string
	CreatedAt        time.Time
	ResolvedAt       *time.Time
	ResolvedBy       *string
	DeletedAt        *time.Time
	DeletedBy        *string
	CreatedByGuestID *string
	DeletedByGuestID *string
}

type AnnotationDetail struct {
	Annotation
	CreatedByEmail  string
	CreatedByName   string
	GuestEmail      *string
	ResolvedByEmail *string
	ResolvedByName  *string
}

type AnnotationReply struct {
	ID               string
	AnnotationID     string
	Body             string
	CreatedBy        *string
	CreatedVia       string
	CreatedAt        time.Time
	DeletedAt        *time.Time
	DeletedBy        *string
	CreatedByGuestID *string
	DeletedByGuestID *string
}

type AnnotationReplyDetail struct {
	AnnotationReply
	CreatedByEmail string
	CreatedByName  string
	GuestEmail     *string
}
