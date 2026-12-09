package oauth

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kulikov/artifact-share/internal/edge"
	"github.com/kulikov/artifact-share/model"
)

const consentTTL = 10 * time.Minute

type consentView struct {
	ClientLabel         string
	EmailLocal          string
	EmailDomain         string
	ClientID            string
	RedirectURI         string
	CodeChallenge       string
	CodeChallengeMethod string
	State               string
	Scope               string
	Resource            string
	Nonce               string
}

func (h *Handler) handleAuthorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	clientID := q.Get("client_id")
	redirectURI := q.Get("redirect_uri")

	client, ok := h.lookupClient(r.Context(), clientID)
	if !ok || !clientAllowsRedirect(client, redirectURI) {
		h.renderError(w, http.StatusBadRequest, "unknown client_id or redirect_uri")
		return
	}

	state := q.Get("state")
	if q.Get("response_type") != "code" {
		h.redirectToClient(w, r, redirectURI, "error", "unsupported_response_type", state)
		return
	}
	if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" {
		h.redirectToClient(w, r, redirectURI, "error", "invalid_request", state)
		return
	}
	if !h.validResource(q.Get("resource")) {
		h.redirectToClient(w, r, redirectURI, "error", "invalid_target", state)
		return
	}

	email, ok := h.auth.SessionEmail(r)
	if !ok {
		h.auth.StartLoginWithReturn(w, r, r.URL.RequestURI())
		return
	}

	emailLocal, emailDomain, _ := strings.Cut(email, "@")

	h.renderConsent(w, &consentView{
		ClientLabel:         clientLabel(redirectURI),
		EmailLocal:          emailLocal,
		EmailDomain:         emailDomain,
		ClientID:            clientID,
		RedirectURI:         redirectURI,
		CodeChallenge:       q.Get("code_challenge"),
		CodeChallengeMethod: q.Get("code_challenge_method"),
		State:               state,
		Scope:               q.Get("scope"),
		Resource:            q.Get("resource"),
		Nonce:               h.auth.SignConsent(email, clientID, consentTTL),
	})
}

func (h *Handler) handleConsent(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != edge.Origin(h.baseURL) {
		h.renderError(w, http.StatusForbidden, "cross-origin request rejected")
		return
	}

	if err := r.ParseForm(); err != nil {
		h.renderError(w, http.StatusBadRequest, "invalid form")
		return
	}

	clientID := r.PostForm.Get("client_id")
	redirectURI := r.PostForm.Get("redirect_uri")
	state := r.PostForm.Get("state")

	email, ok := h.auth.SessionEmail(r)
	if !ok {
		h.renderError(w, http.StatusUnauthorized, "session required")
		return
	}

	if !h.auth.VerifyConsent(r.PostForm.Get("consent"), email, clientID) {
		h.renderError(w, http.StatusForbidden, "invalid or expired consent")
		return
	}

	client, ok := h.lookupClient(r.Context(), clientID)
	if !ok || !clientAllowsRedirect(client, redirectURI) {
		h.renderError(w, http.StatusBadRequest, "unknown client_id or redirect_uri")
		return
	}

	if !h.validResource(r.PostForm.Get("resource")) {
		h.redirectToClient(w, r, redirectURI, "error", "invalid_target", state)
		return
	}
	codeChallenge := r.PostForm.Get("code_challenge")
	if r.PostForm.Get("code_challenge_method") != "S256" || codeChallenge == "" {
		h.redirectToClient(w, r, redirectURI, "error", "invalid_request", state)
		return
	}

	if r.PostForm.Get("action") != "allow" {
		h.redirectToClient(w, r, redirectURI, "error", "access_denied", state)
		return
	}

	principal, err := h.svc.SessionPrincipal(r.Context(), email)
	if err != nil {
		h.renderError(w, http.StatusForbidden, "user not permitted")
		return
	}

	var scope *string
	if raw := r.PostForm.Get("scope"); raw != "" {
		scope = &raw
	}

	code, err := h.svc.CreateAuthCode(r.Context(), clientID, principal.User.ID, redirectURI, codeChallenge, scope)
	if err != nil {
		h.log.Error("failed to create oauth code", "error", err.Error())
		h.renderError(w, http.StatusInternalServerError, "internal error")
		return
	}

	h.redirectToClient(w, r, redirectURI, "code", code, state)
}

