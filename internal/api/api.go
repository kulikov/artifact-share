package api

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/kulikov/artifact-share/internal/edge"
	"github.com/kulikov/artifact-share/internal/errs"
	"github.com/kulikov/artifact-share/internal/identity"
	"github.com/kulikov/artifact-share/internal/service"
)

const (
	maxBodyBytes    = 48 << 20
	maxOpsBodyBytes = 1 << 20
)

type SessionSource interface {
	SessionEmail(r *http.Request) (string, bool)
}

type Deps struct {
	Svc              *service.Service
	Sessions         SessionSource
	Log              *slog.Logger
	BaseURL          string
	IPLimiter        *edge.Limiter
	PrincipalLimiter *edge.Limiter
	MCPIPLimiter     *edge.Limiter
}

func (d *Deps) Router() http.Handler {
	r := chi.NewRouter()

	r.Group(func(g chi.Router) {
		g.Use(edge.Limit(d.IPLimiter, edge.IPKey))
		g.Use(d.authenticateBrowser)
		g.Use(edge.Limit(d.PrincipalLimiter, principalKey))
		g.Use(csrf(d.BaseURL))

		g.Post("/ops/{name}", d.handleOp)
	})

	return r
}

func (d *Deps) handleOp(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")

	body, err := io.ReadAll(io.LimitReader(r.Body, maxOpsBodyBytes+1))
	if err != nil {
		writeError(w, errs.WrapInternalServerErrorf(err, "failed to read request body"))
		return
	}
	if len(body) > maxOpsBodyBytes {
		writeError(w, errs.FromCode(http.StatusRequestEntityTooLarge, "request body too large", "content-too-large"))
		return
	}

	p, _ := identity.FromContext(r.Context())

	result, err := d.Svc.Execute(r.Context(), name, p, metaFrom(r.Context()), body)
	if err != nil {
		writeError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"result": result})
}

type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
}

func errorPayload(err error) (int, *errorBody) {
	status := http.StatusInternalServerError
	body := &errorBody{Code: "internal-server-error", Message: "internal error"}

	if general := errs.ToGeneralError(err); general != nil {
		status = general.StatusCode()
		if general.ErrorCode() != "" {
			body.Code = general.ErrorCode()
		} else {
			body.Code = statusCodeSlug(status)
		}
		if status < http.StatusInternalServerError {
			body.Message = general.Msg()
		}
	}

	var detailed *service.DetailedError
	if status < http.StatusInternalServerError && errors.As(err, &detailed) {
		body.Details = detailed.Details
	}

	return status, body
}

func writeError(w http.ResponseWriter, err error) {
	status, body := errorPayload(err)
	writeJSON(w, status, map[string]any{"error": body})
}

func statusCodeSlug(status int) string {
	text := strings.ToLower(http.StatusText(status))
	if text == "" {
		return "error"
	}
	return strings.ReplaceAll(text, " ", "-")
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(payload)
}
