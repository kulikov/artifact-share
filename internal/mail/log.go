package mail

import (
	"context"
	"log/slog"
)

type logSender struct {
	log *slog.Logger
}

func (s *logSender) Send(ctx context.Context, m *Message) error {
	s.log.InfoContext(ctx, "mail not sent, log transport", "to", m.To, "subject", m.Subject, "text", m.Text)
	return nil
}
