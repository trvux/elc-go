package infrastructure

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/u-huey/elc-go/internal/auth/domain"
	"github.com/u-huey/elc-go/internal/platform/zalobot"
)

const adapterToken = "SECRET-TOKEN-123"

func TestZaloBotAdapterMapsUpdatesAnd408(t *testing.T) {
	body := `{"ok":true,"result":{"event_name":"message.text.received","message":{"from":{"display_name":"An"},"chat":{"id":"c1"},"text":"hi"}}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) }))
	defer srv.Close()
	bot := NewZaloBot(zalobot.New(srv.URL, adapterToken, srv.Client()))
	ups, err := bot.GetUpdates(context.Background(), 1)
	if err != nil || len(ups) != 1 || ups[0] != (domain.ZaloUpdate{ChatID: "c1", SenderName: "An", Text: "hi"}) {
		t.Fatalf("got %+v, %v", ups, err)
	}
	body = `{"ok":false,"error_code":408}`
	if _, err := bot.GetUpdates(context.Background(), 1); !errors.Is(err, domain.ErrZaloNoUpdates) {
		t.Fatalf("got %v, want ErrZaloNoUpdates", err)
	}
}

func TestZaloBotAdapterErrorNeverContainsTheToken(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	bot := NewZaloBot(zalobot.New(srv.URL, adapterToken, http.DefaultClient))
	_, err1 := bot.GetUpdates(context.Background(), 1)
	err2 := bot.SendMessage(context.Background(), "c", "x")
	for _, err := range []error{err1, err2} {
		if err == nil || strings.Contains(err.Error(), adapterToken) {
			t.Errorf("got %v, want an error without the token", err)
		}
	}
}

// A Zalo failure is told apart from a database failure by its type, so the HTTP layer can answer
// "Zalo is the problem" without echoing database text.
func TestZaloBotAdapterMarksZaloFailuresAndKeepsTheQuotaMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"ok":false,"error_code":429,"description":"quota exceeded"}`))
	}))
	defer srv.Close()
	bot := NewZaloBot(zalobot.New(srv.URL, adapterToken, srv.Client()))
	_, err1 := bot.GetUpdates(context.Background(), 1)
	err2 := bot.SendMessage(context.Background(), "c", "x")
	for _, err := range []error{err1, err2} {
		var zerr *domain.ZaloAPIError
		if !errors.As(err, &zerr) || !strings.Contains(err.Error(), "hạn mức") || strings.Contains(err.Error(), adapterToken) {
			t.Errorf("got %v, want a ZaloAPIError naming the quota, without the token", err)
		}
	}
}
