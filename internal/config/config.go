package config

import (
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/idna"
)

type Config struct {
	Log         LogConfig
	Server      ServerConfig
	BaseURL     string
	DatabaseURL string
	Auth        AuthConfig
	Google      GoogleConfig
	Session     SessionConfig
	Edge        EdgeConfig
	Maintenance MaintenanceConfig
	Mail        MailConfig
}

type MailConfig struct {
	Transport string
	From      string
	SES       SESConfig
	SMTP      SMTPConfig
}

type SESConfig struct {
	Region  string
	RoleARN string
}

type SMTPConfig struct {
	Host     string
	Port     int
	Username string
	Password string
	TLS      string
}

type MaintenanceConfig struct {
	Interval   time.Duration
	Retention  time.Duration
	PurgeAfter time.Duration
}

type EdgeConfig struct {
	TrustedProxies         []string
	PerIPRPS               float64
	PerIPBurst             int
	PerPrincipalRPS        float64
	PerPrincipalBurst      int
	OAuthRegisterPerMinute float64
	OAuthRegisterBurst     int
	GuestInvitePerHour     float64
	GuestInviteBurst       int
	MCPPerIPRPS            float64
	MCPPerIPBurst          int
}

type ServerConfig struct {
	Addr string
}

type LogConfig struct {
	Level  slog.Level
	Format string
}

type AuthConfig struct {
	DevLogin bool
}

type GoogleConfig struct {
	ClientID      string
	ClientSecret  string
	AllowedDomain string
}

type SessionConfig struct {
	Key string
	TTL time.Duration
}

func Load() (*Config, error) {
	e := env{}

	var logLevel slog.Level
	if v := e.str("LOG_LEVEL", "info"); logLevel.UnmarshalText([]byte(v)) != nil {
		e.errs = append(e.errs, fmt.Sprintf("LOG_LEVEL=%q: expected debug, info, warn or error", v))
	}

	retention := time.Duration(0)
	if e.str("RETENTION", "") != "off" {
		retention = e.duration("RETENTION", 183*24*time.Hour)
	}

	cfg := Config{
		Log:         LogConfig{Level: logLevel, Format: e.str("LOG_FORMAT", "json")},
		Server:      ServerConfig{Addr: e.str("ADDR", ":8080")},
		BaseURL:     strings.TrimSuffix(e.str("BASE_URL", ""), "/"),
		DatabaseURL: e.str("DATABASE_URL", ""),
		Auth:        AuthConfig{DevLogin: e.boolean("DEV_LOGIN")},
		Google: GoogleConfig{
			ClientID:      e.str("GOOGLE_CLIENT_ID", ""),
			ClientSecret:  e.str("GOOGLE_CLIENT_SECRET", ""),
			AllowedDomain: strings.TrimSuffix(strings.TrimPrefix(e.str("MEMBER_DOMAIN", ""), "@"), "."),
		},
		Session: SessionConfig{Key: e.str("SESSION_KEY", ""), TTL: e.duration("SESSION_TTL", 7*24*time.Hour)},
		Edge: EdgeConfig{
			TrustedProxies:         e.list("TRUSTED_PROXIES", []string{"127.0.0.0/8", "::1/128"}),
			PerIPRPS:               e.float("RATE_PER_IP_RPS", 10),
			PerIPBurst:             e.integer("RATE_PER_IP_BURST", 30),
			PerPrincipalRPS:        e.float("RATE_PER_PRINCIPAL_RPS", 20),
			PerPrincipalBurst:      e.integer("RATE_PER_PRINCIPAL_BURST", 60),
			OAuthRegisterPerMinute: e.float("RATE_OAUTH_REGISTER_PER_MINUTE", 30),
			OAuthRegisterBurst:     e.integer("RATE_OAUTH_REGISTER_BURST", 10),
			GuestInvitePerHour:     e.float("RATE_GUEST_INVITE_PER_HOUR", 30),
			GuestInviteBurst:       e.integer("RATE_GUEST_INVITE_BURST", 30),
			MCPPerIPRPS:            e.float("RATE_MCP_PER_IP_RPS", 50),
			MCPPerIPBurst:          e.integer("RATE_MCP_PER_IP_BURST", 200),
		},
		Maintenance: MaintenanceConfig{
			Interval:   e.duration("MAINTENANCE_INTERVAL", 24*time.Hour),
			Retention:  retention,
			PurgeAfter: e.duration("PURGE_AFTER", 14*24*time.Hour),
		},
		Mail: MailConfig{
			Transport: e.str("MAIL_TRANSPORT", ""),
			From:      e.str("MAIL_FROM", ""),
			SES:       SESConfig{Region: e.str("SES_REGION", ""), RoleARN: e.str("SES_ROLE_ARN", "")},
			SMTP: SMTPConfig{
				Host:     e.str("SMTP_HOST", ""),
				Port:     e.integer("SMTP_PORT", 587),
				Username: e.str("SMTP_USERNAME", ""),
				Password: e.str("SMTP_PASSWORD", ""),
				TLS:      e.str("SMTP_TLS", "starttls"),
			},
		},
	}

	if len(e.errs) > 0 {
		return nil, fmt.Errorf("config: %s", strings.Join(e.errs, "; "))
	}
	if err := validate(&cfg); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	return &cfg, nil
}

