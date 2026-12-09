package auth

import (
	"context"
	"html/template"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"

	"github.com/kulikov/artifact-share/internal/config"
)

type exchanger interface {
	Exchange(ctx context.Context, code string, opts ...oauth2.AuthCodeOption) (*oauth2.Token, error)
}

type idToken interface {
	Claims(v any) error
}

type tokenVerifier interface {
	Verify(ctx context.Context, rawIDToken string) (idToken, error)
}

type Service struct {
	cfg          *config.Config
	log          *slog.Logger
	oauth        *oauth2.Config
	exchanger    exchanger
	verifier     tokenVerifier
	httpClient   *http.Client
	loginHook    func(ctx context.Context, email, name, picture string) error
	devLoginTmpl *template.Template
}

func (s *Service) SetLoginHook(hook func(ctx context.Context, email, name, picture string) error) {
	s.loginHook = hook
}

func (s *Service) SessionEmail(r *http.Request) (string, bool) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return "", false
	}

	claims, ok := s.decodeSession(c.Value)
	if !ok {
		return "", false
	}
	return claims.Email, true
}

func New(cfg *config.Config, log *slog.Logger) (*Service, error) {
	oauthCfg := &oauth2.Config{
		ClientID:     cfg.Google.ClientID,
		ClientSecret: cfg.Google.ClientSecret,
		Endpoint:     google.Endpoint,
		RedirectURL:  cfg.BaseURL + "/auth/google/callback",
		Scopes:       []string{"openid", "email", "profile"},
	}

	httpClient := &http.Client{Timeout: 30 * time.Second}

	return &Service{
		cfg:          cfg,
		log:          log,
		oauth:        oauthCfg,
		exchanger:    oauthCfg,
		verifier:     &googleVerifier{clientID: cfg.Google.ClientID, client: httpClient},
		httpClient:   httpClient,
		devLoginTmpl: template.Must(template.New("dev-login").Parse(devLoginHTML)),
	}, nil
}

func (s *Service) googleCtx(ctx context.Context) context.Context {
	return context.WithValue(ctx, oauth2.HTTPClient, s.httpClient)
}

type googleVerifier struct {
	clientID string
	client   *http.Client
	mu       sync.Mutex
	verifier *oidc.IDTokenVerifier
}

func (g *googleVerifier) Verify(ctx context.Context, rawIDToken string) (idToken, error) {
	ctx = oidc.ClientContext(ctx, g.client)

	g.mu.Lock()
	if g.verifier == nil {
		provider, err := oidc.NewProvider(ctx, "https://accounts.google.com")
		if err != nil {
			g.mu.Unlock()
			return nil, err
		}
		g.verifier = provider.Verifier(&oidc.Config{ClientID: g.clientID})
	}
	verifier := g.verifier
	g.mu.Unlock()

	return verifier.Verify(ctx, rawIDToken)
}
