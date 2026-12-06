package alert

import (
	"context"
	"net/http"
	"strings"
	"time"

	"go.uber.org/zap"
)

// ZaloAPIBase is the Zalo Bot API root, shared with the account-linking client built in main.
const ZaloAPIBase = "https://bot-api.zaloplatforms.com"

// emailSubject is fixed so mail filters can pick the alerts out.
const emailSubject = "[ELC] Cảnh báo hệ thống"

// Config says who is told. A channel with nothing to send with, or nobody to send to, is skipped.
type Config struct {
	ZaloToken   string
	ZaloChatIDs []string
	// ZaloLinked adds the chats admins linked themselves; nil when nothing reads them.
	ZaloLinked Recipients
	EmailTo    []string
}

// ConfigFromEnv reads ZALO_BOT_TOKEN and ALERT_ZALO_CHAT_IDS (comma-separated). Mail goes to every
// account the ADMIN_EMAILS allowlist gives the admin or super_admin role; adminRoles is that
// allowlist as email -> role.
func ConfigFromEnv(getenv func(string) string, adminRoles map[string]string) Config {
	cfg := Config{ZaloToken: strings.TrimSpace(getenv("ZALO_BOT_TOKEN"))}
	for _, id := range strings.Split(getenv("ALERT_ZALO_CHAT_IDS"), ",") {
		if id = strings.TrimSpace(id); id != "" {
			cfg.ZaloChatIDs = append(cfg.ZaloChatIDs, id)
		}
	}
	for email, role := range adminRoles {
		if role == "admin" || role == "super_admin" {
			cfg.EmailTo = append(cfg.EmailTo, email)
		}
	}
	return cfg
}

// Build makes the Notifier for the channels the config allows. mailer is nil when SMTP is not set
// up. It logs one line for each channel it leaves out, never the token.
func Build(cfg Config, mailer TextMailer, log *zap.Logger) *Notifier {
	var channels []Channel
	// With a token the channel is on even when ALERT_ZALO_CHAT_IDS is empty: the recipients may
	// all be admins who linked their own Zalo.
	if cfg.ZaloToken == "" {
		log.Warn("alerts: ZALO_BOT_TOKEN not set, Zalo channel is off")
	} else {
		if len(cfg.ZaloChatIDs) == 0 && cfg.ZaloLinked == nil {
			log.Warn("alerts: ALERT_ZALO_CHAT_IDS empty and no linked recipients, Zalo has nobody to tell")
		}
		to := Union(cfg.ZaloChatIDs, cfg.ZaloLinked, log)
		channels = append(channels, NewZaloBot(ZaloAPIBase, cfg.ZaloToken, to, &http.Client{Timeout: sendTimeout}))
	}
	switch {
	case mailer == nil:
		log.Warn("alerts: SMTP_HOST not set, email channel is off")
	case len(cfg.EmailTo) == 0:
		log.Warn("alerts: no admin or super_admin in ADMIN_EMAILS, email channel is off")
	default:
		channels = append(channels, NewEmail(mailer, cfg.EmailTo, emailSubject))
	}
	return NewNotifier(channels, NewTracker(time.Minute), log)
}

// FixedRecipients is a Recipients that always answers the same list.
func FixedRecipients(ids []string) Recipients {
	return func(context.Context) ([]string, error) { return ids, nil }
}

func (n *Notifier) channelNames() []string {
	names := make([]string, 0, len(n.channels))
	for _, c := range n.channels {
		names = append(names, c.Name())
	}
	return names
}
