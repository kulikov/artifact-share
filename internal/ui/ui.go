package ui

import (
	"bytes"
	"crypto/sha512"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"html/template"
	"io/fs"
	"log/slog"
	"math"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/kulikov/artifact-share/internal/api"
	"github.com/kulikov/artifact-share/internal/auth"
	"github.com/kulikov/artifact-share/internal/edge"
	"github.com/kulikov/artifact-share/internal/errs"
	"github.com/kulikov/artifact-share/internal/identity"
	"github.com/kulikov/artifact-share/internal/service"
	"github.com/kulikov/artifact-share/model"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed assets
var assetFS embed.FS

const artifactRoute = "/{id:" + model.ArtifactIDPattern + "}"

const pageCSP = "default-src 'self'; script-src 'self'; style-src 'self'; frame-src 'self'; form-action 'self'; frame-ancestors 'none'"

type Handler struct {
	svc        *service.Service
	auth       *auth.Service
	baseOrigin string
	mcpURL     string
	log        *slog.Logger
	pages      map[string]*template.Template
	assets     map[string]asset
}

type asset struct {
	body      []byte
	version   string
	integrity string
}

type view struct {
	Title  string
	Member *service.Person
	Bare   bool
	Data   any
}

type artifactView struct {
	ID             string
	Path           string
	Title          string
	Shown          *service.VersionItem
	CurrentVersion int
	Outdated       bool
	RawURL         string
	Guest          *model.ShareGuest
	ConfirmEmail   bool
	EmailPending   bool
}

type historyView struct {
	Path           string
	Title          string
	CurrentVersion int
	Versions       []*service.VersionItem
	Notice         string
	CanDelete      bool
}

type shareView struct {
	Path       string
	Title      string
	Links      []*service.LinkItem
	Requests   []*service.GuestRequestItem
	Guests     []*service.GuestItem
	CreatedURL string
	Notice     string
}

type homeView struct {
	Artifacts []*recentRow
	Notice    string
}

type recentRow struct {
	Path      string
	Title     string
	Version   int
	UpdatedAt time.Time
	UpdatedBy string
	Role      string
	Action    string
	ActedAt   time.Time
}

type landingView struct {
	ArtifactID string
	SignInURL  string
}

type errorView struct {
	Heading   string
	Message   string
	SignInURL string
}

var historyNotices = map[string]string{
	"reverted":        "Reverted: a new version restores the selected one.",
	"conflict":        "Someone published a newer version meanwhile; the list is refreshed, try again.",
	"version-deleted": "The version was deleted.",
}

var homeNotices = map[string]string{
	"artifact-deleted": "The artifact was deleted.",
}

var shareNotices = map[string]string{
	"guest-invited": "Invitation sent.",
	"already-open":  "That email already has access or a pending request.",
	"mail-not-sent": "Access granted, but the email was not sent.",
	"invalid-email": "Enter a valid email address.",
	"member-email":  "That is a member address: sign in instead.",
	"guest-gone":    "That request or guest was already handled.",
}

func New(svc *service.Service, authSvc *auth.Service, baseURL, memberDomain string, log *slog.Logger) *Handler {
	h := &Handler{
		svc:        svc,
		auth:       authSvc,
		baseOrigin: edge.Origin(baseURL),
		mcpURL:     baseURL + "/mcp",
		log:        log,
		pages:      map[string]*template.Template{},
		assets:     map[string]asset{},
	}

	entries, err := fs.ReadDir(assetFS, "assets")
	if err != nil {
		panic(err)
	}
	for _, e := range entries {
		body, err := fs.ReadFile(assetFS, "assets/"+e.Name())
		if err != nil {
			panic(err)
		}
		sum := sha512.Sum384(body)
		h.assets[e.Name()] = asset{
			body:      body,
			version:   hex.EncodeToString(sum[:8]),
			integrity: "sha384-" + base64.StdEncoding.EncodeToString(sum[:]),
		}
	}

	funcs := template.FuncMap{
		"asset":        func(name string) string { return "/assets/" + name + "?v=" + h.assets[name].version },
		"integrity":    func(name string) string { return h.assets[name].integrity },
		"stamp":        func(t time.Time) string { return t.UTC().Format("2006-01-02 15:04 UTC") },
		"memberDomain": func() string { return memberDomain },
	}
	for _, page := range []string{"home", "artifact", "history", "share", "s", "connect", "error"} {
		h.pages[page] = template.Must(template.New(page).Funcs(funcs).ParseFS(templateFS, "templates/layout.html", "templates/"+page+".html"))
	}

	return h
}

func (h *Handler) Register(r chi.Router) {
	r.Get("/assets/{name}", h.asset)

	r.Group(func(g chi.Router) {
		g.Use(pageHeaders)

		g.Get("/", h.index)
		g.Get("/connect", h.connect)
		g.With(h.auth.EnsureBrowserCookie).Get("/s", h.guestLanding)

		g.With(h.auth.EnsureBrowserCookie).Get(artifactRoute, h.artifact)
		g.With(h.auth.EnsureBrowserCookie).Get(artifactRoute+"/{slug}", h.artifact)
		g.Get(artifactRoute+"/{slug}/history", h.history)
		g.Get(artifactRoute+"/{slug}/share", h.share)

		g.With(h.sameOrigin).Post(artifactRoute+"/{slug}/share/links", h.createLink)
		g.With(h.sameOrigin).Post(artifactRoute+"/{slug}/share/links/{linkId}/revoke", h.revokeLink)
		g.With(h.sameOrigin).Post(artifactRoute+"/{slug}/share/guests", h.inviteGuest)
		g.With(h.sameOrigin).Post(artifactRoute+"/{slug}/share/guests/revoke-all", h.revokeAllGuests)
		g.With(h.sameOrigin).Post(artifactRoute+"/{slug}/share/guests/{guestId}/approve", h.guestDecision("approve_guest"))
		g.With(h.sameOrigin).Post(artifactRoute+"/{slug}/share/guests/{guestId}/deny", h.guestDecision("deny_guest"))
		g.With(h.sameOrigin).Post(artifactRoute+"/{slug}/share/guests/{guestId}/revoke", h.guestDecision("revoke_guest"))
		g.With(h.sameOrigin).Post(artifactRoute+"/{slug}/share/guests/{guestId}/resend", h.guestDecision("resend_guest_mail"))
		g.With(h.sameOrigin).Post(artifactRoute+"/{slug}/revert", h.revert)
		g.With(h.sameOrigin).Post(artifactRoute+"/{slug}/versions/{version}/delete", h.deleteVersion)
		g.With(h.sameOrigin).Post(artifactRoute+"/{slug}/delete", h.deleteArtifact)

		g.NotFound(func(w http.ResponseWriter, r *http.Request) {
			h.render(w, http.StatusNotFound, "error", h.base(r, "Not found", notFoundView(r)))
		})
	})
}

func (h *Handler) index(w http.ResponseWriter, r *http.Request) {
	p := h.principal(r)

	res, err := h.exec(r, p, "list_recent_artifacts", map[string]any{})
	if err != nil {
		h.fail(w, r, err)
		return
	}

	items := res.(*service.ListRecentResult).Artifacts
	rows := make([]*recentRow, 0, len(items))
	for _, a := range items {
		row := &recentRow{
			Path:      service.ArtifactPath(a.ID, a.Title),
			Title:     a.Title,
			Version:   a.CurrentVersion,
			UpdatedAt: a.UpdatedAt,
			UpdatedBy: a.UpdatedBy.Name,
		}

		switch {
		case a.IsAuthor:
			row.Role = "author"
		case a.PublishedAt != nil:
			row.Role = "editor"
		}

		if a.PublishedAt != nil && (a.OpenedAt == nil || a.PublishedAt.After(*a.OpenedAt)) {
			row.Action, row.ActedAt = "Published", *a.PublishedAt
		} else {
			row.Action, row.ActedAt = "Opened", *a.OpenedAt
		}

		rows = append(rows, row)
	}

	h.render(w, http.StatusOK, "home", &view{Title: "My artifacts", Member: member(p), Data: &homeView{
		Artifacts: rows,
		Notice:    homeNotices[r.URL.Query().Get("notice")],
	}})
}

func (h *Handler) artifact(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	p := h.principal(r)

	if !p.Member() {
		res, err := h.exec(r, p, "guest_view", map[string]any{"artifactId": id})
		if status := errorStatus(err); status == http.StatusUnauthorized || status == http.StatusNotFound {
			if auth.HasMemberHint(r) {
				http.Redirect(w, r, signInURL(r), http.StatusFound)
				return
			}

			w.Header().Set("Cache-Control", "private, no-store")
			h.render(w, http.StatusOK, "s", &view{Title: "Shared document", Data: &landingView{ArtifactID: id, SignInURL: signInURL(r)}})
			return
		}
		if err != nil {
			h.fail(w, r, err)
			return
		}

		guest := res.(*service.GuestViewResult)
		canonical := service.ArtifactPath(guest.ID, guest.Title)
		if canonicalRedirect(w, r, canonical) {
			return
		}

		annotator, pending, err := h.svc.GuestAnnotator(r.Context(), p, guest.ID)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		if annotator == nil && !pending && r.URL.Query().Get("confirm") == "email" {
			w.Header().Set("Cache-Control", "private, no-store")
			h.render(w, http.StatusOK, "s", &view{Title: "Shared document", Data: &landingView{ArtifactID: guest.ID, SignInURL: signInURL(r)}})
			return
		}

		h.svc.RecordPageView(r.Context(), p, guest.ID, guest.Version)
		h.render(w, http.StatusOK, "artifact", &view{Title: guest.Title, Bare: true, Data: &artifactView{
			ID: guest.ID, Path: canonical, Title: guest.Title, CurrentVersion: guest.Version, RawURL: guest.RawURL,
			Guest: annotator, ConfirmEmail: annotator == nil && !pending, EmailPending: pending,
		}})
		return
	}

	res, err := h.exec(r, p, "list_versions", map[string]any{"id": id, "limit": math.MaxInt32})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	versions := res.(*service.ListVersionsResult).Versions
	current := versions[0]

	canonical := service.ArtifactPath(id, current.Title)
	if canonicalRedirect(w, r, canonical) {
		return
	}

	shown := current
	if raw := r.URL.Query().Get("version"); raw != "" {
		shown = nil
		for _, v := range versions {
			if strconv.Itoa(v.Version) == raw {
				shown = v
			}
		}
		if shown == nil {
			h.render(w, http.StatusNotFound, "error", h.base(r, "Not found", notFoundView(r)))
			return
		}
	}

	h.svc.RecordPageView(r.Context(), p, id, shown.Version)
	h.render(w, http.StatusOK, "artifact", &view{Title: shown.Title, Member: member(p), Bare: true, Data: &artifactView{
		ID:             id,
		Path:           canonical,
		Title:          shown.Title,
		Shown:          shown,
		CurrentVersion: current.Version,
		Outdated:       shown.Version != current.Version,
		RawURL:         "/raw/" + id + "/" + strconv.Itoa(shown.Version),
	}})
}

func (h *Handler) history(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	p := h.principal(r)

	res, err := h.exec(r, p, "list_versions", map[string]any{"id": id, "limit": math.MaxInt32})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	versions := res.(*service.ListVersionsResult).Versions
	current := versions[0]

	canonical := service.ArtifactPath(id, current.Title)
	if canonicalRedirect(w, r, canonical+"/history") {
		return
	}

	canDelete, err := h.svc.IsAuthor(r.Context(), p, id)
	if err != nil {
		h.fail(w, r, err)
		return
	}

	h.render(w, http.StatusOK, "history", &view{Title: "History", Member: member(p), Data: &historyView{
		Path:           canonical,
		Title:          current.Title,
		CurrentVersion: current.Version,
		Versions:       versions,
		Notice:         historyNotices[r.URL.Query().Get("notice")],
		CanDelete:      canDelete,
	}})
}

func (h *Handler) revert(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	toVersion, _ := strconv.Atoi(r.PostFormValue("toVersion"))
	baseVersion, _ := strconv.Atoi(r.PostFormValue("baseVersion"))

	res, err := h.exec(r, h.principal(r), "revert_artifact", map[string]any{"id": id, "toVersion": toVersion, "baseVersion": baseVersion})
	if err == nil {
		http.Redirect(w, r, res.(*service.PublishResult).URL+"/history?notice=reverted", http.StatusSeeOther)
		return
	}
	if general := errs.ToGeneralError(err); general == nil || general.ErrorCode() != "version-conflict" {
		h.fail(w, r, err)
		return
	}

	canonical, err := h.artifactPath(r, id)
	if err != nil {
		h.fail(w, r, err)
		return
	}

	http.Redirect(w, r, canonical+"/history?notice=conflict", http.StatusSeeOther)
}

func (h *Handler) deleteVersion(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	version, _ := strconv.Atoi(chi.URLParam(r, "version"))

	if _, err := h.exec(r, h.principal(r), "delete_version", map[string]any{"id": id, "version": version}); err != nil {
		h.fail(w, r, err)
		return
	}

	canonical, err := h.artifactPath(r, id)
	if err != nil {
		h.fail(w, r, err)
		return
	}

	http.Redirect(w, r, canonical+"/history?notice=version-deleted", http.StatusSeeOther)
}

func (h *Handler) deleteArtifact(w http.ResponseWriter, r *http.Request) {
	if _, err := h.exec(r, h.principal(r), "delete_artifact", map[string]any{"id": chi.URLParam(r, "id")}); err != nil {
		h.fail(w, r, err)
		return
	}

	http.Redirect(w, r, "/?notice=artifact-deleted", http.StatusSeeOther)
}

func (h *Handler) share(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	p := h.principal(r)

	versions, err := h.exec(r, p, "list_versions", map[string]any{"id": id, "limit": 1})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	links, err := h.exec(r, p, "list_share_links", map[string]any{"artifactId": id})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	guests, err := h.exec(r, p, "list_share_guests", map[string]any{"artifactId": id})
	if err != nil {
		h.fail(w, r, err)
		return
	}

	title := versions.(*service.ListVersionsResult).Versions[0].Title
	canonical := service.ArtifactPath(id, title)
	if canonicalRedirect(w, r, canonical+"/share") {
		return
	}

	created, _ := h.auth.TakeFlash(w, r, canonical+"/share")

	listed := guests.(*service.ListGuestsResult)
	h.render(w, http.StatusOK, "share", &view{Title: "Share", Member: member(p), Data: &shareView{
		Path:       canonical,
		Title:      title,
		Links:      links.(*service.ListLinksResult).Links,
		Requests:   listed.Requests,
		Guests:     listed.Guests,
		CreatedURL: created,
		Notice:     shareNotices[r.URL.Query().Get("notice")],
	}})
}

func (h *Handler) createLink(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	res, err := h.exec(r, h.principal(r), "create_share_link", map[string]any{"artifactId": id})
	if err != nil {
		h.fail(w, r, err)
		return
	}

	canonical, err := h.artifactPath(r, id)
	if err != nil {
		h.fail(w, r, err)
		return
	}

	h.auth.SetFlash(w, canonical+"/share", res.(*service.CreateLinkResult).Link.URL)
	http.Redirect(w, r, canonical+"/share", http.StatusSeeOther)
}

func (h *Handler) revokeLink(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	if _, err := h.exec(r, h.principal(r), "revoke_share_link", map[string]any{"artifactId": id, "linkId": chi.URLParam(r, "linkId")}); err != nil {
		h.fail(w, r, err)
		return
	}

	canonical, err := h.artifactPath(r, id)
	if err != nil {
		h.fail(w, r, err)
		return
	}

	http.Redirect(w, r, canonical+"/share", http.StatusSeeOther)
}

func (h *Handler) inviteGuest(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	res, err := h.exec(r, h.principal(r), "invite_guest", map[string]any{"artifactId": id, "email": r.PostFormValue("email")})
	if general := errs.ToGeneralError(err); general != nil && (general.ErrorCode() == "invalid-email" || general.ErrorCode() == "member-email") {
		h.backToShare(w, r, id, general.ErrorCode())
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}

	invited := res.(*service.InviteGuestResult)
	switch {
	case !invited.Invited:
		h.backToShare(w, r, id, "already-open")
	case !invited.MailSent:
		h.backToShare(w, r, id, "mail-not-sent")
	default:
		h.backToShare(w, r, id, "guest-invited")
	}
}

func (h *Handler) guestDecision(op string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")

		res, err := h.exec(r, h.principal(r), op, map[string]any{"artifactId": id, "guestId": chi.URLParam(r, "guestId")})
		if errorStatus(err) == http.StatusNotFound {
			h.backToShare(w, r, id, "guest-gone")
			return
		}
		if err != nil {
			h.fail(w, r, err)
			return
		}

		if mailed, ok := res.(*service.GuestMailResult); ok && !mailed.MailSent {
			h.backToShare(w, r, id, "mail-not-sent")
			return
		}
		h.backToShare(w, r, id, "")
	}
}

