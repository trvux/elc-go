package zalobot

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testToken = "SECRET-TOKEN-123"

type call struct {
	Path, Method, ContentType string
	Body                      map[string]any
}

// serve answers every request with status and body, and records what it was asked.
func serve(t *testing.T, status int, body string) (*httptest.Server, *[]call) {
	t.Helper()
	var calls []call
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		in := map[string]any{}
		_ = json.Unmarshal(raw, &in)
		calls = append(calls, call{r.URL.Path, r.Method, r.Header.Get("Content-Type"), in})
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func TestSendMessagePostsJSONToTheBotPath(t *testing.T) {
	srv, calls := serve(t, 200, `{"ok":true,"result":{"message_id":"1"}}`)
	if err := New(srv.URL, testToken, srv.Client()).SendMessage(context.Background(), "chat-a", "xin chào"); err != nil {
		t.Fatal(err)
	}
	c := (*calls)[0]
	if c.Path != "/bot"+testToken+"/sendMessage" || c.Method != "POST" || c.ContentType != "application/json" {
		t.Errorf("request: %+v", c)
	}
	if c.Body["chat_id"] != "chat-a" || c.Body["text"] != "xin chào" {
		t.Errorf("body: %v", c.Body)
	}
}

func TestSendMessageCutsTextTo2000Characters(t *testing.T) {
	srv, calls := serve(t, 200, `{"ok":true}`)
	if err := New(srv.URL, testToken, srv.Client()).SendMessage(context.Background(), "c", strings.Repeat("đ", 3000)); err != nil {
		t.Fatal(err)
	}
	if n := len([]rune((*calls)[0].Body["text"].(string))); n != 2000 {
		t.Fatalf("sent %d characters, want 2000", n)
	}
}

func TestErrorCodesComeOutAsVietnamese(t *testing.T) {
	for code, want := range map[int]string{401: "token", 410: "chat_id", 422: "không được gửi", 429: "hạn mức"} {
		srv, _ := serve(t, 200, `{"ok":false,"error_code":`+itoa(code)+`,"description":"x"}`)
		err := New(srv.URL, testToken, srv.Client()).SendMessage(context.Background(), "c", "x")
		if err == nil || !strings.Contains(err.Error(), itoa(code)) || !strings.Contains(err.Error(), want) {
			t.Errorf("%d: got %v, want an error naming the code and %q", code, err, want)
		}
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestAnswerThatIsNotJSONIsAnError(t *testing.T) {
	srv, _ := serve(t, 502, "<html>bad gateway</html>")
	err := New(srv.URL, testToken, srv.Client()).SendMessage(context.Background(), "c", "x")
	if err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("got %v, want an error naming 502", err)
	}
}

func TestNetworkErrorNeverContainsTheToken(t *testing.T) {
	srv, _ := serve(t, 200, `{"ok":true}`)
	srv.Close() // connection refused: net/http puts the whole URL, token included, in that error
	c := New(srv.URL, testToken, http.DefaultClient)
	for name, err := range map[string]error{
		"send": c.SendMessage(context.Background(), "c", "x"),
		"poll": func() error { _, e := c.GetUpdates(context.Background(), 1); return e }(),
	} {
		if err == nil || strings.Contains(err.Error(), testToken) {
			t.Errorf("%s: got %v, want an error without the token", name, err)
		}
	}
}

func TestGetUpdatesPostsTheTimeoutAndReadsOneEvent(t *testing.T) {
	srv, calls := serve(t, 200, `{"ok":true,"result":{"event_name":"message.text.received","message":{"from":{"id":"u1","display_name":"An"},"chat":{"id":"chat-9","chat_type":"PRIVATE"},"text":"ELC-7K3MQ9XA","message_id":"m1"}}}`)
	ups, err := New(srv.URL, testToken, srv.Client()).GetUpdates(context.Background(), 3)
	if err != nil {
		t.Fatal(err)
	}
	c := (*calls)[0]
	if c.Path != "/bot"+testToken+"/getUpdates" || c.Body["timeout"] != "3" {
		t.Errorf("request: %+v", c)
	}
	want := Update{Event: "message.text.received", ChatID: "chat-9", SenderName: "An", Text: "ELC-7K3MQ9XA"}
	if len(ups) != 1 || ups[0] != want {
		t.Fatalf("got %+v, want [%+v]", ups, want)
	}
}

func TestGetUpdatesAlsoReadsAList(t *testing.T) {
	srv, _ := serve(t, 200, `{"ok":true,"result":[{"event_name":"message.text.received","message":{"chat":{"id":"a"},"text":"1"}},{"event_name":"message.text.received","message":{"chat":{"id":"b"},"text":"2"}}]}`)
	ups, err := New(srv.URL, testToken, srv.Client()).GetUpdates(context.Background(), 1)
	if err != nil || len(ups) != 2 || ups[1].ChatID != "b" {
		t.Fatalf("got %+v, %v", ups, err)
	}
}

func TestGetUpdates408MeansNoUpdates(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"in the body": {200, `{"ok":false,"error_code":408,"description":"timeout"}`},
		"as status":   {408, `{"ok":false,"description":"timeout"}`},
		"not JSON":    {408, `<html>Request Timeout</html>`},
	} {
		srv, _ := serve(t, tc.status, tc.body)
		_, err := New(srv.URL, testToken, srv.Client()).GetUpdates(context.Background(), 1)
		if !errors.Is(err, ErrNoUpdates) {
			t.Errorf("%s: got %v, want ErrNoUpdates", name, err)
		}
	}
}

func TestMaskKeepsTheLastFourCharacters(t *testing.T) {
	if got := Mask("abcdef1234"); got != "…1234" {
		t.Errorf("got %q", got)
	}
	if got := Mask("ab"); got != "****" {
		t.Errorf("got %q", got)
	}
}

func TestGetUpdatesWithNullOrEmptyResultMeansNoUpdates(t *testing.T) {
	for _, body := range []string{`{"ok":true}`, `{"ok":true,"result":null}`, `{"ok":true,"result":[]}`, `{"ok":true,"result":{}}`} {
		srv, _ := serve(t, 200, body)
		ups, err := New(srv.URL, testToken, srv.Client()).GetUpdates(context.Background(), 1)
		if len(ups) != 0 || (err != nil && !errors.Is(err, ErrNoUpdates)) {
			t.Errorf("%s: got %+v, %v; want nothing, and no failure", body, ups, err)
		}
	}
}
