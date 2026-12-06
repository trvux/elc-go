package alert

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const testToken = "SECRET-TOKEN-123"

type sent struct{ Path, Method, ContentType, ChatID, Text string }

// fakeZalo records what it is asked to send and answers per chat_id from `reply`.
type fakeZalo struct {
	srv   *httptest.Server
	mu    sync.Mutex
	calls []sent
}

func newFakeZalo(t *testing.T, reply func(chatID string) (status int, body string)) *fakeZalo {
	t.Helper()
	f := &fakeZalo{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var in struct {
			ChatID string `json:"chat_id"`
			Text   string `json:"text"`
		}
		_ = json.Unmarshal(raw, &in)
		f.mu.Lock()
		f.calls = append(f.calls, sent{r.URL.Path, r.Method, r.Header.Get("Content-Type"), in.ChatID, in.Text})
		f.mu.Unlock()
		status, body := http.StatusOK, `{"ok":true,"result":{"message_id":"1"}}`
		if reply != nil {
			status, body = reply(in.ChatID)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeZalo) got() []sent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sent(nil), f.calls...)
}

func fixed(ids ...string) Recipients {
	return func(context.Context) ([]string, error) { return ids, nil }
}

func TestZaloPostsChatIDAndTextOncePerRecipient(t *testing.T) {
	f := newFakeZalo(t, nil)
	err := NewZaloBot(f.srv.URL, testToken, fixed("chat-a", "chat-b"), f.srv.Client()).Send(context.Background(), "Web ELC có sự cố")
	if err != nil {
		t.Fatal(err)
	}
	calls := f.got()
	if len(calls) != 2 {
		t.Fatalf("got %d requests, want 2", len(calls))
	}
	for i, id := range []string{"chat-a", "chat-b"} {
		c := calls[i]
		if c.Path != "/bot"+testToken+"/sendMessage" || c.Method != http.MethodPost || c.ContentType != "application/json" {
			t.Errorf("request %d: %+v", i, c)
		}
		if c.ChatID != id || c.Text != "Web ELC có sự cố" {
			t.Errorf("request %d: chat_id %q text %q", i, c.ChatID, c.Text)
		}
	}
}

func TestZaloCutsTextTo2000Characters(t *testing.T) {
	f := newFakeZalo(t, nil)
	long := strings.Repeat("đ", 3000)
	if err := NewZaloBot(f.srv.URL, testToken, fixed("c"), f.srv.Client()).Send(context.Background(), long); err != nil {
		t.Fatal(err)
	}
	if n := len([]rune(f.got()[0].Text)); n != 2000 {
		t.Fatalf("sent %d characters, want 2000", n)
	}
}

func TestZaloErrorNeverContainsTheToken(t *testing.T) {
	f := newFakeZalo(t, nil)
	f.srv.Close() // connection refused: net/http puts the whole URL, token included, in that error
	err := NewZaloBot(f.srv.URL, testToken, fixed("c"), http.DefaultClient).Send(context.Background(), "x")
	if err == nil {
		t.Fatal("want an error")
	}
	if strings.Contains(err.Error(), testToken) {
		t.Fatalf("error leaks the token: %v", err)
	}
}

func TestZalo429NamesTheMonthlyQuota(t *testing.T) {
	f := newFakeZalo(t, func(string) (int, string) {
		return http.StatusOK, `{"ok":false,"error_code":429,"description":"Quota exceeded"}`
	})
	err := NewZaloBot(f.srv.URL, testToken, fixed("c"), f.srv.Client()).Send(context.Background(), "x")
	if err == nil || !strings.Contains(err.Error(), "429") || !strings.Contains(err.Error(), "hạn mức") {
		t.Fatalf("got %v, want an error that names 429 and the quota", err)
	}
}

