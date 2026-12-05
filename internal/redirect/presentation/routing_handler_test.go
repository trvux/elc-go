package presentation

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/trvux/elc-go/internal/platform/httpserver"
	"github.com/trvux/elc-go/internal/redirect/application"
	"github.com/trvux/elc-go/internal/redirect/domain"
)

type routingRows chan []domain.RouteRow

func (c routingRows) RoutingRows(context.Context) ([]domain.RouteRow, error) { return <-c, nil }

type changes chan struct{}

func (c changes) Listen(ctx context.Context, onChange func()) error {
	for {
		onChange()
		select {
		case <-c:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

type stream struct {
	server *httptest.Server
	feed   *application.RoutingFeed
	rows   routingRows
	change changes
	done   chan struct{} // one value per finished request
}

func row(from, to string) []domain.RouteRow {
	return []domain.RouteRow{{Path: from, Status: domain.StatusRedirect, Target: to}}
}

func newStream(t *testing.T) *stream {
	t.Helper()
	s := &stream{rows: make(routingRows, 4), change: make(changes), done: make(chan struct{}, 4)}
	s.feed = application.NewRoutingFeed(s.rows, s.change, time.Second, func(error) {})
	r := httpserver.New(zap.NewNop())
	RegisterRoutingRoutes(r, s.feed)
	s.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.ServeHTTP(w, req)
		s.done <- struct{}{}
	}))
	ctx, cancel := context.WithCancel(context.Background())
	// Cleanups run last first: stop the feed, then the server, which waits for handlers.
	t.Cleanup(s.server.Close)
	t.Cleanup(func() { s.feed.Close(); cancel() })
	s.rows <- row("/a\"b\nc", "/one")
	go s.feed.Run(ctx)
	return s
}

func (s *stream) open(t *testing.T) (*http.Response, *bufio.Reader, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.server.URL+"/routing-stream", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res, bufio.NewReader(res.Body), cancel
}

func readEvent(t *testing.T, r *bufio.Reader) application.Snapshot {
	t.Helper()
	var lines []string
	for range 3 {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("read: %v (got %q)", err, lines)
		}
		lines = append(lines, strings.TrimSuffix(line, "\n"))
	}
	data, ok := strings.CutPrefix(lines[1], "data: ")
	if lines[0] != "event: table" || !ok || lines[2] != "" {
		t.Fatalf("not a table event: %q", lines)
	}
	var snap application.Snapshot
	if err := json.Unmarshal([]byte(data), &snap); err != nil {
		t.Fatal(err)
	}
	return snap
}

func TestStreamSendsTableThenUpdate(t *testing.T) {
	s := newStream(t)
	res, body, _ := s.open(t)
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "text/event-stream" ||
		res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("status %d, headers %v", res.StatusCode, res.Header)
	}
	first := readEvent(t, body)
	if len(first.Redirects) != 1 || first.Redirects[0] != (domain.RouteRedirect{From: "/a\"b\nc", To: "/one"}) {
		t.Fatalf("first table %+v", first)
	}
	s.rows <- row("/a", "/two")
	s.change <- struct{}{}
	if second := readEvent(t, body); second.Redirects[0].To != "/two" {
		t.Fatalf("second table %+v", second)
	}
}

func TestStreamEndsWhenFeedCloses(t *testing.T) {
	s := newStream(t)
	_, body, _ := s.open(t)
	readEvent(t, body)
	s.feed.Close()
	if _, err := body.ReadString('\n'); err == nil || err.Error() != "EOF" {
		t.Fatalf("stream did not end cleanly: %v", err)
	}
}

func TestStreamClientDisconnectUnsubscribes(t *testing.T) {
	s := newStream(t)
	_, body, cancel := s.open(t)
	readEvent(t, body)
	cancel()
	select {
	case <-s.done:
	case <-time.After(2 * time.Second):
		t.Fatal("handler still running after the client left")
	}
}
