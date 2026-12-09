package oauth

import (
	"encoding/json"
	"html/template"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/kulikov/artifact-share/internal/auth"
	"github.com/kulikov/artifact-share/internal/edge"
	"github.com/kulikov/artifact-share/internal/service"
)

type Handler struct {
	svc          *service.Service
	auth         *auth.Service
	baseURL      string
	mcpResource  string
	registerRate *edge.Limiter
	log          *slog.Logger
	consentTmpl  *template.Template
}

func New(svc *service.Service, authSvc *auth.Service, baseURL string, registerRate *edge.Limiter, log *slog.Logger) *Handler {
	return &Handler{
		svc:          svc,
		auth:         authSvc,
		baseURL:      baseURL,
		mcpResource:  baseURL + "/mcp",
		registerRate: registerRate,
		log:          log,
		consentTmpl:  template.Must(template.New("consent").Parse(consentHTML)),
	}
}

func (h *Handler) validResource(resource string) bool {
	if resource == "" {
		return true
	}
	trimmed := strings.TrimRight(resource, "/")
	return trimmed == h.baseURL || trimmed == h.mcpResource
}

func (h *Handler) Routes() chi.Router {
	r := chi.NewRouter()
	r.With(edge.Limit(h.registerRate, registerIPKey)).Post("/register", h.handleRegister)
	r.Get("/authorize", h.handleAuthorize)
	r.Post("/authorize", h.handleConsent)
	r.Post("/token", h.handleToken)
	return r
}

func registerIPKey(r *http.Request) string {
	return "oauth-register:" + edge.RateKey(r.RemoteAddr)
}

type protectedResourceMetadata struct {
	Resource               string   `json:"resource"`
	AuthorizationServers   []string `json:"authorization_servers"`
	BearerMethodsSupported []string `json:"bearer_methods_supported"`
}

type authServerMetadata struct {
	Issuer                            string   `json:"issuer"`
	AuthorizationEndpoint             string   `json:"authorization_endpoint"`
	TokenEndpoint                     string   `json:"token_endpoint"`
	RegistrationEndpoint              string   `json:"registration_endpoint"`
	ResponseTypesSupported            []string `json:"response_types_supported"`
	GrantTypesSupported               []string `json:"grant_types_supported"`
	CodeChallengeMethodsSupported     []string `json:"code_challenge_methods_supported"`
	TokenEndpointAuthMethodsSupported []string `json:"token_endpoint_auth_methods_supported"`
	ScopesSupported                   []string `json:"scopes_supported"`
}

func (h *Handler) ProtectedResourceMetadata(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, protectedResourceMetadata{
		Resource:               h.mcpResource,
		AuthorizationServers:   []string{h.baseURL},
		BearerMethodsSupported: []string{"header"},
	})
}

func (h *Handler) AuthServerMetadata(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, authServerMetadata{
		Issuer:                            h.baseURL,
		AuthorizationEndpoint:             h.baseURL + "/oauth/authorize",
		TokenEndpoint:                     h.baseURL + "/oauth/token",
		RegistrationEndpoint:              h.baseURL + "/oauth/register",
		ResponseTypesSupported:            []string{"code"},
		GrantTypesSupported:               []string{"authorization_code", "refresh_token"},
		CodeChallengeMethodsSupported:     []string{"S256"},
		TokenEndpointAuthMethodsSupported: []string{"none"},
		ScopesSupported:                   []string{"mcp"},
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeJSONError(w http.ResponseWriter, status int, code, description string) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, status, map[string]string{"error": code, "error_description": description})
}

func (h *Handler) renderError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(message))
}
