package service

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	netmail "net/mail"
	"strings"
	"time"
	"unicode"

	"golang.org/x/net/idna"

	"github.com/kulikov/artifact-share/internal/edge"
	"github.com/kulikov/artifact-share/internal/errs"
	"github.com/kulikov/artifact-share/internal/mail"
	"github.com/kulikov/artifact-share/model"
	shareguests "github.com/kulikov/artifact-share/stores/share-guests"
)

const (
	guestCodeKeyLabel   = "artifact-share-guest-code"
	guestCodeTTL        = 10 * time.Minute
	guestCodeAttempts   = 5
	guestRequestTTL     = 7 * 24 * time.Hour
	guestDenialQuiet    = 30 * 24 * time.Hour
	guestRequestMailCap = 10
	guestInviteTTL      = 7 * 24 * time.Hour
	inviteCodeLength    = 10
	inviteCodeAlphabet  = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	maxEmailLength      = 254
	mailTimeout         = 15 * time.Second
)

var guestCodeLimits = shareguests.Limits{EmailPerMinute: 1, EmailPerDay: 10, ArtifactPerDay: 100, IPPerDay: 30, TotalPerDay: 300}

var inviteCodeFolding = strings.NewReplacer(" ", "", "-", "", "O", "0", "I", "1", "L", "1")

const (
	guestStatePending  = "pending"
	guestStateApproved = "approved"
	guestStateDenied   = "denied"
	guestStateRevoked  = "revoked"
	guestStateExpired  = "expired"
)

const (
	verifyStateGranted = "granted"
	verifyStatePending = "pending"
)

type requestGuestCodeInput struct {
	Token      string `json:"token,omitempty"`
	ArtifactID string `json:"artifactId,omitempty"`
	Email      string `json:"email"`
}

type RequestGuestCodeResult struct {
	CodeID string `json:"codeId"`
}

type verifyGuestCodeInput struct {
	CodeID string `json:"codeId"`
	Code   string `json:"code"`
}

type VerifyGuestCodeResult struct {
	State string `json:"state"`
	URL   string `json:"url,omitempty"`
}

type redeemGuestInviteInput struct {
	ArtifactID string `json:"artifactId"`
	Code       string `json:"code"`
}

type RedeemGuestInviteResult struct {
	URL string `json:"url"`
}

type inviteGuestInput struct {
	ArtifactID string `json:"artifactId"`
	Email      string `json:"email"`
}

type guestRefInput struct {
	ArtifactID string `json:"artifactId"`
	GuestID    string `json:"guestId"`
}

type InviteGuestResult struct {
	Invited  bool `json:"invited"`
	MailSent bool `json:"mailSent"`
}

type GuestMailResult struct {
	MailSent bool `json:"mailSent"`
}

