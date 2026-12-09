package service

import (
	"context"
	"strconv"
	"time"

	"github.com/kulikov/artifact-share/internal/edge"
	"github.com/kulikov/artifact-share/internal/errs"
	"github.com/kulikov/artifact-share/internal/identity"
	"github.com/kulikov/artifact-share/model"
	sharelinks "github.com/kulikov/artifact-share/stores/share-links"
)

const (
	linkRedeemTTL = 7 * 24 * time.Hour
	guestGrantTTL = 30 * 24 * time.Hour
)

const (
	linkStateActive   = "active"
	linkStateRedeemed = "redeemed"
	linkStateExpired  = "expired"
	linkStateRevoked  = "revoked"
)

type artifactRefInput struct {
	ArtifactID string `json:"artifactId"`
}

type CreatedLink struct {
	ID        string    `json:"id"`
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type CreateLinkResult struct {
	Link *CreatedLink `json:"link"`
}

type LinkItem struct {
	ID                string     `json:"id"`
	State             string     `json:"state"`
	CreatedBy         Person     `json:"createdBy"`
	CreatedAt         time.Time  `json:"createdAt"`
	ExpiresAt         time.Time  `json:"expiresAt"`
	RedeemedAt        *time.Time `json:"redeemedAt,omitempty"`
	RedeemedIP        *string    `json:"redeemedIp,omitempty"`
	RedeemedUserAgent *string    `json:"redeemedUserAgent,omitempty"`
	RevokedAt         *time.Time `json:"revokedAt,omitempty"`
}

type ListLinksResult struct {
	Links []*LinkItem `json:"links"`
}

type revokeLinkInput struct {
	ArtifactID string `json:"artifactId"`
	LinkID     string `json:"linkId"`
}

type redeemInput struct {
	Token string `json:"token"`
}

type RedeemResult struct {
	ArtifactID string `json:"artifactId"`
	URL        string `json:"url"`
}

type GuestViewResult struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Version int    `json:"version"`
	RawURL  string `json:"rawUrl"`
}

