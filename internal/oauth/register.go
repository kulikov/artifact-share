package oauth

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
)

const maxRegisterBodyBytes = 16 << 10

var claudeRedirectURIs = map[string]bool{
	"https://claude.ai/api/mcp/auth_callback":  true,
	"https://claude.com/api/mcp/auth_callback": true,
}

type registerRequest struct {
	ClientName   string   `json:"client_name"`
	RedirectURIs []string `json:"redirect_uris"`
}

type registerResponse struct {
	ClientID                string   `json:"client_id"`
	ClientIDIssuedAt        int64    `json:"client_id_issued_at"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	RedirectURIs            []string `json:"redirect_uris"`
	ClientName              string   `json:"client_name"`
}

func (h *Handler) handleRegister(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxRegisterBodyBytes+1))
	if err != nil || int64(len(body)) > maxRegisterBodyBytes {
		writeJSONError(w, http.StatusBadRequest, "invalid_client_metadata", "request body unreadable or too large")
		return
	}

	var req registerRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_client_metadata", "request body is not valid json")
		return
	}

	if len(req.RedirectURIs) == 0 {
		writeJSONError(w, http.StatusBadRequest, "invalid_redirect_uri", "at least one redirect_uri is required")
		return
	}
	for _, uri := range req.RedirectURIs {
		if !validRedirectURI(uri) {
			writeJSONError(w, http.StatusBadRequest, "invalid_redirect_uri", "redirect_uri must be the claude.ai or claude.com MCP callback, or http on localhost / 127.0.0.1")
			return
		}
	}

	name := req.ClientName
	if name == "" {
		name = "mcp-client"
	}

	client, err := h.svc.RegisterOAuthClient(r.Context(), name, req.RedirectURIs)
	if err != nil {
		h.log.Error("oauth client registration failed", "error", err.Error())
		h.renderError(w, http.StatusInternalServerError, "internal error")
		return
	}

	writeJSON(w, http.StatusCreated, registerResponse{
		ClientID:                client.ID,
		ClientIDIssuedAt:        client.CreatedAt.Unix(),
		TokenEndpointAuthMethod: "none",
		RedirectURIs:            client.RedirectUris,
		ClientName:              client.Name,
	})
}

func validRedirectURI(raw string) bool {
	if claudeRedirectURIs[raw] {
		return true
	}

	u, err := url.Parse(raw)
	if err != nil || u.Fragment != "" || u.User != nil {
		return false
	}
	return u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1")
}