type GuestSourceLink struct {
	ID         string     `json:"id"`
	CreatedBy  *Person    `json:"createdBy,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
	RedeemedAt *time.Time `json:"redeemedAt,omitempty"`
}

type GuestRequestItem struct {
	ID                 string           `json:"id"`
	Email              string           `json:"email"`
	State              string           `json:"state"`
	RequestedAt        *time.Time       `json:"requestedAt,omitempty"`
	RequestedIP        *string          `json:"requestedIp,omitempty"`
	RequestedUserAgent *string          `json:"requestedUserAgent,omitempty"`
	SourceLink         *GuestSourceLink `json:"sourceLink,omitempty"`
}

type GuestBrowserItem struct {
	VerifiedAt time.Time `json:"verifiedAt"`
	IP         *string   `json:"ip,omitempty"`
	UserAgent  *string   `json:"userAgent,omitempty"`
}

type GuestItem struct {
	ID          string              `json:"id"`
	Email       string              `json:"email"`
	InvitedBy   *Person             `json:"invitedBy,omitempty"`
	ApprovedBy  *Person             `json:"approvedBy,omitempty"`
	ApprovedAt  time.Time           `json:"approvedAt"`
	MailNotSent bool                `json:"mailNotSent"`
	Browsers    []*GuestBrowserItem `json:"browsers"`
}

type ListGuestsResult struct {
	Requests []*GuestRequestItem `json:"requests"`
	Guests   []*GuestItem        `json:"guests"`
}

func (s *Service) registerGuestOps() {
	register(s, &OpSpec{
		Name:        "request_guest_code",
		Description: "Email a one-time code that lets this browser ask for access to an artifact",
		Access:      AccessAnonymousOrGuest,
		HumanOnly:   true,
		Mutating:    true,
	}, func(ctx context.Context, oc *OpContext, in requestGuestCodeInput) (any, error) {
		return s.requestGuestCode(ctx, oc, in)
	})

	register(s, &OpSpec{
		Name:        "verify_guest_code",
		Description: "Check an emailed code and bind this browser to the email's guest access",
		Access:      AccessAnonymousOrGuest,
		HumanOnly:   true,
		Mutating:    true,
	}, func(ctx context.Context, oc *OpContext, in verifyGuestCodeInput) (any, error) {
		return s.verifyGuestCode(ctx, oc, in)
	})

	register(s, &OpSpec{
		Name:        "redeem_guest_invite",
		Description: "Check an invite code from an invite mail and bind this browser to that email's guest access",
		Access:      AccessAnonymousOrGuest,
		HumanOnly:   true,
		Mutating:    true,
	}, func(ctx context.Context, oc *OpContext, in redeemGuestInviteInput) (any, error) {
		return s.redeemGuestInvite(ctx, oc, in)
	})

	register(s, &OpSpec{
		Name:        "list_share_guests",
		Description: "List an artifact's pending guest requests and guests by email",
		HumanOnly:   true,
	}, func(ctx context.Context, _ *OpContext, in artifactRefInput) (any, error) {
		if _, err := s.artifacts.GetByID(ctx, in.ArtifactID); err != nil {
			return nil, err
		}

		guests, browsers, err := s.shareGuests.List(ctx, in.ArtifactID)
		if err != nil {
			return nil, err
		}

		byGuest := map[string][]*GuestBrowserItem{}
		for _, b := range browsers {
			byGuest[b.GuestID] = append(byGuest[b.GuestID], &GuestBrowserItem{VerifiedAt: b.VerifiedAt, IP: b.IP, UserAgent: b.UserAgent})
		}

		now := time.Now()
		result := &ListGuestsResult{Requests: []*GuestRequestItem{}, Guests: []*GuestItem{}}
		for _, g := range guests {
			state := guestState(&g.ShareGuest, now)

			if state != guestStateApproved {
				item := &GuestRequestItem{
					ID:                 g.ID,
					Email:              g.Email,
					State:              state,
					RequestedAt:        g.RequestedAt,
					RequestedIP:        g.RequestedIP,
					RequestedUserAgent: g.RequestedUserAgent,
				}
				if g.SourceLinkID != nil && g.SourceLinkCreatedAt != nil {
					item.SourceLink = &GuestSourceLink{
						ID:         *g.SourceLinkID,
						CreatedBy:  personOf(g.SourceLinkByEmail, g.SourceLinkByName),
						CreatedAt:  *g.SourceLinkCreatedAt,
						RedeemedAt: g.SourceLinkRedeemedAt,
					}
				}
				result.Requests = append(result.Requests, item)
				continue
			}

			guestBrowsers := byGuest[g.ID]
			if guestBrowsers == nil {
				guestBrowsers = []*GuestBrowserItem{}
			}
			result.Guests = append(result.Guests, &GuestItem{
				ID:          g.ID,
				Email:       g.Email,
				InvitedBy:   personOf(g.InvitedByEmail, g.InvitedByName),
				ApprovedBy:  personOf(g.ApprovedByEmail, g.ApprovedByName),
				ApprovedAt:  *g.ApprovedAt,
				MailNotSent: g.AccessMailedAt == nil,
				Browsers:    guestBrowsers,
			})
		}

		return result, nil
	})

	register(s, &OpSpec{
		Name:        "invite_guest",
		Description: "Give an email address access to an artifact and mail it the link",
		HumanOnly:   true,
		Mutating:    true,
	}, func(ctx context.Context, oc *OpContext, in inviteGuestInput) (any, error) {
		email, err := s.normalizeGuestEmail(in.Email)
		if err != nil {
			return nil, err
		}

		guest, kind, err := s.shareGuests.Invite(ctx, &model.ShareGuest{
			ID:         newID(),
			ArtifactID: in.ArtifactID,
			Email:      email,
			InvitedBy:  &oc.Principal.User.ID,
		})
		if err != nil {
			return nil, err
		}
		if kind == shareguests.InviteNone {
			return &InviteGuestResult{}, nil
		}

		var inviter *Person
		if kind == shareguests.InviteCreated {
			inviter = &Person{Email: oc.Principal.User.Email, Name: oc.Principal.User.Name}
		}
		return &InviteGuestResult{Invited: true, MailSent: s.mailGuestAccess(ctx, guest, inviter)}, nil
	})

	register(s, &OpSpec{
		Name:        "approve_guest",
		Description: "Allow a pending guest request and mail the guest",
		HumanOnly:   true,
		Mutating:    true,
	}, func(ctx context.Context, oc *OpContext, in guestRefInput) (any, error) {
		guest, err := s.shareGuests.Approve(ctx, in.ArtifactID, in.GuestID, oc.Principal.User.ID, guestRequestTTL)
		if err != nil {
			return nil, err
		}
		return &GuestMailResult{MailSent: s.mailGuestAccess(ctx, guest, nil)}, nil
	})

	register(s, &OpSpec{
		Name:        "resend_guest_mail",
		Description: "Send an approved guest's access mail again after it failed",
		HumanOnly:   true,
		Mutating:    true,
	}, func(ctx context.Context, _ *OpContext, in guestRefInput) (any, error) {
		guest, err := s.shareGuests.ResendTarget(ctx, in.ArtifactID, in.GuestID)
		if err != nil {
			return nil, err
		}

		var inviter *Person
		if guest.InvitedBy != nil {
			user, err := s.userStore.GetByID(ctx, *guest.InvitedBy)
			if err != nil {
				return nil, err
			}
			inviter = &Person{Email: user.Email, Name: user.Name}
		}
		return &GuestMailResult{MailSent: s.mailGuestAccess(ctx, guest, inviter)}, nil
	})

	register(s, &OpSpec{
		Name:        "deny_guest",
		Description: "Deny a pending guest request",
		HumanOnly:   true,
		Mutating:    true,
	}, func(ctx context.Context, oc *OpContext, in guestRefInput) (any, error) {
		if err := s.shareGuests.Deny(ctx, in.ArtifactID, in.GuestID, oc.Principal.User.ID); err != nil {
			return nil, err
		}
		return struct{}{}, nil
	})

	register(s, &OpSpec{
		Name:        "revoke_guest",
		Description: "Revoke a guest's access; every browser of that email loses it on the next request",
		HumanOnly:   true,
		Mutating:    true,
	}, func(ctx context.Context, oc *OpContext, in guestRefInput) (any, error) {
		if err := s.shareGuests.Revoke(ctx, in.ArtifactID, in.GuestID, oc.Principal.User.ID); err != nil {
			return nil, err
		}
		return struct{}{}, nil
	})

	register(s, &OpSpec{
		Name:        "revoke_all_guest_access",
		Description: "Revoke every guest link, guest and pending request of an artifact",
		HumanOnly:   true,
		Mutating:    true,
	}, func(ctx context.Context, oc *OpContext, in artifactRefInput) (any, error) {
		if err := s.shareGuests.RevokeAll(ctx, in.ArtifactID, oc.Principal.User.ID); err != nil {
			return nil, err
		}
		return struct{}{}, nil
	})
}

func (s *Service) requestGuestCode(ctx context.Context, oc *OpContext, in requestGuestCodeInput) (*RequestGuestCodeResult, error) {
	if err := s.guestCaller(oc); err != nil {
		return nil, err
	}
	if (in.Token == "") == (in.ArtifactID == "") {
		return nil, invalidInput("pass exactly one of token and artifactId")
	}

	email, err := s.normalizeGuestEmail(in.Email)
	if err != nil {
		return nil, err
	}

	var (
		artifactID   string
		sourceLinkID *string
	)
	if in.Token != "" {
		link, err := s.shareLinks.GetByTokenHash(ctx, hashToken(in.Token))
		if err != nil && !isNotFound(err) {
			return nil, err
		}
		if err == nil && link.RevokedAt == nil {
			artifactID, sourceLinkID = link.ArtifactID, &link.ID
		}
	} else {
		artifact, err := s.artifacts.GetByID(ctx, in.ArtifactID)
		if err != nil && !isNotFound(err) {
			return nil, err
		}
		if err == nil {
			artifactID = artifact.ID
		}
	}

	if artifactID == "" {
		if err := s.shareGuests.CheckLimits(ctx, email, rateIP(oc.Meta.IP), guestCodeLimits); err != nil {
			return nil, guestLimitError(err)
		}
		return &RequestGuestCodeResult{CodeID: newID()}, nil
	}

	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return nil, errs.WrapInternalServerErrorf(err, "failed to generate a guest code")
	}
	code := fmt.Sprintf("%06d", n.Int64())

	row := &model.ShareGuestCode{
		ID:           newID(),
		ArtifactID:   artifactID,
		Email:        email,
		BrowserHash:  oc.Principal.BrowserHash,
		SourceLinkID: sourceLinkID,
		ExpiresAt:    time.Now().Add(guestCodeTTL),
		IP:           rateIP(oc.Meta.IP),
	}
	row.CodeHash = s.guestCodeHash(row.ID, code)

	err = s.shareGuests.IssueCode(ctx, row, guestCodeLimits)
	if isNotFound(err) {
		return &RequestGuestCodeResult{CodeID: row.ID}, nil
	}
	if err != nil {
		return nil, guestLimitError(err)
	}

	mailCtx, cancel := mailContext(ctx)
	defer cancel()

	msg, err := mail.CodeMail(email, code)
	if err == nil {
		err = s.mailer.Send(mailCtx, msg)
	}
	if err != nil {
		s.log.WarnContext(ctx, "guest code mail failed", "code_id", row.ID, "error", err.Error())

		cleanupCtx, cancelCleanup := mailContext(ctx)
		defer cancelCleanup()
		if err := s.shareGuests.DeleteCode(cleanupCtx, row.ID); err != nil {
			s.log.WarnContext(ctx, "unsent guest code not deleted", "code_id", row.ID, "error", err.Error())
		}
		return nil, errs.NewServiceUnavailableErrorWithCodef(codeMailFailed, "the code could not be sent, try again")
	}

	return &RequestGuestCodeResult{CodeID: row.ID}, nil
}

func (s *Service) verifyGuestCode(ctx context.Context, oc *OpContext, in verifyGuestCodeInput) (*VerifyGuestCodeResult, error) {
	if err := s.guestCaller(oc); err != nil {
		return nil, err
	}

	outcome, err := s.shareGuests.Verify(ctx, &shareguests.VerifyParams{
		CodeID:      in.CodeID,
		CodeHash:    s.guestCodeHash(in.CodeID, strings.TrimSpace(in.Code)),
		BrowserHash: oc.Principal.BrowserHash,
		NewGuestID:  newID(),
		MaxAttempts: guestCodeAttempts,
		RequestTTL:  guestRequestTTL,
		DenialQuiet: guestDenialQuiet,
		IP:          oc.Meta.IP,
		UserAgent:   oc.Meta.UserAgent,
	})
	if err != nil {
		return nil, err
	}

	switch outcome.Result {
	case shareguests.VerifyUnknown, shareguests.VerifyWrong:
		return nil, errs.NewBadRequestErrorWithCodef(codeCodeInvalid, "that code is not right, check the email and try again")
	case shareguests.VerifyDead:
		return nil, errs.NewConflictErrorWithCodef(codeCodeExpired, "this code has expired, request a new one")
	case shareguests.VerifyMuted:
		return &VerifyGuestCodeResult{State: verifyStatePending}, nil
	}

	guest := outcome.Guest
	if guest.ApprovedAt != nil {
		artifact, err := s.artifacts.GetByID(ctx, guest.ArtifactID)
		if err != nil {
			return nil, err
		}
		return &VerifyGuestCodeResult{State: verifyStateGranted, URL: s.artifactURL(artifact.ID, artifact.Title)}, nil
	}

	mailCtx, cancel := mailContext(ctx)
	defer cancel()

	claimed, err := s.shareGuests.ClaimRequestMail(mailCtx, &shareguests.RequestMailParams{
		GuestID:        guest.ID,
		RequestTTL:     guestRequestTTL,
		MailsPerDayCap: guestRequestMailCap,
	})
	if err == nil && claimed != nil {
		err = s.mailAboutArtifact(mailCtx, claimed.ArtifactID, func(title, url string) (*mail.Message, error) {
			return mail.RequestMail(claimed.ToEmail, claimed.GuestEmail, title, url+"/share")
		})
		if err != nil {
			cleanupCtx, cancelCleanup := mailContext(ctx)
			defer cancelCleanup()
			if releaseErr := s.shareGuests.ReleaseRequestMail(cleanupCtx, guest.ID); releaseErr != nil {
				s.log.WarnContext(ctx, "guest request mail claim not released", "guest_id", guest.ID, "error", releaseErr.Error())
			}
		}
	}
	if err != nil {
		s.log.WarnContext(ctx, "guest request mail failed", "guest_id", guest.ID, "error", err.Error())
	}

	return &VerifyGuestCodeResult{State: verifyStatePending}, nil
}

func (s *Service) redeemGuestInvite(ctx context.Context, oc *OpContext, in redeemGuestInviteInput) (*RedeemGuestInviteResult, error) {
	if err := s.guestCaller(oc); err != nil {
		return nil, err
	}

	if ip := rateIP(oc.Meta.IP); ip != nil && !s.inviteRate.Allow(*ip) {
		return nil, errs.NewTooManyRequestErrorWithCodef(codeTooManyRequests, "too many invite codes tried, wait a while and try again")
	}

	invalid := errs.NewBadRequestErrorWithCodef(codeInviteCodeInvalid, "invalid invite code")
	code, ok := normalizeInviteCode(in.Code)
	if !ok || in.ArtifactID == "" {
		return nil, invalid
	}

	guest, err := s.shareGuests.RedeemInvite(ctx, &shareguests.RedeemInviteParams{
		ArtifactID:  in.ArtifactID,
		CodeHash:    func(guestID string) string { return s.inviteCodeHash(guestID, code) },
		BrowserHash: oc.Principal.BrowserHash,
		GrantTTL:    guestGrantTTL,
		IP:          oc.Meta.IP,
		UserAgent:   oc.Meta.UserAgent,
	})
	if err != nil {
		return nil, err
	}
	if guest == nil {
		return nil, invalid
	}

	artifact, err := s.artifacts.GetByID(ctx, guest.ArtifactID)
	if err != nil {
		return nil, err
	}
	return &RedeemGuestInviteResult{URL: s.artifactURL(artifact.ID, artifact.Title)}, nil
}

func (s *Service) guestCaller(oc *OpContext) error {
	if oc.Meta.Origin == "" || oc.Meta.Origin != edge.Origin(s.baseURL) {
		return errs.NewForbiddenErrorf("cross-origin request rejected")
	}
	if oc.Principal.Member() {
		return errs.NewForbiddenErrorWithCodef(codeMemberSession, "signed-in colleagues open the artifact directly; email access is for people outside the team")
	}
	if !oc.Principal.HasBrowser() {
		return errs.NewBadRequestErrorWithCodef(codeBrowserCookieMissing, "browser id cookie missing, reload the page and try again")
	}
	return nil
}

func (s *Service) normalizeGuestEmail(raw string) (string, error) {
	invalid := errs.NewBadRequestErrorWithCodef(codeInvalidEmail, "enter a valid email address")

	email := strings.ToLower(strings.TrimSpace(raw))
	if email == "" || len(email) > maxEmailLength {
		return "", invalid
	}

	addr, err := netmail.ParseAddress(email)
	if err != nil || addr.Name != "" || addr.Address != email {
		return "", invalid
	}

	at := strings.LastIndex(email, "@")
	local, domain := email[:at], email[at+1:]
	for _, r := range local {
		if r > unicode.MaxASCII {
			return "", invalid
		}
	}

	asciiDomain, err := idna.Lookup.ToASCII(domain)
	if err != nil {
		return "", invalid
	}
	email = local + "@" + asciiDomain
	if len(email) > maxEmailLength {
		return "", invalid
	}

	if asciiDomain == s.allowedDomain {
		return "", errs.NewBadRequestErrorWithCodef(codeMemberEmail, "that is a member address; sign in instead")
	}
	return email, nil
}

func (s *Service) guestCodeHash(codeID, code string) string {
	mac := hmac.New(sha256.New, s.guestCodeKey)
	mac.Write([]byte(codeID + "|" + code))
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *Service) inviteCodeHash(guestID, code string) string {
	mac := hmac.New(sha256.New, s.guestCodeKey)
	mac.Write([]byte("invite|" + guestID + "|" + code))
	return hex.EncodeToString(mac.Sum(nil))
}

func newInviteCode() string {
	b := make([]byte, inviteCodeLength)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}

	for i := range b {
		b[i] = inviteCodeAlphabet[b[i]&31]
	}
	return string(b)
}

func normalizeInviteCode(raw string) (string, bool) {
	code := inviteCodeFolding.Replace(strings.ToUpper(strings.TrimSpace(raw)))
	if len(code) != inviteCodeLength || strings.Trim(code, inviteCodeAlphabet) != "" {
		return "", false
	}
	return code, true
}

func (s *Service) mailGuestAccess(ctx context.Context, guest *model.ShareGuest, inviter *Person) bool {
	inviteCode, inviterName := "", ""
	if inviter != nil {
		code := newInviteCode()

		mintCtx, cancelMint := mailContext(ctx)
		defer cancelMint()
		minted, err := s.shareGuests.SetInviteCode(mintCtx, &shareguests.InviteCodeParams{
			ArtifactID: guest.ArtifactID,
			GuestID:    guest.ID,
			CodeHash:   s.inviteCodeHash(guest.ID, code),
			TTL:        guestInviteTTL,
		})
		if err != nil {
			s.log.WarnContext(ctx, "guest invite code not set", "guest_id", guest.ID, "error", err.Error())
			return false
		}

		if minted {
			inviteCode = code[:inviteCodeLength/2] + "-" + code[inviteCodeLength/2:]
			inviterName = inviter.Name
			if inviterName == "" {
				inviterName = "Someone"
			}
		}
	}

	mailCtx, cancel := mailContext(ctx)
	defer cancel()

	err := s.mailAboutArtifact(mailCtx, guest.ArtifactID, func(title, url string) (*mail.Message, error) {
		if inviteCode != "" {
			return mail.InviteMail(guest.Email, inviterName, title, url+"#invite", inviteCode)
		}
		return mail.AccessMail(guest.Email, title, url)
	})
	if err != nil {
		s.log.WarnContext(ctx, "guest access mail failed", "guest_id", guest.ID, "error", err.Error())
		return false
	}

	recordCtx, cancelRecord := mailContext(ctx)
	defer cancelRecord()
	if err := s.shareGuests.MarkAccessMailed(recordCtx, guest.ID); err != nil {
		s.log.WarnContext(ctx, "guest access mail not recorded", "guest_id", guest.ID, "error", err.Error())
	}
	return true
}

func (s *Service) mailAboutArtifact(ctx context.Context, artifactID string, build func(title, url string) (*mail.Message, error)) error {
	artifact, err := s.artifacts.GetByID(ctx, artifactID)
	if err != nil {
		return err
	}

	msg, err := build(artifact.Title, s.artifactURL(artifact.ID, artifact.Title))
	if err != nil {
		return err
	}
	return s.mailer.Send(ctx, msg)
}

func mailContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), mailTimeout)
}

func guestLimitError(err error) error {
	if errors.Is(err, shareguests.ErrTooManyRequests) {
		return errs.NewTooManyRequestErrorWithCodef(codeTooManyRequests, "too many codes requested, wait a minute and try again")
	}
	return err
}

func rateIP(ip *string) *string {
	if ip == nil {
		return nil
	}
	key := edge.RateKey(*ip)
	return &key
}

func guestState(g *model.ShareGuest, now time.Time) string {
	switch {
	case g.RevokedAt != nil:
		return guestStateRevoked
	case g.DeniedAt != nil:
		return guestStateDenied
	case g.ApprovedAt != nil:
		return guestStateApproved
	case g.RequestedAt != nil && !now.Before(g.RequestedAt.Add(guestRequestTTL)):
		return guestStateExpired
	default:
		return guestStatePending
	}
}

func personOf(email, name *string) *Person {
	if email == nil {
		return nil
	}

	p := &Person{Email: *email}
	if name != nil {
		p.Name = *name
	}
	return p
}
