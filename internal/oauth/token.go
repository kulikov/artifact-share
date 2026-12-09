package oauth

import (
	"errors"
	"net/http"

	"github.com/kulikov/artifact-share/internal/service"
)

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope,omitempty"`
}

func (h *Handler) handleToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeTokenError(w, http.StatusBadRequest, "invalid_request")
		return
	}

	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		h.handleAuthCodeGrant(w, r)
	case "refresh_token":
		h.handleRefreshGrant(w, r)
	default:
		writeTokenError(w, http.StatusBadRequest, "unsupported_grant_type")
	}
}

func (h *Handler) handleAuthCodeGrant(w http.ResponseWriter, r *http.Request) {
	in := service.ExchangeInput{
		Code:         r.PostForm.Get("code"),
		RedirectURI:  r.PostForm.Get("redirect_uri"),
		ClientID:     r.PostForm.Get("client_id"),
		CodeVerifier: r.PostForm.Get("code_verifier"),
	}
	if in.Code == "" || in.RedirectURI == "" || in.ClientID == "" || in.CodeVerifier == "" {
		writeTokenError(w, http.StatusBadRequest, "invalid_request")
		return
	}

	result, err := h.svc.ExchangeAuthCode(r.Context(), in)
	if errors.Is(err, service.ErrOAuthInvalidGrant) {
		writeTokenError(w, http.StatusBadRequest, "invalid_grant")
		return
	}
	if err != nil {
		h.log.Error("oauth token exchange failed", "error", err.Error())
		writeTokenError(w, http.StatusInternalServerError, "server_error")
		return
	}

	writeTokenResult(w, result)
}

func (h *Handler) handleRefreshGrant(w http.ResponseWriter, r *http.Request) {
	in := service.RefreshInput{
		RefreshToken: r.PostForm.Get("refresh_token"),
		ClientID:     r.PostForm.Get("client_id"),
	}
	if in.RefreshToken == "" || in.ClientID == "" {
		writeTokenError(w, http.StatusBadRequest, "invalid_request")
		return
	}

	result, err := h.svc.RefreshOAuthToken(r.Context(), in)
	if errors.Is(err, service.ErrOAuthInvalidGrant) {
		writeTokenError(w, http.StatusBadRequest, "invalid_grant")
		return
	}
	if err != nil {
		h.log.Error("oauth token refresh failed", "error", err.Error())
		writeTokenError(w, http.StatusInternalServerError, "server_error")
		return
	}

	writeTokenResult(w, result)
}

func writeTokenResult(w http.ResponseWriter, result *service.TokenResult) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, http.StatusOK, tokenResponse{
		AccessToken:  result.AccessToken,
		TokenType:    "Bearer",
		ExpiresIn:    result.ExpiresIn,
		RefreshToken: result.RefreshToken,
		Scope:        result.Scope,
	})
}

func writeTokenError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, status, map[string]string{"error": code})
}
