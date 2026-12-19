package infrastructure

import (
	"context"
	"errors"

	"github.com/u-huey/elc-go/internal/auth/domain"
	"github.com/u-huey/elc-go/internal/platform/zalobot"
)

// ZaloBot adapts the shared Zalo client to the domain port, so auth does not import
// platform types into its domain.
type ZaloBot struct{ c *zalobot.Client }

var _ domain.ZaloBot = (*ZaloBot)(nil)

// NewZaloBot wraps c. Poll asks getUpdates to wait a few seconds, so the http.Client inside c
// must not time out sooner (alert's 10-second client would): use one with no Timeout and let the
// context bound each call.
func NewZaloBot(c *zalobot.Client) *ZaloBot { return &ZaloBot{c: c} }

func (b *ZaloBot) GetUpdates(ctx context.Context, timeoutSec int) ([]domain.ZaloUpdate, error) {
	ups, err := b.c.GetUpdates(ctx, timeoutSec)
	if errors.Is(err, zalobot.ErrNoUpdates) {
		return nil, domain.ErrZaloNoUpdates
	}
	if err != nil {
		return nil, &domain.ZaloAPIError{Err: err}
	}
	out := make([]domain.ZaloUpdate, 0, len(ups))
	for _, u := range ups {
		out = append(out, domain.ZaloUpdate{ChatID: u.ChatID, SenderName: u.SenderName, Text: u.Text})
	}
	return out, nil
}

func (b *ZaloBot) SendMessage(ctx context.Context, chatID, text string) error {
	if err := b.c.SendMessage(ctx, chatID, text); err != nil {
		return &domain.ZaloAPIError{Err: err}
	}
	return nil
}