type env struct {
	errs []string
}

func (e *env) str(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return def
}

func (e *env) boolean(key string) bool {
	v := e.str(key, "false")
	b, err := strconv.ParseBool(v)
	if err != nil {
		e.errs = append(e.errs, fmt.Sprintf("%s=%q: expected true or false", key, v))
	}
	return b
}

func (e *env) integer(key string, def int) int {
	v := e.str(key, "")
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		e.errs = append(e.errs, fmt.Sprintf("%s=%q: expected a positive integer", key, v))
	}
	return n
}

func (e *env) float(key string, def float64) float64 {
	v := e.str(key, "")
	if v == "" {
		return def
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f <= 0 {
		e.errs = append(e.errs, fmt.Sprintf("%s=%q: expected a positive number", key, v))
	}
	return f
}

func (e *env) duration(key string, def time.Duration) time.Duration {
	v := e.str(key, "")
	if v == "" {
		return def
	}

	var d time.Duration
	var err error
	if days, ok := strings.CutSuffix(v, "d"); ok {
		var n int
		n, err = strconv.Atoi(days)
		d = time.Duration(n) * 24 * time.Hour
	} else {
		d, err = time.ParseDuration(v)
	}

	if err != nil || d <= 0 {
		e.errs = append(e.errs, fmt.Sprintf("%s=%q: expected a positive duration like 90m, 24h or 14d", key, v))
	}
	return d
}

func (e *env) list(key string, def []string) []string {
	v := e.str(key, "")
	if v == "" {
		return def
	}

	var out []string
	for _, item := range strings.Split(v, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func validate(c *Config) error {
	if err := validateAddr(c.Server.Addr); err != nil {
		return fmt.Errorf("ADDR=%q: %w", c.Server.Addr, err)
	}

	base, err := url.Parse(c.BaseURL)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" || base.Path != "" || base.RawQuery != "" || base.Fragment != "" {
		return fmt.Errorf("BASE_URL=%q: expected a scheme and host only, like https://share.example.com", c.BaseURL)
	}
	c.BaseURL = base.Scheme + "://" + strings.ToLower(base.Host)
	https := base.Scheme == "https"

	domain, err := idna.Lookup.ToASCII(strings.ToLower(c.Google.AllowedDomain))
	if err != nil || !strings.Contains(domain, ".") {
		return fmt.Errorf("MEMBER_DOMAIN=%q: expected a domain like example.com", c.Google.AllowedDomain)
	}
	c.Google.AllowedDomain = domain

	if c.Log.Format != "json" && c.Log.Format != "text" {
		return fmt.Errorf("LOG_FORMAT=%q: expected json or text", c.Log.Format)
	}

	switch {
	case c.DatabaseURL == "":
		return fmt.Errorf("DATABASE_URL required")
	case c.Session.Key == "":
		return fmt.Errorf("SESSION_KEY required")
	case len(c.Session.Key) < 32:
		return fmt.Errorf("SESSION_KEY must be at least 32 characters")
	}

	switch c.Mail.Transport {
	case "log":
		if https {
			return fmt.Errorf("MAIL_TRANSPORT=log prints codes to the log and refuses an https BASE_URL")
		}
	case "smtp":
		if c.Mail.From == "" || c.Mail.SMTP.Host == "" {
			return fmt.Errorf("MAIL_FROM and SMTP_HOST required for MAIL_TRANSPORT=smtp")
		}
		switch c.Mail.SMTP.TLS {
		case "starttls", "tls":
		case "none":
			if c.Mail.SMTP.Username != "" && c.Mail.SMTP.Host != "localhost" && c.Mail.SMTP.Host != "127.0.0.1" && c.Mail.SMTP.Host != "::1" {
				return fmt.Errorf("SMTP_TLS=none sends no credentials to a remote host: use starttls or tls with SMTP_USERNAME")
			}
		default:
			return fmt.Errorf("SMTP_TLS=%q: expected starttls, tls or none", c.Mail.SMTP.TLS)
		}
	case "ses":
		if c.Mail.From == "" || c.Mail.SES.Region == "" {
			return fmt.Errorf("MAIL_FROM and SES_REGION required for MAIL_TRANSPORT=ses")
		}
	default:
		return fmt.Errorf("MAIL_TRANSPORT=%q: expected smtp, ses or log", c.Mail.Transport)
	}

	if c.Auth.DevLogin {
		if base.Scheme != "http" || !slices.Contains([]string{"localhost", "127.0.0.1", "::1"}, base.Hostname()) {
			return fmt.Errorf("DEV_LOGIN is local-only: BASE_URL must be http://localhost, 127.0.0.1 or [::1]")
		}
		return nil
	}
	if c.Google.ClientID == "" || c.Google.ClientSecret == "" {
		return fmt.Errorf("GOOGLE_CLIENT_ID and GOOGLE_CLIENT_SECRET required unless DEV_LOGIN=true")
	}
	return nil
}

func validateAddr(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("expected host:port: %w", err)
	}
	if port == "" {
		return fmt.Errorf("port required")
	}
	if strings.ContainsAny(host, " \t\n") {
		return fmt.Errorf("host contains whitespace")
	}
	return nil
}
