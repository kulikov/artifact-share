package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/kulikov/artifact-share/internal/api"
	"github.com/kulikov/artifact-share/internal/auth"
	"github.com/kulikov/artifact-share/internal/config"
	"github.com/kulikov/artifact-share/internal/edge"
	"github.com/kulikov/artifact-share/internal/mail"
	"github.com/kulikov/artifact-share/internal/maintenance"
	"github.com/kulikov/artifact-share/internal/oauth"
	"github.com/kulikov/artifact-share/internal/service"
	"github.com/kulikov/artifact-share/internal/sqldb"
	"github.com/kulikov/artifact-share/internal/ui"
	postgresql "github.com/kulikov/artifact-share/migrations/postgres"
	agenttokenssql "github.com/kulikov/artifact-share/stores/agent-tokens/sql"
	annotationssql "github.com/kulikov/artifact-share/stores/annotations/sql"
	artifactssql "github.com/kulikov/artifact-share/stores/artifacts/sql"
	oauthclientssql "github.com/kulikov/artifact-share/stores/oauth-clients/sql"
	oauthcodessql "github.com/kulikov/artifact-share/stores/oauth-codes/sql"
	oauthrefreshtokenssql "github.com/kulikov/artifact-share/stores/oauth-refresh-tokens/sql"
	shareguestssql "github.com/kulikov/artifact-share/stores/share-guests/sql"
	sharelinkssql "github.com/kulikov/artifact-share/stores/share-links/sql"
	userssql "github.com/kulikov/artifact-share/stores/users/sql"
)

func main() {
	os.Exit(run())
}

