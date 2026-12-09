package mail

import (
	"bytes"
	"context"
	"embed"
	"fmt"
	htmltemplate "html/template"
	"log/slog"
	texttemplate "text/template"

	"github.com/kulikov/artifact-share/internal/config"
)

//go:embed templates
var templateFS embed.FS

var (
	htmlTemplates = htmltemplate.Must(htmltemplate.ParseFS(templateFS, "templates/*.html"))
	textTemplates = texttemplate.Must(texttemplate.ParseFS(templateFS, "templates/*.txt"))
)

const (
	subjectCodePrefix = "Your Artifact Share code: "
	subjectRequest    = "Access request on Artifact Share"
	subjectAccess     = "You now have access on Artifact Share"
	subjectInvite     = "A document was shared with you on Artifact Share"
)

type Message struct {
	To      string
	Subject string
	HTML    string
	Text    string
}

type Sender interface {
	Send(ctx context.Context, m *Message) error
}

func New(ctx context.Context, cfg *config.MailConfig, log *slog.Logger) (Sender, error) {
	switch cfg.Transport {
	case "log":
		return &logSender{log: log}, nil
	case "smtp":
		return newSMTPSender(cfg.From, cfg.SMTP)
	case "ses":
		return newSESSender(ctx, cfg.From, cfg.SES)
	default:
		return nil, fmt.Errorf("unknown mail transport %q", cfg.Transport)
	}
}

func CodeMail(to, code string) (*Message, error) {
	return render(to, subjectCodePrefix+code, "code", map[string]string{"Code": code})
}

func RequestMail(to, guestEmail, title, shareURL string) (*Message, error) {
	return render(to, subjectRequest, "request", map[string]string{"GuestEmail": guestEmail, "Title": title, "ShareURL": shareURL})
}

func AccessMail(to, title, url string) (*Message, error) {
	return render(to, subjectAccess, "access", map[string]string{"Title": title, "URL": url})
}

func InviteMail(to, inviterName, title, url, code string) (*Message, error) {
	return render(to, subjectInvite, "invite", map[string]string{"InviterName": inviterName, "Title": title, "URL": url, "Code": code})
}

func render(to, subject, name string, data any) (*Message, error) {
	var html, text bytes.Buffer
	if err := htmlTemplates.ExecuteTemplate(&html, name+".html", data); err != nil {
		return nil, fmt.Errorf("render %s.html: %w", name, err)
	}
	if err := textTemplates.ExecuteTemplate(&text, name+".txt", data); err != nil {
		return nil, fmt.Errorf("render %s.txt: %w", name, err)
	}

	return &Message{To: to, Subject: subject, HTML: html.String(), Text: text.String()}, nil
}
