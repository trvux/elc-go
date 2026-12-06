package alert

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// emailRecipientTimeout is how long one mailbox gets, dial to close. Gmail from the server can
// take 10 seconds and more for one mail; a limit shared by all recipients cut off the second and
// third (elc-go#74).
const emailRecipientTimeout = 25 * time.Second

// emailBudgetSlack is added to the channel total so the last recipient is not cut short by the
// small gaps between mails.
const emailBudgetSlack = 5 * time.Second

// TextMailer sends one plain-text mail. auth/infrastructure.SMTPEmailSender is the real one.
type TextMailer interface {
	SendText(ctx context.Context, to, subject, body string) error
}

type emailChannel struct {
	mailer  TextMailer
	to      []string
	subject string

	perRecipient time.Duration // emailRecipientTimeout unless a test shortens it
}

// Budget is the whole channel's time: every recipient may use its full limit, one after another,
// plus a little slack.
func (e *emailChannel) Budget() time.Duration {
	return time.Duration(len(e.to))*e.perRecipient + emailBudgetSlack
}

// NewEmail mails every address in `to` separately, so one bad address does not hide the others.
func NewEmail(m TextMailer, to []string, subject string) Channel {
	return &emailChannel{mailer: m, to: to, subject: subject, perRecipient: emailRecipientTimeout}
}

func (e *emailChannel) Name() string { return "email" }

func (e *emailChannel) Send(ctx context.Context, text string) error {
	var failed []error
	for i, to := range e.to {
		// A fresh limit for each: a slow mail makes only itself fail. No retry, as a mail cut off
		// after DATA may already be delivered and a second try would send it twice.
		err := e.sendOne(ctx, to, text)
		if err != nil {
			// By position, not address: the log is not the place for staff mailboxes.
			failed = append(failed, fmt.Errorf("recipient %d: %w", i+1, err))
		}
	}
	return errors.Join(failed...)
}

func (e *emailChannel) sendOne(ctx context.Context, to, text string) error {
	ctx, cancel := context.WithTimeout(ctx, e.perRecipient)
	defer cancel()
	return e.mailer.SendText(ctx, to, e.subject, text)
}