func (s *Service) registerShareOps() {
	register(s, &OpSpec{
		Name:        "create_share_link",
		Description: "Create a one-time guest link to an artifact; the URL is returned only once",
		HumanOnly:   true,
		Mutating:    true,
	}, func(ctx context.Context, oc *OpContext, in artifactRefInput) (any, error) {
		if _, err := s.artifacts.GetByID(ctx, in.ArtifactID); err != nil {
			return nil, err
		}

		token := randomSecret()
		link, err := s.shareLinks.Create(ctx, &model.ShareLink{
			ID:         newID(),
			ArtifactID: in.ArtifactID,
			TokenHash:  hashToken(token),
			CreatedBy:  oc.Principal.User.ID,
			ExpiresAt:  time.Now().Add(linkRedeemTTL),
		})
		if err != nil {
			return nil, err
		}

		return &CreateLinkResult{Link: &CreatedLink{ID: link.ID, URL: s.baseURL + "/s#" + token, ExpiresAt: link.ExpiresAt}}, nil
	})

	register(s, &OpSpec{
		Name:        "list_share_links",
		Description: "List an artifact's guest links with their state and redemption details",
		HumanOnly:   true,
	}, func(ctx context.Context, _ *OpContext, in artifactRefInput) (any, error) {
		if _, err := s.artifacts.GetByID(ctx, in.ArtifactID); err != nil {
			return nil, err
		}

		rows, err := s.shareLinks.ListByArtifact(ctx, in.ArtifactID)
		if err != nil {
			return nil, err
		}

		now := time.Now()
		items := make([]*LinkItem, 0, len(rows))
		for _, r := range rows {
			items = append(items, &LinkItem{
				ID:                r.ID,
				State:             linkState(&r.ShareLink, now),
				CreatedBy:         Person{Email: r.CreatedByEmail, Name: r.CreatedByName},
				CreatedAt:         r.CreatedAt,
				ExpiresAt:         r.ExpiresAt,
				RedeemedAt:        r.RedeemedAt,
				RedeemedIP:        r.RedeemedIP,
				RedeemedUserAgent: r.RedeemedUserAgent,
				RevokedAt:         r.RevokedAt,
			})
		}
		return &ListLinksResult{Links: items}, nil
	})

	register(s, &OpSpec{
		Name:        "revoke_share_link",
		Description: "Revoke a guest link; a guest who already opened it loses access on the next request",
		HumanOnly:   true,
		Mutating:    true,
	}, func(ctx context.Context, _ *OpContext, in revokeLinkInput) (any, error) {
		if _, err := s.shareLinks.Revoke(ctx, in.ArtifactID, in.LinkID); err != nil {
			return nil, err
		}
		return struct{}{}, nil
	})

	register(s, &OpSpec{
		Name:        "redeem_share_link",
		Description: "Bind a one-time guest link to this browser",
		Access:      AccessAnonymousOrGuest,
		HumanOnly:   true,
		Mutating:    true,
	}, func(ctx context.Context, oc *OpContext, in redeemInput) (any, error) {
		return s.redeem(ctx, oc, in.Token)
	})

	register(s, &OpSpec{
		Name:        "guest_view",
		Description: "The current version of an artifact shared with this browser",
		Access:      AccessGuest,
		HumanOnly:   true,
	}, func(ctx context.Context, oc *OpContext, in artifactRefInput) (any, error) {
		if _, err := s.requireGrant(ctx, oc.Principal.BrowserHash, in.ArtifactID); err != nil {
			return nil, err
		}

		artifact, err := s.artifacts.GetByID(ctx, in.ArtifactID)
		if err != nil {
			return nil, err
		}

		return &GuestViewResult{
			ID:      artifact.ID,
			Title:   artifact.Title,
			Version: artifact.CurrentVersion,
			RawURL:  "/raw/" + artifact.ID + "/" + strconv.Itoa(artifact.CurrentVersion),
		}, nil
	})
}

func (s *Service) redeem(ctx context.Context, oc *OpContext, token string) (*RedeemResult, error) {
	if oc.Meta.Origin == "" || oc.Meta.Origin != edge.Origin(s.baseURL) {
		return nil, errs.NewForbiddenErrorf("cross-origin request rejected")
	}
	if token == "" {
		return nil, errs.NewNotFoundErrorWithCodef(codeLinkNotFound, "link not found")
	}

	tokenHash := hashToken(token)
	link, err := s.shareLinks.GetByTokenHash(ctx, tokenHash)
	if isNotFound(err) {
		return nil, errs.NewNotFoundErrorWithCodef(codeLinkNotFound, "link not found")
	}
	if err != nil {
		return nil, err
	}

	p := oc.Principal
	if p.Member() {
		result, err := s.redeemResult(ctx, link.ArtifactID)
		if err != nil {
			return nil, err
		}
		return nil, withDetails(
			errs.NewForbiddenErrorWithCodef(codeMemberSession, "signed-in colleagues open the artifact directly; guest links are for people outside the team"),
			result)
	}
	if !p.HasBrowser() {
		return nil, errs.NewBadRequestErrorWithCodef(codeBrowserCookieMissing, "browser id cookie missing, reload the page and try again")
	}

	if link.RedeemedAt == nil {
		redeemed, err := s.shareLinks.Redeem(ctx, sharelinks.RedeemParams{
			TokenHash:   tokenHash,
			BrowserHash: p.BrowserHash,
			IP:          oc.Meta.IP,
			UserAgent:   oc.Meta.UserAgent,
		})
		if err == nil {
			return s.redeemResult(ctx, redeemed.ArtifactID)
		}
		if !isNotFound(err) {
			return nil, err
		}

		if link, err = s.shareLinks.GetByTokenHash(ctx, tokenHash); err != nil {
			return nil, err
		}
	}

	return s.reopen(ctx, link, p)
}

