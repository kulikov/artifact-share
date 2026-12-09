package shareguests

import (
	"context"
	"errors"
	"time"

	"github.com/kulikov/artifact-share/model"
)

var ErrTooManyRequests = errors.New("shareguests: too many code requests")

const (
	VerifyUnknown = "unknown"
	VerifyDead    = "dead"
	VerifyWrong   = "wrong"
	VerifyMuted   = "muted"
	VerifyEntered = "entered"
)

const (
	InviteNone     = ""
	InviteCreated  = "created"
	InviteApproved = "approved"
)

type Limits struct {
	EmailPerMinute int
	EmailPerDay    int
	ArtifactPerDay int
	IPPerDay       int
	TotalPerDay    int
}

type VerifyParams struct {
	CodeID      string
	CodeHash    string
	BrowserHash string
	NewGuestID  string
	MaxAttempts int
	RequestTTL  time.Duration
	DenialQuiet time.Duration
	IP          *string
	UserAgent   *string
}

type VerifyOutcome struct {
	Result string
	Guest  *model.ShareGuest
}

type InviteCodeParams struct {
	ArtifactID string
	GuestID    string
	CodeHash   string
	TTL        time.Duration
}

type RedeemInviteParams struct {
	ArtifactID  string
	CodeHash    func(guestID string) string
	BrowserHash string
	GrantTTL    time.Duration
	IP          *string
	UserAgent   *string
}

type RequestMailParams struct {
	GuestID        string
	RequestTTL     time.Duration
	MailsPerDayCap int
}

type Store interface {
	IssueCode(ctx context.Context, code *model.ShareGuestCode, limits Limits) error
	CheckLimits(ctx context.Context, email string, ip *string, limits Limits) error
	DeleteCode(ctx context.Context, id string) error
	Verify(ctx context.Context, params *VerifyParams) (*VerifyOutcome, error)
	ClaimRequestMail(ctx context.Context, params *RequestMailParams) (*model.ShareGuestRequestMail, error)
	ReleaseRequestMail(ctx context.Context, guestID string) error
	Approve(ctx context.Context, artifactID, guestID, by string, requestTTL time.Duration) (*model.ShareGuest, error)
	Invite(ctx context.Context, guest *model.ShareGuest) (*model.ShareGuest, string, error)
	Deny(ctx context.Context, artifactID, guestID, by string) error
	Revoke(ctx context.Context, artifactID, guestID, by string) error
	RevokeAll(ctx context.Context, artifactID, by string) error
	ResendTarget(ctx context.Context, artifactID, guestID string) (*model.ShareGuest, error)
	MarkAccessMailed(ctx context.Context, guestID string) error
	SetInviteCode(ctx context.Context, params *InviteCodeParams) (bool, error)
	RedeemInvite(ctx context.Context, params *RedeemInviteParams) (*model.ShareGuest, error)
	List(ctx context.Context, artifactID string) ([]*model.ShareGuestDetail, []*model.ShareGuestBrowser, error)
	FindGrant(ctx context.Context, browserHash, artifactID string, verifiedSince time.Time) (*model.ShareGuest, error)
	LatestBinding(ctx context.Context, browserHash, artifactID string, verifiedSince time.Time) (*model.ShareGuest, error)
	HasAnyGrant(ctx context.Context, browserHash string, verifiedSince time.Time) (bool, error)
	Purge(ctx context.Context, codesOlderThan, guestsOlderThan time.Duration) (codes, guests int64, err error)
}
