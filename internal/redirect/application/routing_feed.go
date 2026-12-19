package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sync"
	"time"

	"github.com/u-huey/elc-go/internal/redirect/domain"
)

// Snapshot is the whole routing table at one moment.
type Snapshot struct {
	Version string `json:"version"`
	domain.RouteTable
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

	mu        sync.Mutex
	current   *Snapshot
	subs      map[chan Snapshot]*subscriber
	closed    bool
	health    *healthWatch // nil until WatchHealth
	lastSub   time.Time    // when the subscribers last changed
	staleGone bool         // a web app that held an old table left, and nobody has confirmed the current one since
}

func NewRoutingFeed(src RoutingSource, l ChangeListener, retry time.Duration, onError func(error)) *RoutingFeed {
	return &RoutingFeed{readTimeout: 5 * time.Second, source: src, listener: l, retry: retry, onError: onError, subs: map[chan Snapshot]*subscriber{}}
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
		f.readOK(false)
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
	f.readOK(true)
	f.publish(domain.BuildRouteTable(rows))
}

func (f *RoutingFeed) publish(table domain.RouteTable) {
	body, err := json.Marshal(table)
	if err != nil {
		f.onError(err)
		return
	}
	sum := sha256.Sum256(body)
	next := Snapshot{Version: hex.EncodeToString(sum[:])[:12], RouteTable: table}

	f.mu.Lock()
	defer f.mu.Unlock()
	if f.current != nil && f.current.Version == next.Version {
		return
	}
	f.current = &next
	defer f.evalLocked()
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
	ch, _, cancel := f.SubscribeHolding("")
	return ch, cancel
}

// SubscribeHolding is Subscribe for a web app that says which table version it already holds
// (have; anything that is not a version is ignored). The returned held is for the stream to call
// when it knows the web app got a version: it sent it and the next heartbeat went through.
func (f *RoutingFeed) SubscribeHolding(have string) (tables <-chan Snapshot, held func(version string), cancel func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ch := make(chan Snapshot, 1)
	if f.closed {
		close(ch)
		return ch, func(string) {}, func() {}
	}
	sub := &subscriber{}
	if versionPattern.MatchString(have) {
		sub.held = have
	}
	if f.current != nil {
		ch <- *f.current
		if sub.held == f.current.Version {
			f.staleGone = false
		}
	}
	f.subs[ch] = sub
	f.lastSub = time.Now()
	f.evalLocked()
	held = func(version string) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if _, ok := f.subs[ch]; !ok {
			return
		}
		sub.held = version
		if f.current != nil && version == f.current.Version {
			f.staleGone = false
		}
		f.evalLocked()
	}
	return ch, held, func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		if _, ok := f.subs[ch]; ok {
			delete(f.subs, ch)
			close(ch)
			if f.current != nil && sub.held != f.current.Version {
				f.staleGone = true
			}
			f.lastSub = time.Now()
			f.evalLocked()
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
	if f.health != nil { // shutting down is not an incident, and not a recovery either
		f.health.stop()
	}
}
