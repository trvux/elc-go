package alert

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/u-huey/elc-go/internal/platform/zalobot"
)

// Recipients says who gets an alert right now: ALERT_ZALO_CHAT_IDS plus the admins who linked
// their own Zalo (elc-go#58), joined by Union.
type Recipients func(ctx context.Context) ([]string, error)

// zaloRecipientTimeout is what one chat gets; zaloMaxRecipients is the most chats a bot can have
// (50 on the free plan), which sizes the channel's whole budget.
const (
	zaloRecipientTimeout = 5 * time.Second
	zaloMaxRecipients    = 50
)

type zaloBot struct {
	bot          *zalobot.Client
	to           Recipients
	perRecipient time.Duration // zaloRecipientTimeout unless a test shortens it
}

// Budget is the whole channel's time: every possible chat may use its full limit one after
// another, plus the same slack email gets. A healthy send ends far sooner.
func (z *zaloBot) Budget() time.Duration {
	return time.Duration(zaloMaxRecipients)*z.perRecipient + emailBudgetSlack
}

// NewZaloBot sends through the Zalo Bot API (bot.zapps.me/docs/apis/sendMessage), one private
// message per chat_id. A nil client means http.DefaultClient.
func NewZaloBot(apiBase, token string, to Recipients, client *http.Client) Channel {
	return &zaloBot{bot: zalobot.New(apiBase, token, client), to: to, perRecipient: zaloRecipientTimeout}
}

func (z *zaloBot) Name() string { return "zalo" }

func (z *zaloBot) Send(ctx context.Context, text string) error {
	ids, err := z.to(ctx)
	if err != nil {
		return fmt.Errorf("zalo recipients: %w", err)
	}
	if len(ids) == 0 {
		// Saying nothing here would hide that the alert reached nobody on this channel.
		return errors.New("zalo: không có người nhận")
	}
	var failed []error
	for _, id := range ids {
		// A fresh limit for each: one slow chat makes only itself fail.
		if err := z.sendOne(ctx, id, text); err != nil {
			failed = append(failed, fmt.Errorf("chat %s: %w", zalobot.Mask(id), err))
		}
	}
	return errors.Join(failed...)
}

func (z *zaloBot) sendOne(ctx context.Context, id, text string) error {
	ctx, cancel := context.WithTimeout(ctx, z.perRecipient)
	defer cancel()
	return z.bot.SendMessage(ctx, id, text)
}
