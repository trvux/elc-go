package alert

import (
	"context"
	"errors"
	"fmt"
)

// TextMailer sends one plain-text mail. auth/infrastructure.SMTPEmailSender is the real one.
type TextMailer interface {
	SendText(ctx context.Context, to, subject, body string) error
}

type emailChannel struct {
	mailer  TextMailer
	to      []string
	subject string
}

// NewEmail mails every address in `to` separately, so one bad address does not hide the others.
func NewEmail(m TextMailer, to []string, subject string) Channel {
	return &emailChannel{mailer: m, to: to, subject: subject}
}

func (e *emailChannel) Name() string { return "email" }

func (e *emailChannel) Send(ctx context.Context, text string) error {
	var failed []error
	for i, to := range e.to {
		if err := e.mailer.SendText(ctx, to, e.subject, text); err != nil {
			// By position, not address: the log is not the place for staff mailboxes.
			failed = append(failed, fmt.Errorf("recipient %d: %w", i+1, err))
		}
	}
	return errors.Join(failed...)
}