func (h *Handler) renderConsent(w http.ResponseWriter, view *consentView) {
	formAction := "'self'"
	if origin := redirectOrigin(view.RedirectURI); origin != "" {
		formAction += " " + origin
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src 'self'; form-action "+formAction+"; frame-ancestors 'none'")

	if err := h.consentTmpl.Execute(w, view); err != nil {
		h.log.Error("failed to render consent page", "error", err.Error())
	}
}

func clientLabel(redirectURI string) string {
	if claudeRedirectURIs[redirectURI] {
		return "Claude (claude.ai)"
	}
	return "Claude Code or another app on this computer"
}

func redirectOrigin(redirectURI string) string {
	u, err := url.Parse(redirectURI)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func (h *Handler) redirectToClient(w http.ResponseWriter, r *http.Request, redirectURI, key, value, state string) {
	u, err := url.Parse(redirectURI)
	if err != nil {
		h.renderError(w, http.StatusBadRequest, "invalid redirect_uri")
		return
	}

	q := u.Query()
	q.Set(key, value)
	if state != "" {
		q.Set("state", state)
	}
	u.RawQuery = q.Encode()

	http.Redirect(w, r, u.String(), http.StatusFound)
}

func (h *Handler) lookupClient(ctx context.Context, clientID string) (*model.OAuthClient, bool) {
	if clientID == "" {
		return nil, false
	}

	client, err := h.svc.GetOAuthClient(ctx, clientID)
	if err != nil {
		return nil, false
	}
	return client, true
}

func clientAllowsRedirect(client *model.OAuthClient, redirectURI string) bool {
	if redirectURI == "" {
		return false
	}
	for _, uri := range client.RedirectUris {
		if uri == redirectURI {
			return true
		}
	}
	return false
}

const consentHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Authorize Artifact Share</title>
<link rel="icon" type="image/svg+xml" href="/assets/favicon.svg">
<style>
:root { color-scheme: light dark; --bg: #f4f4f7; --card: #ffffff; --line: #e6e6ec; --ink: #17171c; --muted: rgba(23, 23, 28, 0.58); --accent: #4359f5; --glow-blue: rgba(79, 107, 255, 0.13); --glow-orange: rgba(255, 138, 76, 0.12); --shadow: 0 1px 2px rgba(20, 20, 40, 0.04), 0 12px 32px -18px rgba(20, 20, 40, 0.18); }
@media (prefers-color-scheme: dark) {
  :root { --bg: #0c0d13; --card: #15161e; --line: #262835; --ink: #f0f1f6; --muted: rgba(240, 241, 246, 0.6); --accent: #7d8cff; --glow-blue: rgba(79, 107, 255, 0.16); --glow-orange: rgba(255, 120, 60, 0.1); --shadow: 0 1px 2px rgba(0, 0, 0, 0.3), 0 12px 32px -18px rgba(0, 0, 0, 0.6); }
}
* { box-sizing: border-box; }
body { font-family: system-ui, -apple-system, "Segoe UI", Roboto, sans-serif; font-size: 15px; color: var(--ink); display: flex; min-height: 100vh; margin: 0; align-items: center; justify-content: center; padding: 1.5rem; background: radial-gradient(60rem 26rem at 6% -6rem, var(--glow-blue), transparent 70%), radial-gradient(52rem 24rem at 96% -6rem, var(--glow-orange), transparent 70%), var(--bg); }
.card { background: var(--card); border: 1px solid var(--line); border-radius: 12px; box-shadow: var(--shadow); padding: 2rem; max-width: 26rem; width: 100%; }
.eyebrow { display: flex; align-items: center; gap: 0.45rem; font-size: 0.72rem; font-weight: 650; letter-spacing: 0.08em; text-transform: uppercase; color: var(--muted); margin-bottom: 0.5rem; }
.eyebrow::before { content: ""; width: 0.7rem; height: 0.7rem; border-radius: 50%; background: linear-gradient(135deg, #4f6bff, #ff8a4c); }
h1 { font-size: 1.4rem; font-weight: 700; letter-spacing: -0.02em; margin: 0 0 1.1rem; }
p { line-height: 1.55; font-size: 0.9rem; color: var(--muted); margin: 0 0 0.9rem; }
strong { font-weight: 600; color: var(--ink); }
.dest { word-break: break-all; font-weight: 400; }
.actions { display: flex; gap: 0.5rem; margin-top: 1.5rem; }
button { flex: 1; padding: 0.55rem 0.9rem; border-radius: 7px; border: 1px solid transparent; font: inherit; font-size: 0.875rem; font-weight: 550; cursor: pointer; transition: border-color 0.15s, filter 0.15s; }
.allow { background: var(--accent); color: #fff; }
.allow:hover { filter: brightness(1.08); }
.deny { background: var(--card); color: var(--ink); border-color: var(--line); }
.deny:hover { border-color: color-mix(in srgb, var(--ink) 28%, transparent); }
</style>
</head>
<body>
<div class="card">
<div class="eyebrow">Artifact Share</div>
<h1>Authorize access</h1>
<p><strong>{{.ClientLabel}}</strong> is requesting access to Artifact Share on behalf of <strong>{{.EmailLocal}}</strong><strong>@</strong><strong>{{.EmailDomain}}</strong>.</p>
<p>Continue only if you just clicked Connect in your own Claude.</p>
<p>The authorization code will be sent to:<br><strong class="dest">{{.RedirectURI}}</strong></p>
<form method="post" action="/oauth/authorize">
<input type="hidden" name="client_id" value="{{.ClientID}}">
<input type="hidden" name="redirect_uri" value="{{.RedirectURI}}">
<input type="hidden" name="code_challenge" value="{{.CodeChallenge}}">
<input type="hidden" name="code_challenge_method" value="{{.CodeChallengeMethod}}">
<input type="hidden" name="state" value="{{.State}}">
<input type="hidden" name="scope" value="{{.Scope}}">
<input type="hidden" name="resource" value="{{.Resource}}">
<input type="hidden" name="consent" value="{{.Nonce}}">
<div class="actions">
<button class="allow" type="submit" name="action" value="allow">Allow</button>
<button class="deny" type="submit" name="action" value="deny">Deny</button>
</div>
</form>
</div>
</body>
</html>`
