// Package mailer sends transactional email via SMTP.
package mailer

import (
	"context"
	"log/slog"

	"github.com/wneessen/go-mail"

	"github.com/zerx-lab/zkit/internal/config"
)

// Mailer sends HTML email via SMTP.
type Mailer struct {
	cfg    config.SMTPConfig
	logger *slog.Logger
}

// NewMailer builds a Mailer from configuration.
func NewMailer(cfg config.SMTPConfig, logger *slog.Logger) *Mailer {
	return &Mailer{cfg: cfg, logger: logger}
}

// Enabled reports whether SMTP is configured to send messages.
func (m *Mailer) Enabled() bool { return m.cfg.Enabled }

// Send delivers an HTML email or skips delivery when SMTP is disabled.
func (m *Mailer) Send(ctx context.Context, to, subject, htmlBody string) (sendErr error) {
	if !m.Enabled() {
		m.logger.InfoContext(ctx, "smtp disabled, email skipped")
		return nil
	}

	stage := "message"
	defer func() {
		if sendErr != nil {
			// SMTP replies can contain message data. Log the failed stage only.
			m.logger.ErrorContext(ctx, "smtp delivery failed", "stage", stage)
		}
	}()

	msg := mail.NewMsg()
	if m.cfg.FromName != "" {
		if err := msg.FromFormat(m.cfg.FromName, m.cfg.FromAddr); err != nil {
			return err
		}
	} else if err := msg.From(m.cfg.FromAddr); err != nil {
		return err
	}
	if err := msg.To(to); err != nil {
		return err
	}
	msg.Subject(subject)
	msg.SetBodyString(mail.TypeTextHTML, htmlBody)

	stage = "configuration"
	client, err := mail.NewClient(m.cfg.Host,
		mail.WithPort(m.cfg.Port),
		mail.WithSMTPAuth(mail.SMTPAuthPlain),
		mail.WithUsername(m.cfg.Username),
		mail.WithPassword(m.cfg.Password),
	)
	if err != nil {
		return err
	}

	stage = "delivery"
	return client.DialAndSendWithContext(ctx, msg)
}
