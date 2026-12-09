package auth

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"
	"golang.org/x/oauth2"

	"github.com/kulikov/artifact-share/internal/edge"
	"github.com/kulikov/artifact-share/model"
)

var artifactReturnRe = regexp.MustCompile(`^/` + model.ArtifactIDPattern + `([/?]|$)`)

func (s *Service) Routes() chi.Router {
	r := chi.NewRouter()
	r.Get("/google", s.handleGoogleLogin)
	r.Get("/google/callback", s.handleGoogleCallback)
	if s.cfg.Auth.DevLogin {
		r.Post("/google/dev", s.handleDevLogin)
	}
	r.Post("/logout", s.handleLogout)
	return r
}

func (s *Service) StartLoginWithReturn(w http.ResponseWriter, r *http.Request, returnPath string) {
	http.Redirect(w, r, "/auth/google?return="+url.QueryEscape(returnPath), http.StatusFound)
}

func isSafeReturnPath(p string) bool {
	if p == "/connect" || p == "/oauth/authorize" || strings.HasPrefix(p, "/oauth/authorize?") {
		return true
	}
	if !artifactReturnRe.MatchString(p) || strings.ContainsFunc(p, func(c rune) bool { return c == '\\' || c < 0x20 || c == 0x7f }) {
		return false
	}

	route, _, _ := strings.Cut(p, "?")
	for segment := range strings.SplitSeq(route, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

func (s *Service) handleGoogleLogin(w http.ResponseWriter, r *http.Request) {
	if returnPath := r.URL.Query().Get("return"); isSafeReturnPath(returnPath) {
		s.setCookie(w, returnCookie, s.encodeValue(typReturn, returnPath), int(stateTTL.Seconds()))
	} else {
		s.deleteCookie(w, returnCookie)
	}

	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	state := hex.EncodeToString(b)

	s.setCookie(w, stateCookie, s.encodeValue(typState, state), int(stateTTL.Seconds()))

	if s.cfg.Auth.DevLogin {
		s.renderDevLogin(w, state)
		return
	}

	opts := []oauth2.AuthCodeOption{oauth2.SetAuthURLParam("prompt", "select_account")}
	if s.cfg.Google.AllowedDomain != "" {
		opts = append(opts, oauth2.SetAuthURLParam("hd", s.cfg.Google.AllowedDomain))
	}
	http.Redirect(w, r, s.oauth.AuthCodeURL(state, opts...), http.StatusFound)
}

func (s *Service) handleGoogleCallback(w http.ResponseWriter, r *http.Request) {
	code := r.URL.Query().Get("code")
	state := r.URL.Query().Get("state")

	cookieState, ok := s.stateFromCookie(r)
	if code == "" || state == "" || !ok || state != cookieState {
		http.Error(w, "Invalid OAuth state", http.StatusForbidden)
		return
	}
	s.deleteCookie(w, stateCookie)

	token, err := s.exchanger.Exchange(s.googleCtx(r.Context()), code)
	if err != nil {
		s.log.Error("code exchange failed", "error", err.Error())
		http.Error(w, "Failed to authenticate with Google", http.StatusBadRequest)
		return
	}
	rawID, _ := token.Extra("id_token").(string)
	if rawID == "" {
		http.Error(w, "Failed to authenticate with Google", http.StatusBadRequest)
		return
	}

	verified, err := s.verifier.Verify(r.Context(), rawID)
	if err != nil {
		http.Error(w, "Invalid identity token", http.StatusForbidden)
		return
	}

	var claims struct {
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		HD            string `json:"hd"`
		Name          string `json:"name"`
		Picture       string `json:"picture"`
	}
	if err := verified.Claims(&claims); err != nil {
		http.Error(w, "Invalid identity token", http.StatusForbidden)
		return
	}

	if !claims.EmailVerified {
		http.Error(w, "Email not verified", http.StatusForbidden)
		return
	}
	if claims.HD != s.cfg.Google.AllowedDomain || !s.allowedEmail(claims.Email) {
		s.log.Warn("login rejected: foreign domain", "email", claims.Email, "hd", claims.HD)
		http.Error(w, "Access restricted to organization members", http.StatusForbidden)
		return
	}

	s.completeLogin(w, r, claims.Email, claims.Name, claims.Picture)
}

func (s *Service) handleDevLogin(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}

	cookieState, ok := s.stateFromCookie(r)
	if !ok || r.PostForm.Get("state") != cookieState {
		http.Error(w, "Invalid login state", http.StatusForbidden)
		return
	}
	s.deleteCookie(w, stateCookie)

	email := strings.ToLower(strings.TrimSpace(r.PostForm.Get("email")))
	if !s.allowedEmail(email) {
		http.Error(w, "Access restricted to organization members", http.StatusForbidden)
		return
	}

	s.completeLogin(w, r, email, strings.TrimSpace(r.PostForm.Get("name")), "")
}

func (s *Service) allowedEmail(email string) bool {
	local, ok := strings.CutSuffix(email, "@"+s.cfg.Google.AllowedDomain)
	return ok && local != "" && !strings.Contains(local, "@")
}

func (s *Service) completeLogin(w http.ResponseWriter, r *http.Request, email, name, picture string) {
	if name == "" {
		name = email
	}

	if s.loginHook != nil {
		if err := s.loginHook(r.Context(), email, name, picture); err != nil {
			s.log.Warn("login rejected by hook", "email", email, "error", err.Error())
			http.Error(w, "Access disabled", http.StatusForbidden)
			return
		}
	}

	if err := s.setNewBrowserCookie(w); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	ttl := s.cfg.Session.TTL
	s.setCookie(w, sessionCookie, s.encodeSession(email, name, ttl), int(ttl.Seconds()))
	s.setCookie(w, memberHintCookie, "1", memberHintMaxAge)
	s.log.Info("login", "email", email)

	http.Redirect(w, r, s.returnPathOrDefault(w, r), http.StatusFound)
}

func (s *Service) returnPathOrDefault(w http.ResponseWriter, r *http.Request) string {
	c, err := r.Cookie(returnCookie)
	if err != nil {
		return "/"
	}
	s.deleteCookie(w, returnCookie)

	path, ok := s.decodeValue(c.Value, typReturn)
	if !ok || !isSafeReturnPath(path) {
		return "/"
	}
	return path
}

func (s *Service) handleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != edge.Origin(s.cfg.BaseURL) {
		http.Error(w, "cross-origin request rejected", http.StatusForbidden)
		return
	}

	s.deleteCookie(w, sessionCookie)
	s.deleteCookie(w, returnCookie)
	s.deleteCookie(w, memberHintCookie)
	if err := s.setNewBrowserCookie(w); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/", http.StatusFound)
}