func TestZaloOneRecipientFailingDoesNotStopTheOthers(t *testing.T) {
	f := newFakeZalo(t, func(chatID string) (int, string) {
		if chatID == "chat-not-allowed-12345" {
			return http.StatusOK, `{"ok":false,"error_code":422,"description":"not allowed"}`
		}
		return http.StatusOK, `{"ok":true}`
	})
	err := NewZaloBot(f.srv.URL, testToken, fixed("chat-not-allowed-12345", "chat-good"), f.srv.Client()).Send(context.Background(), "x")
	if err == nil || !strings.Contains(err.Error(), "422") {
		t.Fatalf("got %v, want the 422", err)
	}
	if strings.Contains(err.Error(), "chat-not-allowed-12345") {
		t.Fatalf("error shows the whole chat_id: %v", err)
	}
	if calls := f.got(); len(calls) != 2 || calls[1].ChatID != "chat-good" {
		t.Fatalf("the second recipient was not tried: %+v", calls)
	}
}

func TestZaloAnswerThatIsNotJSONIsAnError(t *testing.T) {
	f := newFakeZalo(t, func(string) (int, string) { return http.StatusBadGateway, "<html>bad gateway</html>" })
	err := NewZaloBot(f.srv.URL, testToken, fixed("c"), f.srv.Client()).Send(context.Background(), "x")
	if err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("got %v, want an error naming 502", err)
	}
}

func TestZaloRecipientsErrorIsReturnedAndNothingIsSent(t *testing.T) {
	f := newFakeZalo(t, nil)
	boom := errors.New("database is down")
	to := func(context.Context) ([]string, error) { return nil, boom }
	err := NewZaloBot(f.srv.URL, testToken, to, f.srv.Client()).Send(context.Background(), "x")
	if !errors.Is(err, boom) {
		t.Fatalf("got %v, want the recipients error", err)
	}
	if n := len(f.got()); n != 0 {
		t.Fatalf("sent %d requests without recipients", n)
	}
}

func TestZaloWithNoRecipientsSaysSoInsteadOfSilentlyDoingNothing(t *testing.T) {
	f := newFakeZalo(t, nil)
	err := NewZaloBot(f.srv.URL, testToken, fixed(), f.srv.Client()).Send(context.Background(), "x")
	if err == nil || !strings.Contains(err.Error(), "không có người nhận") {
		t.Fatalf("got %v, want an error that says there is nobody to send to", err)
	}
}

func TestZaloSlowChatDoesNotCostTheOnesAfterIt(t *testing.T) {
	f := newFakeZaloHangOn(t, "chat-slow")
	ch := NewZaloBot(f.srv.URL, testToken, fixed("chat-slow", "chat-b", "chat-c"), f.srv.Client()).(*zaloBot)
	ch.perRecipient = 50 * time.Millisecond
	err := ch.Send(context.Background(), "x")
	if err == nil {
		t.Fatal("the slow chat should be reported")
	}
	got := map[string]bool{}
	for _, c := range f.got() {
		got[c.ChatID] = true
	}
	if !got["chat-b"] || !got["chat-c"] {
		t.Errorf("later chats were lost: %v", got)
	}
}

func TestZaloBudgetCoversEveryRecipientAndNeverZero(t *testing.T) {
	ch := NewZaloBot("http://x", testToken, fixed(), nil).(*zaloBot)
	if b := ch.Budget(); b < time.Duration(zaloMaxRecipients)*ch.perRecipient {
		t.Errorf("budget %v is below %d recipients at %v", b, zaloMaxRecipients, ch.perRecipient)
	}
}

// newFakeZaloHangOn answers every chat at once except one, which it holds until the caller gives up.
func newFakeZaloHangOn(t *testing.T, hang string) *fakeZalo {
	t.Helper()
	f := &fakeZalo{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var in struct {
			ChatID string `json:"chat_id"`
		}
		_ = json.Unmarshal(raw, &in)
		f.mu.Lock()
		f.calls = append(f.calls, sent{ChatID: in.ChatID})
		f.mu.Unlock()
		if in.ChatID == hang {
			<-r.Context().Done()
			return
		}
		_, _ = io.WriteString(w, `{"ok":true,"result":{}}`)
	}))
	t.Cleanup(f.srv.Close)
	return f
}
