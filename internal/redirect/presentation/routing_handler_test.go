package presentation

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/u-huey/elc-go/internal/platform/httpserver"
	"github.com/u-huey/elc-go/internal/redirect/application"
	"github.com/u-huey/elc-go/internal/redirect/domain"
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

// newStream serves a feed whose heartbeat is too long to show up unless a test asks.
func newStream(t *testing.T) *stream { return newBeatingStream(t, time.Hour, time.Second) }

func newBeatingStream(t *testing.T, heartbeat, writeTimeout time.Duration) *stream {
	t.Helper()
	s := &stream{rows: make(routingRows, 4), change: make(changes), done: make(chan struct{}, 4)}
	s.feed = application.NewRoutingFeed(s.rows, s.change, time.Second, func(error) {})
	r := httpserver.New(zap.NewNop())
	RegisterRoutingRoutes(r, s.feed, heartbeat, writeTimeout)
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
	return s.openAt(t, "/routing-stream")
}

func (s *stream) openAt(t *testing.T, path string) (*http.Response, *bufio.Reader, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.server.URL+path, nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res, bufio.NewReader(res.Body), cancel
}

// readBlock reads up to the next blank line.
func readBlock(t *testing.T, r *bufio.Reader) []string {
	t.Helper()
	var lines []string
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("read: %v (got %q)", err, lines)
		}
		if line == "\n" {
			return lines
		}
		lines = append(lines, strings.TrimSuffix(line, "\n"))
	}
}

// readEvent returns the next table, skipping heartbeats.
func readEvent(t *testing.T, r *bufio.Reader) application.Snapshot {
	t.Helper()
	lines := readBlock(t, r)
	for len(lines) == 1 && strings.HasPrefix(lines[0], ":") {
		lines = readBlock(t, r)
	}
	if len(lines) != 2 || lines[0] != "event: table" || !strings.HasPrefix(lines[1], "data: ") {
		t.Fatalf("not a table event: %q", lines)
	}
	var snap application.Snapshot
	if err := json.Unmarshal([]byte(strings.TrimPrefix(lines[1], "data: ")), &snap); err != nil {
		t.Fatal(err)
	}
	return snap
}

func wantBeats(t *testing.T, r *bufio.Reader, count int) {
	t.Helper()
	for range count {
		if lines := readBlock(t, r); len(lines) != 1 || lines[0] != ": ping" {
			t.Fatalf("not a heartbeat: %q", lines)
		}
	}
}

// Beats keep coming long after the write timeout: the deadline is per write.
func TestStreamBeatsWhileNothingChanges(t *testing.T) {
	s := newBeatingStream(t, 20*time.Millisecond, 50*time.Millisecond)
	_, body, _ := s.open(t)
	readEvent(t, body)
	wantBeats(t, body, 8)
}

func TestStreamBeatsWhileAReadHangs(t *testing.T) {
	s := newBeatingStream(t, 20*time.Millisecond, time.Second)
	_, body, _ := s.open(t)
	readEvent(t, body)
	s.change <- struct{}{} // no rows queued: the read does not return
	wantBeats(t, body, 5)
	s.rows <- row("/a", "/two")
	if next := readEvent(t, body); next.Redirects[0].To != "/two" {
		t.Fatalf("table %+v", next)
	}
}

// stuckWriter is a client that stopped reading: a write returns only at its deadline.
type stuckWriter struct {
	header   http.Header
	deadline time.Time
}

func (w *stuckWriter) Header() http.Header { return w.header }
func (w *stuckWriter) WriteHeader(int)     {}
func (w *stuckWriter) FlushError() error   { return nil }
func (w *stuckWriter) SetWriteDeadline(d time.Time) error {
	w.deadline = d
	return nil
}
func (w *stuckWriter) Write([]byte) (int, error) {
	if w.deadline.IsZero() {
		select {} // no deadline: blocks for ever
	}
	time.Sleep(time.Until(w.deadline))
	return 0, os.ErrDeadlineExceeded
}

func TestStreamDropsAClientThatStopsReading(t *testing.T) {
	s := newStream(t)
	returned := make(chan struct{})
	go func() {
		routingStream(s.feed, time.Hour, 30*time.Millisecond)(
			&stuckWriter{header: http.Header{}}, httptest.NewRequest(http.MethodGet, "/routing-stream", nil))
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(2 * time.Second):
		t.Fatal("handler still blocked on a client that stopped reading")
	}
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

func TestStreamSendsTheTableWhateverHaveSays(t *testing.T) {
	for _, have := range []string{"", "?have=", "?have=not-a-version", "?have=aaaaaaaaaaaa", "?have=%zz"} {
		s := newStream(t)
		_, body, _ := s.openAt(t, "/routing-stream"+have)
		if snap := readEvent(t, body); snap.Version == "" {
			t.Errorf("have %q: no table", have)
		}
	}
}

// A web app that got the new table and keeps its connection through a heartbeat is not stale.
func TestAnAppThatReceivedTheNewTableAndStaysIsNotReportedStale(t *testing.T) {
	s := newBeatingStream(t, 20*time.Millisecond, time.Second)
	reports := make(chan string, 16)
	s.feed.WatchHealth(context.Background(), 150*time.Millisecond, func(key string, down bool, _ string) {
		if down {
			reports <- key
		}
	})
	_, body, _ := s.open(t)
	readEvent(t, body)
	s.rows <- row("/a", "/two")
	s.change <- struct{}{}
	if snap := readEvent(t, body); snap.Redirects[0].To != "/two" {
		t.Fatalf("got %+v", snap)
	}
	deadline := time.After(600 * time.Millisecond)
	for {
		select {
		case key := <-reports:
			t.Fatalf("reported %s", key)
		case <-deadline:
			return
		default:
			readBlock(t, body) // keep reading the beats
		}
	}
}