func (s *Service) stateFromCookie(r *http.Request) (string, bool) {
	c, err := r.Cookie(stateCookie)
	if err != nil {
		return "", false
	}
	return s.decodeValue(c.Value, typState)
}

func (s *Service) renderDevLogin(w http.ResponseWriter, state string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'")

	view := struct{ State, Domain string }{State: state, Domain: s.cfg.Google.AllowedDomain}
	if err := s.devLoginTmpl.Execute(w, view); err != nil {
		s.log.Error("failed to render dev login page", "error", err.Error())
	}
}

const devLoginHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Artifact Share — local login</title>
<style>
body { font-family: system-ui, -apple-system, "Segoe UI", sans-serif; display: flex; min-height: 100vh; margin: 0; align-items: center; justify-content: center; background: #f6f6f7; color: #1b1b1f; }
form { background: #fff; border: 1px solid #e3e3e8; border-radius: 10px; padding: 1.5rem; width: 22rem; display: grid; gap: 0.75rem; }
h1 { font-size: 1.1rem; margin: 0; }
p { margin: 0; color: #6b6b76; font-size: 0.85rem; }
label { display: grid; gap: 0.25rem; font-size: 0.85rem; }
input { padding: 0.5rem; border: 1px solid #d0d0d8; border-radius: 6px; font: inherit; }
button { padding: 0.55rem; border: 0; border-radius: 6px; background: #1b1b1f; color: #fff; font: inherit; cursor: pointer; }
</style>
</head>
<body>
<form method="post" action="/auth/google/dev">
<h1>Local login</h1>
<p>Development only — no Google round trip.</p>
<input type="hidden" name="state" value="{{.State}}">
<label>Email<input type="email" name="email" required placeholder="you@{{.Domain}}"></label>
<label>Name<input type="text" name="name" placeholder="Your Name"></label>
<button type="submit">Sign in</button>
</form>
</body>
</html>`