func run() int {
	setupLogger(slog.LevelInfo, "json")
	log := slog.Default()

	cfg, err := config.Load()
	if err != nil {
		log.Error("config load failed", "error", err.Error())
		return 1
	}

	setupLogger(cfg.Log.Level, cfg.Log.Format)
	log = slog.Default()

	sqlxDB, err := sqldb.Open(context.Background(), cfg.DatabaseURL, postgresql.Migrations)
	if err != nil {
		log.Error("db open failed", "error", err.Error())
		return 1
	}
	defer sqlxDB.Close()
	log.Info("db ready")

	mailer, err := mail.New(context.Background(), &cfg.Mail, log)
	if err != nil {
		log.Error("mail setup failed", "error", err.Error())
		return 1
	}

	stores := buildStores(sqlxDB, log)
	svc := service.New(sqlxDB, stores, mailer, edge.NewLimiter(cfg.Edge.GuestInvitePerHour/3600, cfg.Edge.GuestInviteBurst), cfg.BaseURL, cfg.Google.AllowedDomain, cfg.Session.Key, log)

	jobCtx, stopJobs := context.WithCancel(context.Background())
	defer stopJobs()
	maintenance.New(sqlxDB, stores.Artifacts, stores.Annotations, stores.OAuthClients, stores.ShareGuests, cfg.Maintenance, log).Start(jobCtx)

	router, err := buildRouter(cfg, svc, log)
	if err != nil {
		log.Error("router build failed", "error", err.Error())
		return 1
	}

	httpSrv := &http.Server{
		Addr:              cfg.Server.Addr,
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      90 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	log.Info("server start", "addr", cfg.Server.Addr, "version", Version(), "dev_login", cfg.Auth.DevLogin)

	errCh := make(chan error, 1)
	go func() {
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)

	select {
	case s := <-sig:
		log.Info("shutdown signal", "signal", s.String())
	case err := <-errCh:
		log.Error("server error", "error", err.Error())
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		log.Error("shutdown error", "error", err.Error())
		return 1
	}
	log.Info("shutdown done")
	return 0
}

func buildStores(conn sqldb.DB, log *slog.Logger) *service.Stores {
	return &service.Stores{
		Users:              userssql.NewUserStore(conn, log),
		AgentTokens:        agenttokenssql.NewAgentTokenStore(conn, log),
		OAuthClients:       oauthclientssql.NewOAuthClientStore(conn, log),
		OAuthCodes:         oauthcodessql.NewOAuthCodeStore(conn, log),
		OAuthRefreshTokens: oauthrefreshtokenssql.NewOAuthRefreshTokenStore(conn, log),
		Artifacts:          artifactssql.NewArtifactStore(conn, log),
		ShareLinks:         sharelinkssql.NewShareLinkStore(conn, log),
		ShareGuests:        shareguestssql.NewShareGuestStore(conn, log),
		Annotations:        annotationssql.NewAnnotationStore(conn, log),
	}
}

func buildRouter(cfg *config.Config, svc *service.Service, log *slog.Logger) (http.Handler, error) {
	trusted, err := parsePrefixes(cfg.Edge.TrustedProxies)
	if err != nil {
		return nil, err
	}

	authSvc, err := auth.New(cfg, log)
	if err != nil {
		return nil, err
	}
	authSvc.SetLoginHook(svc.UpsertLogin)

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(edge.ClientIP(trusted))
	r.Use(middleware.Recoverer)
	r.Use(accessLog(log))
	r.Use(middleware.Compress(6))

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	deps := api.Deps{
		Svc:              svc,
		Sessions:         authSvc,
		Log:              log,
		BaseURL:          cfg.BaseURL,
		IPLimiter:        edge.NewLimiter(cfg.Edge.PerIPRPS, cfg.Edge.PerIPBurst),
		PrincipalLimiter: edge.NewLimiter(cfg.Edge.PerPrincipalRPS, cfg.Edge.PerPrincipalBurst),
		MCPIPLimiter:     edge.NewLimiter(cfg.Edge.MCPPerIPRPS, cfg.Edge.MCPPerIPBurst),
	}

	oauthHandler := oauth.New(svc, authSvc, cfg.BaseURL, edge.NewLimiter(cfg.Edge.OAuthRegisterPerMinute/60, cfg.Edge.OAuthRegisterBurst), log)

	r.Mount("/auth", authSvc.Routes())
	r.Get("/.well-known/oauth-protected-resource", oauthHandler.ProtectedResourceMetadata)
	r.Get("/.well-known/oauth-authorization-server", oauthHandler.AuthServerMetadata)
	r.With(edge.Limit(deps.IPLimiter, edge.IPKey), edge.MaxBody(64<<10)).Mount("/oauth", oauthHandler.Routes())
	r.Mount("/api/v1", deps.Router())
	r.Mount("/mcp", deps.MCPHandler(Version()))
	r.Mount("/raw", deps.RawHandler())
	r.Mount("/dl", deps.DownloadHandler())

	ui.New(svc, authSvc, cfg.BaseURL, cfg.Google.AllowedDomain, log).Register(r)

	return r, nil
}

func parsePrefixes(cidrs []string) ([]netip.Prefix, error) {
	out := make([]netip.Prefix, 0, len(cidrs))
	for _, cidr := range cidrs {
		prefix, err := netip.ParsePrefix(cidr)
		if err != nil {
			return nil, err
		}
		out = append(out, prefix)
	}
	return out, nil
}

func setupLogger(level slog.Level, format string) {
	opts := &slog.HandlerOptions{Level: level}
	var handler slog.Handler = slog.NewJSONHandler(os.Stdout, opts)
	if format == "text" {
		handler = slog.NewTextHandler(os.Stdout, opts)
	}
	slog.SetDefault(slog.New(requestIDHandler{handler}))
}

type requestIDHandler struct {
	slog.Handler
}

func (h requestIDHandler) Handle(ctx context.Context, r slog.Record) error { //nolint:gocritic // slog.Handler fixes the value signature
	if id := middleware.GetReqID(ctx); id != "" {
		r.AddAttrs(slog.String("request_id", id))
	}
	return h.Handler.Handle(ctx, r)
}

func (h requestIDHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return requestIDHandler{h.Handler.WithAttrs(attrs)}
}

func (h requestIDHandler) WithGroup(name string) slog.Handler {
	return requestIDHandler{h.Handler.WithGroup(name)}
}

func truncateHeader(v string, limit int) string {
	if len(v) > limit {
		return v[:limit]
	}
	return v
}

func accessLog(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/healthz" {
				next.ServeHTTP(w, r)
				return
			}

			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			start := time.Now()
			next.ServeHTTP(ww, r)

			log.InfoContext(r.Context(), "request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", ww.Status(),
				"bytes", ww.BytesWritten(),
				"duration_ms", time.Since(start).Milliseconds(),
				"ip", r.RemoteAddr,
				"referer", truncateHeader(r.Referer(), 200),
				"origin", truncateHeader(r.Header.Get("Origin"), 200),
				"ua", truncateHeader(r.UserAgent(), 120),
			)
		})
	}
}
