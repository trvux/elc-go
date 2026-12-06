// Package alert tells people when something is wrong, by Zalo and by email.
//
// A Tracker decides whether a report is news (an incident starting, or ending for good); a
// Notifier sends the news to every channel. Nothing here knows what an incident is about.
package alert

import (
	"sync"
	"time"
)

// Transition is what an observation means for the people who get alerts.
type Transition int

const (
	// None: nothing to say.
	None Transition = iota
	// Opened: the incident has just started.
	Opened
	// OpenedFlapping: it started, and it is the last one this key may announce this hour.
	OpenedFlapping
	// Resolved: it has been fine for long enough to call it over.
	Resolved
)

// maxOpensPerHour keeps a flapping check from using up the monthly Zalo quota.
const (
	maxOpensPerHour = 3
	flapWindow      = time.Hour
)

type incident struct {
	active  bool
	muted   bool      // opened over the limit, so its end is not announced either
	upSince time.Time // zero while down
	opens   []time.Time
}

// Tracker remembers, per key, whether an incident is open. It sends one "down" when it starts
// and one "up" when it has stayed up for `settle`, and nothing in between.
// State lives in memory: a restart forgets it, so an incident still going is announced again.
type Tracker struct {
	settle time.Duration
	mu     sync.Mutex
	state  map[string]*incident
}

func NewTracker(settle time.Duration) *Tracker {
	return &Tracker{settle: settle, state: map[string]*incident{}}
}

// Observe records the state of one key at time `at` and says whether anyone needs telling.
// Time comes from the caller so tests need no sleeping.
func (t *Tracker) Observe(key string, down bool, at time.Time) Transition {
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.state[key]
	if st == nil {
		st = &incident{}
		t.state[key] = st
	}

	if down {
		st.upSince = time.Time{}
		if st.active && !st.muted {
			return None
		}
		// Either a new incident, or one that was kept quiet and is still going: it speaks as
		// soon as the hour has made room, instead of staying silent however long it lasts.
		st.opens = recent(st.opens, at)
		if len(st.opens) >= maxOpensPerHour {
			st.active, st.muted = true, true
			return None
		}
		st.active, st.muted = true, false
		st.opens = append(st.opens, at)
		if len(st.opens) == maxOpensPerHour {
			return OpenedFlapping
		}
		return Opened
	}

	if !st.active {
		return None
	}
	if st.upSince.IsZero() {
		st.upSince = at
	}
	if at.Sub(st.upSince) < t.settle {
		return None
	}
	muted := st.muted
	st.active, st.muted, st.upSince = false, false, time.Time{}
	if muted {
		return None
	}
	return Resolved
}

// recent keeps the opens that still count against the hourly limit.
func recent(opens []time.Time, now time.Time) []time.Time {
	kept := opens[:0]
	for _, o := range opens {
		if now.Sub(o) < flapWindow {
			kept = append(kept, o)
		}
	}
	return kept
}
