package application

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/u-huey/elc-go/internal/redirect/domain"
)

type fakeRouting struct {
	mu   sync.Mutex
	rows []domain.RouteRow
	err  error
}

func (f *fakeRouting) RoutingRows(context.Context) ([]domain.RouteRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rows, f.err
}

func (f *fakeRouting) set(target string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rows, f.err = []domain.RouteRow{{Path: "/a", Status: domain.StatusRedirect, Target: target}}, err
}

// fakeListener calls onChange when told to, and drops its connection on demand.
type fakeListener struct {
	change, drop chan struct{}
	handled      chan struct{}
}

func (l *fakeListener) Listen(ctx context.Context, onChange func()) error {
	for {
		onChange()
		l.handled <- struct{}{}
		select {
		case <-l.change:
		case <-l.drop:
			return errors.New("connection lost")
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

type harness struct {
	src    *fakeRouting
	l      *fakeListener
	feed   *RoutingFeed
	errors chan error
}

// start runs a feed whose first table points /a at /one.
func start(t *testing.T) *harness {
	t.Helper()
	h := &harness{
		src:    &fakeRouting{},
		l:      &fakeListener{change: make(chan struct{}), drop: make(chan struct{}), handled: make(chan struct{}, 16)},
		errors: make(chan error, 16),
	}
	h.src.set("/one", nil)
	h.feed = NewRoutingFeed(h.src, h.l, time.Millisecond, func(err error) {
		select {
		case h.errors <- err:
		default:
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go h.feed.Run(ctx)
	h.waitHandled(t)
	return h
}

func (h *harness) waitHandled(t *testing.T) {
	t.Helper()
	select {
	case <-h.l.handled:
	case <-time.After(time.Second):
		t.Fatal("change was not handled")
	}
}

func (h *harness) change(t *testing.T, target string, err error) {
	t.Helper()
	h.src.set(target, err)
	h.l.change <- struct{}{}
	h.waitHandled(t)
}

func receive(t *testing.T, ch <-chan Snapshot, wantTarget string) Snapshot {
	t.Helper()
	select {
	case s, ok := <-ch:
		if !ok || len(s.Redirects) != 1 || s.Redirects[0].To != wantTarget {
			t.Fatalf("got %+v (open=%v), want target %s", s, ok, wantTarget)
		}
		return s
	case <-time.After(time.Second):
		t.Fatalf("no snapshot, want target %s", wantTarget)
		return Snapshot{}
	}
}

func silent(t *testing.T, ch <-chan Snapshot) {
	t.Helper()
	select {
	case s := <-ch:
		t.Fatalf("unexpected snapshot %+v", s)
	default:
	}
}

func TestRoutingNewSubscriberGetsCurrent(t *testing.T) {
	h := start(t)
	ch, cancel := h.feed.Subscribe()
	defer cancel()
	if s := receive(t, ch, "/one"); len(s.Version) != 12 {
		t.Errorf("version %q, want 12 characters", s.Version)
	}
}

func TestRoutingChangeIsPublished(t *testing.T) {
	h := start(t)
	ch, cancel := h.feed.Subscribe()
	defer cancel()
	first := receive(t, ch, "/one")
	h.change(t, "/two", nil)
	if second := receive(t, ch, "/two"); second.Version == first.Version {
		t.Error("version did not change with the table")
	}
}

func TestRoutingUnchangedNotRepublished(t *testing.T) {
	h := start(t)
	ch, cancel := h.feed.Subscribe()
	defer cancel()
	receive(t, ch, "/one")
	h.change(t, "/one", nil)
	silent(t, ch)
}

func TestRoutingSourceErrorKeepsLast(t *testing.T) {
	h := start(t)
	ch, cancel := h.feed.Subscribe()
	defer cancel()
	receive(t, ch, "/one")
	h.change(t, "/two", errors.New("db down"))
	silent(t, ch)
	late, cancelLate := h.feed.Subscribe()
	defer cancelLate()
	receive(t, late, "/one")
	select {
	case <-h.errors:
	default:
		t.Error("onError was not called")
	}
}

func TestRoutingListenerReconnects(t *testing.T) {
	h := start(t)
	ch, cancel := h.feed.Subscribe()
	defer cancel()
	receive(t, ch, "/one")
	h.src.set("/two", nil) // changed while the connection is down: no notification
	h.l.drop <- struct{}{}
	h.waitHandled(t)
	receive(t, ch, "/two")
}

func TestRoutingSlowSubscriberGetsLatest(t *testing.T) {
	h := start(t)
	slow, cancel := h.feed.Subscribe()
	defer cancel()
	h.change(t, "/two", nil)
	h.change(t, "/three", nil)
	receive(t, slow, "/three")
	silent(t, slow)
}

func TestRoutingCancelAndCloseReleaseSubscribers(t *testing.T) {
	h := start(t)
	gone, cancel := h.feed.Subscribe()
	receive(t, gone, "/one")
	cancel()
	cancel() // safe twice
	if _, ok := <-gone; ok {
		t.Error("cancelled channel is still open")
	}
	open, cancelOpen := h.feed.Subscribe()
	receive(t, open, "/one")
	h.feed.Close()
	cancelOpen() // safe after Close
	if _, ok := <-open; ok {
		t.Error("Close left a channel open")
	}
	late, _ := h.feed.Subscribe()
	if _, ok := <-late; ok {
		t.Error("subscribing after Close must return a closed channel")
	}
}

// A failed read with the connection still up gets no further notification.
func TestRoutingFailedReadIsRetried(t *testing.T) {
	h := start(t)
	ch, cancel := h.feed.Subscribe()
	defer cancel()
	receive(t, ch, "/one")
	h.change(t, "/two", errors.New("db down"))
	h.src.set("/two", nil)
	receive(t, ch, "/two")
}

// hangingRouting never answers unless its context ends.
type hangingRouting struct{}

func (hangingRouting) RoutingRows(ctx context.Context) ([]domain.RouteRow, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestRoutingHungReadIsAbandoned(t *testing.T) {
	failed := make(chan error, 1)
	l := &fakeListener{change: make(chan struct{}), drop: make(chan struct{}), handled: make(chan struct{}, 16)}
	feed := NewRoutingFeed(hangingRouting{}, l, time.Hour, func(err error) {
		select {
		case failed <- err:
		default:
		}
	})
	feed.readTimeout = 10 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go feed.Run(ctx)
	select {
	case err := <-failed:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("got %v, want deadline exceeded", err)
		}
	case <-time.After(time.Second):
		t.Fatal("a hung read was never abandoned")
	}
}

func TestRoutingLivePathAloneMakesANewVersion(t *testing.T) {
	h := start(t)
	ch, cancel := h.feed.Subscribe()
	defer cancel()
	first := receive(t, ch, "/one")
	h.src.mu.Lock()
	h.src.rows = append(h.src.rows, domain.RouteRow{Path: "/new", Status: domain.StatusLive})
	h.src.mu.Unlock()
	h.l.change <- struct{}{}
	h.waitHandled(t)
	if second := receive(t, ch, "/one"); second.Version == first.Version || len(second.Live) != 1 {
		t.Fatalf("got %+v after %+v", second, first)
	}
}

// The 0.2 client reads version and redirects[{from,to}]; the new lists sit beside them.
func TestSnapshotJSON(t *testing.T) {
	h := start(t)
	ch, cancel := h.feed.Subscribe()
	defer cancel()
	s := receive(t, ch, "/one")
	body, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"version":"` + s.Version + `","redirects":[{"from":"/a","to":"/one"}],"live":[],"gone":[]}`
	if string(body) != want {
		t.Fatalf("got %s, want %s", body, want)
	}
}
