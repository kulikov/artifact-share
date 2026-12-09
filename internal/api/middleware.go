package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5/middleware"

	"github.com/kulikov/artifact-share/internal/auth"
	"github.com/kulikov/artifact-share/internal/edge"
	"github.com/kulikov/artifact-share/internal/errs"
	"github.com/kulikov/artifact-share/internal/identity"
	"github.com/kulikov/artifact-share/internal/service"
)

type metaKey struct{}

func withMeta(ctx context.Context, meta service.RequestMeta) context.Context {
	return context.WithValue(ctx, metaKey{}, meta)
}

func metaFrom(ctx context.Context) service.RequestMeta {
	meta, _ := ctx.Value(metaKey{}).(service.RequestMeta)
	return meta
}

func BuildMeta(r *http.Request) service.RequestMeta {
	meta := service.RequestMeta{Origin: r.Header.Get("Origin"), GuestID: r.Header.Get("X-Artifact-Share-Guest")}

	if ip := r.RemoteAddr; ip != "" {
		meta.IP = &ip
	}
	if ua := r.UserAgent(); ua != "" {
		meta.UserAgent = &ua
	}
	if reqID := middleware.GetReqID(r.Context()); reqID != "" {
		meta.RequestID = &reqID
	}

	return meta
}

func (d *Deps) authenticateBrowser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := identity.WithPrincipal(r.Context(), CookiePrincipal(r, d.Sessions, d.Svc))
		ctx = withMeta(ctx, BuildMeta(r))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (d *Deps) authenticateBearer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bearer, ok := bearerToken(r)
		if !ok {
			writeError(w, errs.NewUnauthorizedErrorf("authentication required"))
			return
		}

		p, err := d.Svc.AuthenticateToken(r.Context(), bearer, identity.ViaMCP)
		if err != nil {
			writeError(w, err)
			return
		}

		ctx := identity.WithPrincipal(r.Context(), p)
		ctx = withMeta(ctx, BuildMeta(r))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func CookiePrincipal(r *http.Request, sessions SessionSource, svc *service.Service) *identity.Principal {
	p := &identity.Principal{Via: identity.ViaUI}

	if email, ok := sessions.SessionEmail(r); ok {
		if member, err := svc.SessionPrincipal(r.Context(), email); err == nil {
			p = member
		}
	}

	if browserID, ok := auth.BrowserID(r); ok {
		p.BrowserHash = service.HashBrowserID(browserID)
	}

	return p
}

func bearerToken(r *http.Request) (string, bool) {
	return strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
}

func principalKey(r *http.Request) string {
	p, ok := identity.FromContext(r.Context())
	switch {
	case !ok:
		return ""
	case p.TokenID != nil:
		return "token:" + *p.TokenID
	case p.User != nil:
		return "user:" + p.User.ID
	case p.BrowserHash != "":
		return "browser:" + p.BrowserHash
	default:
		return ""
	}
}

func ipKey(r *http.Request) string {
	return "ip:" + r.RemoteAddr
}

func csrf(baseURL string) func(http.Handler) http.Handler {
	baseOrigin := edge.Origin(baseURL)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, ok := identity.FromContext(r.Context())
			if !ok || !p.Interactive() || isSafeMethod(r.Method) {
				next.ServeHTTP(w, r)
				return
			}

			if r.Header.Get("Origin") != baseOrigin {
				writeError(w, errs.NewForbiddenErrorf("cross-origin request rejected"))
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

func isSafeMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}