func (h *Handler) revokeAllGuests(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	if _, err := h.exec(r, h.principal(r), "revoke_all_guest_access", map[string]any{"artifactId": id}); err != nil {
		h.fail(w, r, err)
		return
	}

	h.backToShare(w, r, id, "")
}

func (h *Handler) backToShare(w http.ResponseWriter, r *http.Request, id, notice string) {
	canonical, err := h.artifactPath(r, id)
	if err != nil {
		h.fail(w, r, err)
		return
	}

	target := canonical + "/share"
	if notice != "" {
		target += "?notice=" + notice
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (h *Handler) guestLanding(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	h.render(w, http.StatusOK, "s", &view{Title: "Shared document", Member: member(h.principal(r)), Data: &landingView{SignInURL: "/auth/google?return=%2Fconnect"}})
}

func (h *Handler) connect(w http.ResponseWriter, r *http.Request) {
	h.render(w, http.StatusOK, "connect", &view{
		Title:  "Connect Claude",
		Member: member(h.principal(r)),
		Data:   map[string]string{"MCPURL": h.mcpURL},
	})
}

func (h *Handler) asset(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	a, ok := h.assets[name]
	if !ok {
		http.NotFound(w, r)
		return
	}

	v := r.URL.Query().Get("v")
	if v != "" && v != a.version {
		w.Header().Set("Cache-Control", "no-store")
		http.NotFound(w, r)
		return
	}

	w.Header().Set("Content-Type", mime.TypeByExtension(path.Ext(name)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if v == a.version {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=300")
	}
	_, _ = w.Write(a.body)
}

func (h *Handler) principal(r *http.Request) *identity.Principal {
	return api.CookiePrincipal(r, h.auth, h.svc)
}

func (h *Handler) artifactPath(r *http.Request, id string) (string, error) {
	res, err := h.exec(r, h.principal(r), "list_versions", map[string]any{"id": id, "limit": 1})
	if err != nil {
		return "", err
	}
	return service.ArtifactPath(id, res.(*service.ListVersionsResult).Versions[0].Title), nil
}

func (h *Handler) exec(r *http.Request, p *identity.Principal, op string, in any) (any, error) {
	raw, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	return h.svc.Execute(r.Context(), op, p, api.BuildMeta(r), raw)
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	status := http.StatusInternalServerError
	message := "Something went wrong."
	if general := errs.ToGeneralError(err); general != nil {
		status = general.StatusCode()
		if status < http.StatusInternalServerError {
			message = general.Msg()
		}
	}

	switch {
	case status == http.StatusUnauthorized && r.Method == http.MethodGet:
		http.Redirect(w, r, signInURL(r), http.StatusFound)
	case status == http.StatusUnauthorized || status == http.StatusNotFound:
		h.render(w, http.StatusNotFound, "error", h.base(r, "Not found", notFoundView(r)))
	default:
		if status >= http.StatusInternalServerError {
			h.log.Error("ui request failed", "path", r.URL.Path, "error", err.Error())
		}
		h.render(w, status, "error", h.base(r, "Error", &errorView{Heading: "Something went wrong", Message: message}))
	}
}

func (h *Handler) base(r *http.Request, title string, data any) *view {
	return &view{Title: title, Member: member(h.principal(r)), Data: data}
}

func (h *Handler) render(w http.ResponseWriter, status int, page string, v *view) {
	var buf bytes.Buffer
	if err := h.pages[page].ExecuteTemplate(&buf, "layout", v); err != nil {
		h.log.Error("template render failed", "page", page, "error", err.Error())
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

func (h *Handler) sameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != h.baseOrigin {
			http.Error(w, "cross-origin request rejected", http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		next.ServeHTTP(w, r)
	})
}

func pageHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", pageCSP)
		h.Set("Integrity-Policy", "blocked-destinations=(script)")
		h.Set("Cache-Control", "no-store")
		h.Set("X-Robots-Tag", "noindex, nofollow")
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Strict-Transport-Security", "max-age=63072000; includeSubDomains")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
		next.ServeHTTP(w, r)
	})
}

func member(p *identity.Principal) *service.Person {
	if !p.Member() {
		return nil
	}
	return &service.Person{Email: p.User.Email, Name: p.User.Name}
}

func notFoundView(r *http.Request) *errorView {
	return &errorView{
		Heading:   "Not found",
		Message:   "This page does not exist or is not shared with you.",
		SignInURL: signInURL(r),
	}
}

func signInURL(r *http.Request) string {
	return "/auth/google?return=" + url.QueryEscape(r.URL.RequestURI())
}

func errorStatus(err error) int {
	if general := errs.ToGeneralError(err); general != nil {
		return general.StatusCode()
	}
	return 0
}

func canonicalRedirect(w http.ResponseWriter, r *http.Request, want string) bool {
	if r.URL.Path == want {
		return false
	}

	target := want
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	http.Redirect(w, r, target, http.StatusMovedPermanently)
	return true
}
