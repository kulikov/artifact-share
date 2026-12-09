package service

import (
	"crypto/rand"
	"encoding/base32"
	"log/slog"
	"strings"

	"github.com/kulikov/artifact-share/internal/edge"
	"github.com/kulikov/artifact-share/internal/mail"
	"github.com/kulikov/artifact-share/internal/sqldb"
	agenttokens "github.com/kulikov/artifact-share/stores/agent-tokens"
	"github.com/kulikov/artifact-share/stores/annotations"
	"github.com/kulikov/artifact-share/stores/artifacts"
	oauthclients "github.com/kulikov/artifact-share/stores/oauth-clients"
	oauthcodes "github.com/kulikov/artifact-share/stores/oauth-codes"
	oauthrefreshtokens "github.com/kulikov/artifact-share/stores/oauth-refresh-tokens"
	shareguests "github.com/kulikov/artifact-share/stores/share-guests"
	sharelinks "github.com/kulikov/artifact-share/stores/share-links"
	"github.com/kulikov/artifact-share/stores/users"
)

type Stores struct {
	Users              users.Store
	AgentTokens        agenttokens.Store
	OAuthClients       oauthclients.Store
	OAuthCodes         oauthcodes.Store
	OAuthRefreshTokens oauthrefreshtokens.Store
	Artifacts          artifacts.Store
	ShareLinks         sharelinks.Store
	ShareGuests        shareguests.Store
	Annotations        annotations.Store
}

type Service struct {
	conn               sqldb.DB
	log                *slog.Logger
	baseURL            string
	allowedDomain      string
	downloadKey        []byte
	guestCodeKey       []byte
	inviteRate         *edge.Limiter
	mailer             mail.Sender
	userStore          users.Store
	tokenStore         agenttokens.Store
	oauthClients       oauthclients.Store
	oauthCodes         oauthcodes.Store
	oauthRefreshTokens oauthrefreshtokens.Store
	artifacts          artifacts.Store
	shareLinks         sharelinks.Store
	shareGuests        shareguests.Store
	annotations        annotations.Store
	ops                map[string]*Operation
	opOrder            []string
}

func New(conn sqldb.DB, st *Stores, mailer mail.Sender, inviteRate *edge.Limiter, baseURL, allowedDomain, sessionKey string, log *slog.Logger) *Service {
	s := &Service{
		conn:               conn,
		log:                log,
		baseURL:            baseURL,
		allowedDomain:      allowedDomain,
		downloadKey:        derivedKey(sessionKey, downloadKeyLabel),
		guestCodeKey:       derivedKey(sessionKey, guestCodeKeyLabel),
		inviteRate:         inviteRate,
		mailer:             mailer,
		userStore:          st.Users,
		tokenStore:         st.AgentTokens,
		oauthClients:       st.OAuthClients,
		oauthCodes:         st.OAuthCodes,
		oauthRefreshTokens: st.OAuthRefreshTokens,
		artifacts:          st.Artifacts,
		shareLinks:         st.ShareLinks,
		shareGuests:        st.ShareGuests,
		annotations:        st.Annotations,
		ops:                map[string]*Operation{},
	}

	s.registerArtifactOps()
	s.registerShareOps()
	s.registerGuestOps()
	s.registerAnnotationOps()

	return s
}

func (s *Service) artifactURL(id, title string) string {
	return s.baseURL + ArtifactPath(id, title)
}

func newID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return strings.ToLower(base32.StdEncoding.EncodeToString(b))[:12]
}
