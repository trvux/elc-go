package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sync"
	"time"

	"github.com/trvux/elc-go/internal/redirect/domain"
)

// Snapshot is the whole routing table at one moment.
type Snapshot struct {
	Version   string                 `json:"version"`
	Redirects []domain.RouteRedirect `json:"redirects"`
}

type RoutingSource interface {
	RoutingRows(context.Context) ([]domain.RouteRow, error)
}

type ChangeListener interface {
	// Listen calls onChange once when it starts listening, then on every change,
	// until the connection is lost or ctx ends.
	Listen(ctx context.Context, onChange func()) error
}

// RoutingFeed keeps the current routing table and hands it to subscribers.
type RoutingFeed struct {
	readTimeout time.Duration
	source      RoutingSource
	listener    ChangeListener
	retry       time.Duration
	onError     func(error)

	loadMu   sync.Mutex // one read at a time, so an older table never overwrites a newer one
	retrying bool       // guarded by loadMu

	mu      sync.Mutex
	current *Snapshot
	subs    map[chan Snapshot]struct{}
	closed  bool
}

func NewRoutingFeed(src RoutingSource, l ChangeListener, retry time.Duration, onError func(error)) *RoutingFeed {
	return &RoutingFeed{readTimeout: 5 * time.Second, source: src, listener: l, retry: retry, onError: onError, subs: map[chan Snapshot]struct{}{}}
}

// Run listens until ctx ends, listening again after a lost connection.
func (f *RoutingFeed) Run(ctx context.Context) {
	for {
		err := f.listener.Listen(ctx, func() { f.reload(ctx) })
		if ctx.Err() != nil {
			return
		}
		f.onError(err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(f.retry):
		}
	}
}

// reload keeps the last table when the read fails and tries again, since no
// further notification may come.
func (f *RoutingFeed) reload(ctx context.Context) {
	f.loadMu.Lock()
	defer f.loadMu.Unlock()
	// A read that hangs would otherwise stop all updates without a word.
	readCtx, cancel := context.WithTimeout(ctx, f.readTimeout)
	defer cancel()
	rows, err := f.source.RoutingRows(readCtx)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		f.onError(err)
		if !f.retrying {
			f.retrying = true
			time.AfterFunc(f.retry, func() {
				f.loadMu.Lock()
				f.retrying = false
				f.loadMu.Unlock()
				if ctx.Err() == nil {
					f.reload(ctx)
				}
			})
		}
		return
	}
	f.publish(domain.FlattenRedirects(rows))
}

func (f *RoutingFeed) publish(redirects []domain.RouteRedirect) {
	body, err := json.Marshal(redirects)
	if err != nil {
		f.onError(err)
		return
	}
	sum := sha256.Sum256(body)
	next := Snapshot{Version: hex.EncodeToString(sum[:])[:12], Redirects: redirects}

	f.mu.Lock()
	defer f.mu.Unlock()
	if f.current != nil && f.current.Version == next.Version {
		return
	}
	f.current = &next
	for ch := range f.subs {
		// Replace what a slow subscriber has not read yet; never block.
		select {
		case <-ch:
		default:
		}
		ch <- next
	}
}

// Subscribe returns a channel holding the latest table not yet read, and a
// function that releases it. The channel is closed on release and by Close.
func (f *RoutingFeed) Subscribe() (<-chan Snapshot, func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ch := make(chan Snapshot, 1)
	if f.closed {
		close(ch)
		return ch, func() {}
	}
	if f.current != nil {
		ch <- *f.current
	}
	f.subs[ch] = struct{}{}
	return ch, func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		if _, ok := f.subs[ch]; ok {
			delete(f.subs, ch)
			close(ch)
		}
	}
}

// Close ends every subscription, so open streams finish at shutdown.
func (f *RoutingFeed) Close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	for ch := range f.subs {
		delete(f.subs, ch)
		close(ch)
	}
}
