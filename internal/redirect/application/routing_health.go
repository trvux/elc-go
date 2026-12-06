package application

import (
	"context"
	"regexp"
	"sync"
	"time"
)

// The three sicknesses of the routing table, as keys for the alert Tracker.
const (
	KeyNextMissing = "routing.next_missing" // no web app is listening to the stream
	KeyNextStale   = "routing.next_stale"   // a web app holds a table older than the current one
	KeyGoRead      = "routing.go_read"      // Go cannot read the table from the database
)

// HealthReporter is told about a key going bad (down) or good again. It may be called twice with
// down=false: once at once and once a grace later, so the alert Tracker sees the key stay up.
type HealthReporter func(key string, down bool, detail string)

var versionPattern = regexp.MustCompile(`^[a-f0-9]{12}$`)

// subscriber is one open stream. held is the table version the web app is known to have.
type subscriber struct{ held string }

// healthWatch turns "this condition has been true for grace" into a report, with one timer per
// key that is cancelled when the condition goes away (no ticker, no polling).
type healthWatch struct {
	grace  time.Duration
	report HealthReporter
	mu     sync.Mutex
	keys   map[string]*healthKey
	closed bool // Go is shutting down: nothing more is reported, not even a recovery
}

type healthKey struct {
	bad      bool
	gen      int  // bumped on every change, so a timer that already fired for an older state does nothing
	reported bool // a down report went out and no recovery has followed
	timer    *time.Timer
}

// set records whether key is bad now. still, if not nil, is asked when the grace is over and may
// veto the report (for a condition that needs a second look at the feed).
func (h *healthWatch) set(key string, bad bool, still func() bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	k := h.keys[key]
	if k == nil {
		k = &healthKey{}
		h.keys[key] = k
	}
	if bad == k.bad {
		return
	}
	k.bad = bad
	k.gen++
	gen := k.gen
	if k.timer != nil {
		k.timer.Stop()
	}
	if bad {
		k.timer = time.AfterFunc(h.grace, func() {
			if still != nil && !still() {
				return
			}
			h.mu.Lock()
			if h.closed || k.gen != gen || !k.bad {
				h.mu.Unlock()
				return
			}
			k.reported = true
			h.report(key, true, "") // under the lock, so Close cannot slip in between; report never blocks
			h.mu.Unlock()
		})
		return
	}
	if !k.reported {
		return
	}
	h.report(key, false, "")
	k.timer = time.AfterFunc(h.grace, func() {
		h.mu.Lock()
		if h.closed || k.gen != gen || k.bad {
			h.mu.Unlock()
			return
		}
		k.reported = false
		h.report(key, false, "")
		h.mu.Unlock()
	})
}

// WatchHealth starts judging the feed: nobody listening, somebody holding an old table, or the
// table unreadable, each for grace in a row, goes to report. Call it once.
func (f *RoutingFeed) WatchHealth(_ context.Context, grace time.Duration, report HealthReporter) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.health = &healthWatch{grace: grace, report: report, keys: map[string]*healthKey{}}
	f.lastSub = time.Now()
	f.evalLocked()
}

// evalLocked re-reads the two conditions that depend on the subscribers. f.mu must be held.
func (f *RoutingFeed) evalLocked() {
	if f.health == nil {
		return
	}
	f.health.set(KeyNextMissing, len(f.subs) == 0 && !f.closed, nil)
	f.health.set(KeyNextStale, f.staleLocked(), f.staleStillApplies)
}

func (f *RoutingFeed) staleLocked() bool {
	if f.current == nil || f.closed {
		return false
	}
	if f.staleGone {
		return true
	}
	for _, s := range f.subs {
		if s.held != f.current.Version {
			return true
		}
	}
	return false
}

// staleStillApplies is the second look when the grace is over. With nobody connected, the
// staleness is only worth a report if somebody was connected a moment ago (a web app that drops
// and comes back with the old table); a feed nobody listens to is next_missing's business.
func (f *RoutingFeed) staleStillApplies() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.staleLocked() && (len(f.subs) > 0 || time.Since(f.lastSub) < f.health.grace)
}

func (f *RoutingFeed) readOK(ok bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.health != nil {
		f.health.set(KeyGoRead, !ok, nil)
	}
}

// HealthText is the Vietnamese message for a key, for people who do not read logs.
func HealthText(key string, down bool, sinceStart time.Duration) string {
	if !down {
		switch key {
		case KeyNextMissing:
			return "Web ELC: đã hồi phục, trang web nối lại được với máy chủ dữ liệu."
		case KeyNextStale:
			return "Web ELC: đã hồi phục, trang web đã nhận bảng URL mới."
		default:
			return "Web ELC: đã hồi phục, máy chủ đọc lại được bảng URL."
		}
	}
	var text string
	switch key {
	case KeyNextMissing:
		text = "Web ELC: trang web không nối tới máy chủ dữ liệu trong 1 phút. Có thể web đang sập, hãy mở thử trang chủ."
	case KeyNextStale:
		text = "Web ELC: trang web không nhận được bảng URL mới trong 1 phút. Khách vẫn xem bình thường (web dùng bảng cũ). Đã báo kỹ thuật."
	default:
		text = "Web ELC: máy chủ không đọc được bảng URL từ database trong 1 phút. Khách vẫn xem bình thường (web dùng bảng cũ). Đã báo kỹ thuật."
	}
	if sinceStart < 2*time.Minute {
		text += "\n(Go vừa khởi động lại, có thể đã báo sự cố này trước đó.)"
	}
	return text
}

// stop ends all watching: timers die and no report, recovery included, goes out afterwards.
func (h *healthWatch) stop() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for _, k := range h.keys {
		if k.timer != nil {
			k.timer.Stop()
		}
	}
}
