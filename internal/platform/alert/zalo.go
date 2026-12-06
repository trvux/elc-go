package alert

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// zaloTextLimit is the longest text sendMessage takes: 1 to 2000 characters.
const zaloTextLimit = 2000

// Recipients says who gets an alert right now. Today it reads the environment; once admins
// register themselves (elc-go#58) it reads the database.
type Recipients func(ctx context.Context) ([]string, error)

type zaloBot struct {
	api, token string
	to         Recipients
	client     *http.Client
}

// NewZaloBot sends through the Zalo Bot API (bot.zapps.me/docs/apis/sendMessage), one private
// message per chat_id. A nil client means http.DefaultClient.
func NewZaloBot(apiBase, token string, to Recipients, client *http.Client) Channel {
	if client == nil {
		client = http.DefaultClient
	}
	return &zaloBot{api: strings.TrimRight(apiBase, "/"), token: token, to: to, client: client}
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
	text = clip(text)
	var failed []error
	for _, id := range ids {
		if err := z.sendOne(ctx, id, text); err != nil {
			failed = append(failed, fmt.Errorf("chat %s: %w", mask(id), err))
		}
	}
	return errors.Join(failed...)
}

func (z *zaloBot) sendOne(ctx context.Context, chatID, text string) error {
	payload, err := json.Marshal(map[string]string{"chat_id": chatID, "text": text})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, z.api+"/bot"+z.token+"/sendMessage", bytes.NewReader(payload))
	if err != nil {
		return scrub(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := z.client.Do(req)
	if err != nil {
		return scrub(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))

	var body struct {
		OK          bool   `json:"ok"`
		ErrorCode   int    `json:"error_code"`
		Description string `json:"description"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return fmt.Errorf("zalo answered status %d, not JSON", resp.StatusCode)
	}
	if body.OK {
		return nil
	}
	code := body.ErrorCode
	if code == 0 {
		code = resp.StatusCode
	}
	return zaloError(code, body.Description)
}

// zaloError turns an error code of bot.zapps.me/docs/error-code into words a person can act on.
func zaloError(code int, description string) error {
	switch code {
	case 401:
		return errors.New("zalo: token không hợp lệ (401)")
	case 410:
		return errors.New("zalo: chat_id không hợp lệ (410)")
	case 422:
		return errors.New("zalo: bot không được gửi tới người này (422)")
	case 429:
		return errors.New("zalo: hết hạn mức tin hằng tháng của bot (429, quota exceeded)")
	}
	if r := []rune(description); len(r) > 200 {
		description = string(r[:200])
	}
	return fmt.Errorf("zalo trả lỗi %d: %s", code, description)
}

// scrub drops the URL from a network error: the URL carries the bot token.
func scrub(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return fmt.Errorf("zalo request %s: %w", urlErr.Op, urlErr.Err)
	}
	return errors.New("zalo request failed")
}

// clip keeps text within what Zalo accepts, counting characters, not bytes.
func clip(text string) string {
	r := []rune(text)
	if len(r) <= zaloTextLimit {
		return text
	}
	return string(r[:zaloTextLimit-1]) + "…"
}

// mask shows the last four characters of an id, enough to tell recipients apart in a log.
func mask(id string) string {
	if len(id) <= 4 {
		return "****"
	}
	return "…" + id[len(id)-4:]
}