func (s *Service) reopen(ctx context.Context, link *model.ShareLink, p *identity.Principal) (*RedeemResult, error) {
	sameBrowser := link.RedeemedBrowserHash != nil && *link.RedeemedBrowserHash == p.BrowserHash

	switch {
	case link.RevokedAt != nil:
		return nil, errs.NewConflictErrorWithCodef(codeLinkRevoked, "this link was revoked, ask the sender for a new one")
	case link.RedeemedAt != nil && !sameBrowser:
		return nil, errs.NewConflictErrorWithCodef(codeLinkUsed, "this link has already been used, ask the sender for a new one")
	case link.RedeemedAt != nil && time.Since(*link.RedeemedAt) < guestGrantTTL:
		return s.redeemResult(ctx, link.ArtifactID)
	default:
		return nil, errs.NewConflictErrorWithCodef(codeLinkExpired, "this link has expired, ask the sender for a new one")
	}
}

func (s *Service) redeemResult(ctx context.Context, artifactID string) (*RedeemResult, error) {
	artifact, err := s.artifacts.GetByID(ctx, artifactID)
	if err != nil {
		return nil, err
	}
	return &RedeemResult{ArtifactID: artifact.ID, URL: s.artifactURL(artifact.ID, artifact.Title)}, nil
}

type guestGrant struct {
	shareLinkID  *string
	shareGuestID *string
}

func (s *Service) requireGrant(ctx context.Context, browserHash, artifactID string) (*guestGrant, error) {
	since := time.Now().Add(-guestGrantTTL)

	link, err := s.shareLinks.FindGrant(ctx, browserHash, artifactID, since)
	if err != nil {
		return nil, err
	}
	if link != nil {
		return &guestGrant{shareLinkID: &link.ID}, nil
	}

	guest, err := s.shareGuests.FindGrant(ctx, browserHash, artifactID, since)
	if err != nil {
		return nil, err
	}
	if guest != nil {
		return &guestGrant{shareGuestID: &guest.ID}, nil
	}

	return nil, errs.NewNotFoundErrorf("not found")
}

func (s *Service) GuestAnnotator(ctx context.Context, p *identity.Principal, artifactID string) (annotator *model.ShareGuest, pending bool, err error) {
	if p.Member() || !p.HasBrowser() {
		return nil, false, nil
	}

	guest, err := s.shareGuests.LatestBinding(ctx, p.BrowserHash, artifactID, time.Now().Add(-guestGrantTTL))
	if err != nil || guest == nil {
		return nil, false, err
	}

	switch guestState(guest, time.Now()) {
	case guestStateApproved:
		return guest, false, nil
	case guestStatePending:
		return nil, true, nil
	default:
		return nil, false, nil
	}
}

func (s *Service) RawContent(ctx context.Context, p *identity.Principal, id string, version int) (content string, annotate bool, err error) {
	shown := &version
	switch {
	case p.Member():
		annotate = true
	case p.HasBrowser():
		if _, err := s.requireGrant(ctx, p.BrowserHash, id); err != nil {
			return "", false, err
		}
		guest, _, err := s.GuestAnnotator(ctx, p, id)
		if err != nil {
			return "", false, err
		}
		annotate = guest != nil
		shown = nil
	default:
		return "", false, errs.NewNotFoundErrorf("not found")
	}

	v, err := s.artifacts.GetVersion(ctx, id, shown)
	if err != nil {
		return "", false, err
	}
	return v.Content, annotate, nil
}

func linkState(l *model.ShareLink, now time.Time) string {
	switch {
	case l.RevokedAt != nil:
		return linkStateRevoked
	case l.RedeemedAt != nil && now.Before(l.RedeemedAt.Add(guestGrantTTL)):
		return linkStateRedeemed
	case l.RedeemedAt != nil || !now.Before(l.ExpiresAt):
		return linkStateExpired
	default:
		return linkStateActive
	}
}
