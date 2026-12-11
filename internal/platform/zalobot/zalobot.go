// Package zalobot is the one place that talks to the Zalo Bot API (bot.zapps.me/docs). The bot
// token sits in every request URL, so everything that handles a response or an error lives
// here: nothing outside this package should ever see a URL that carries the token.
package zalobot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// textLimit is the longest text sendMessage takes: 1 to 2000 characters.
const textLimit = 2000

// ErrNoUpdates is what GetUpdates returns on Zalo's 408: nothing new arrived while it waited.
// That is the normal end of a poll, not a failure.
var ErrNoUpdates = errors.New("zalo: không có tin mới")

// Update is one event of getUpdates, cut down to what the app reads. GetUpdates does not filter
// by kind: for an event that is not a text message Text is empty, so callers check Event or Text.
type Update struct {
	Event      string
	ChatID     string
	SenderName string
	Text       string
}

// Client calls the Zalo Bot API with one bot token. It is safe for concurrent use.
type Client struct {
	api, token string
	http       *http.Client
}

// New builds a client. A nil hc means http.DefaultClient.
func New(apiBase, token string, hc *http.Client) *Client {
	if hc == nil {
		hc = http.DefaultClient
	}
	return &Client{api: strings.TrimRight(apiBase, "/"), token: token, http: hc}
}

// SendMessage sends one private message to chatID, cut to what Zalo accepts.
func (c *Client) SendMessage(ctx context.Context, chatID, text string) error {
	_, err := c.call(ctx, "sendMessage", map[string]any{"chat_id": chatID, "text": clip(text)})
	return err
}

// SendRich sends a styled message. If Zalo refuses it with an answer of its own (not a network
// failure, not one of the errors that would refuse any text: token, chat, quota), the same text
// goes again without styles, so a formatting problem never costs the message. An answer that says
// not ok means nothing was sent, so the second try cannot double it.
func (c *Client) SendRich(ctx context.Context, chatID string, r Rich) error {
	if len(r.Styles) == 0 {
		return c.SendMessage(ctx, chatID, r.Text)
	}
	_, err := c.call(ctx, "sendMessage", map[string]any{"chat_id": chatID, "text": clip(r.Text), "text_styles": r.Styles})
	var refused *APIError
	if errors.As(err, &refused) && refused.styleSuspect() {
		return c.SendMessage(ctx, chatID, r.Text)
	}
	return err
}

// GetUpdates waits up to timeoutSec seconds for events. It works only while no webhook is set.
// ErrNoUpdates means the wait ended with nothing new (a 408, or an ok answer with no event).
//
// The http.Client given to New must allow longer than timeoutSec (its Timeout cuts the wait
// short otherwise; the alert channel's client has 10 seconds). Prefer a client with no Timeout
// and bound each call with ctx.
func (c *Client) GetUpdates(ctx context.Context, timeoutSec int) ([]Update, error) {
	result, err := c.call(ctx, "getUpdates", map[string]any{"timeout": strconv.Itoa(timeoutSec)})
	if err != nil {
		return nil, err
	}
	// Zalo documents the result as a webhook body: one event. A list is accepted too.
	var events []rawEvent
	if s := strings.TrimSpace(string(result)); s == "" || s == "null" {
		return nil, ErrNoUpdates
	}
	if len(result) > 0 && result[0] == '[' {
		if json.Unmarshal(result, &events) != nil {
			return nil, errors.New("zalo: getUpdates trả dữ liệu lạ")
		}
	} else {
		var one rawEvent
		if json.Unmarshal(result, &one) != nil {
			return nil, errors.New("zalo: getUpdates trả dữ liệu lạ")
		}
		events = []rawEvent{one}
	}
	ups := make([]Update, 0, len(events))
	for _, e := range events {
		if e.EventName == "" && e.Message.Chat.ID == "" && e.Message.Text == "" {
			continue // an empty object is not an event
		}
		ups = append(ups, Update{
			Event:      e.EventName,
			ChatID:     e.Message.Chat.ID,
			SenderName: e.Message.From.DisplayName,
			Text:       e.Message.Text,
		})
	}
	if len(ups) == 0 {
		return nil, ErrNoUpdates
	}
	return ups, nil
}

type rawEvent struct {
	EventName string `json:"event_name"`
	Message   struct {
		From struct {
			DisplayName string `json:"display_name"`
		} `json:"from"`
		Chat struct {
			ID string `json:"id"`
		} `json:"chat"`
		Text string `json:"text"`
	} `json:"message"`
}

// call POSTs a JSON body to bot<TOKEN>/<method> and returns "result" of an ok answer.
func (c *Client) call(ctx context.Context, method string, in map[string]any) (json.RawMessage, error) {
	payload, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.api+"/bot"+c.token+"/"+method, bytes.NewReader(payload))
	if err != nil {
		return nil, scrub(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, scrub(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))

	// A proxy may answer 408 with a page, not JSON; the status alone says "nothing new".
	if resp.StatusCode == http.StatusRequestTimeout && method == "getUpdates" {
		return nil, ErrNoUpdates
	}
	var body struct {
		OK          bool            `json:"ok"`
		ErrorCode   int             `json:"error_code"`
		Description string          `json:"description"`
		Result      json.RawMessage `json:"result"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return nil, fmt.Errorf("zalo answered status %d, not JSON", resp.StatusCode)
	}
	if body.OK {
		return body.Result, nil
	}
	code := body.ErrorCode
	if code == 0 {
		code = resp.StatusCode
	}
	if code == http.StatusRequestTimeout && method == "getUpdates" {
		return nil, ErrNoUpdates
	}
	return nil, apiError(code, body.Description)
}

// APIError is an answer of Zalo that says the call failed (as opposed to a network failure).
type APIError struct {
	Code int
	msg  string
}

func (e *APIError) Error() string { return e.msg }

// styleSuspect: the refusals that depend on the request body rather than on the bot, the chat or
// the quota, so sending the text without styles may get through.
func (e *APIError) styleSuspect() bool {
	switch e.Code {
	case 401, 410, 422, 429:
		return false
	}
	return true
}

// apiError turns an error code of bot.zapps.me/docs/error-code into words a person can act on.
func apiError(code int, description string) error {
	switch code {
	case 401:
		return &APIError{code, "zalo: token không hợp lệ (401)"}
	case 410:
		return &APIError{code, "zalo: chat_id không hợp lệ (410)"}
	case 422:
		return &APIError{code, "zalo: bot không được gửi tới người này (422)"}
	case 429:
		return &APIError{code, "zalo: hết hạn mức tin hằng tháng của bot (429, quota exceeded)"}
	}
	if r := []rune(description); len(r) > 200 {
		description = string(r[:200])
	}
	return &APIError{code, fmt.Sprintf("zalo trả lỗi %d: %s", code, description)}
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
	if len(r) <= textLimit {
		return text
	}
	return string(r[:textLimit-1]) + "…"
}

// Mask shows the last four characters of an id, enough to tell recipients apart in a log.
func Mask(id string) string {
	if len(id) <= 4 {
		return "****"
	}
	return "…" + id[len(id)-4:]
}
