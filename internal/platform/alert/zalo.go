package alert

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/trvux/elc-go/internal/platform/zalobot"
)

// Recipients says who gets an alert right now. Today it reads the environment; once admins
// register themselves (elc-go#58) it reads the database.
type Recipients func(ctx context.Context) ([]string, error)

type zaloBot struct {
	bot *zalobot.Client
	to  Recipients
}

// NewZaloBot sends through the Zalo Bot API (bot.zapps.me/docs/apis/sendMessage), one private
// message per chat_id. A nil client means http.DefaultClient.
func NewZaloBot(apiBase, token string, to Recipients, client *http.Client) Channel {
	return &zaloBot{bot: zalobot.New(apiBase, token, client), to: to}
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
		if err := z.bot.SendMessage(ctx, id, text); err != nil {
			failed = append(failed, fmt.Errorf("chat %s: %w", zalobot.Mask(id), err))
		}
	}
	return errors.Join(failed...)
}
