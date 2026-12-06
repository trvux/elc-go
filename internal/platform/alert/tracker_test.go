package alert

import (
	"testing"
	"time"
)

var start = time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)

func at(seconds int) time.Time { return start.Add(time.Duration(seconds) * time.Second) }

func expect(t *testing.T, got, want Transition, step string) {
	t.Helper()
	if got != want {
		t.Fatalf("%s: got %v, want %v", step, got, want)
	}
}

func TestTrackerOpensOnceWhileDown(t *testing.T) {
	tr := NewTracker(60 * time.Second)
	expect(t, tr.Observe("k", true, at(0)), Opened, "first down")
	for _, s := range []int{1, 30, 300} {
		expect(t, tr.Observe("k", true, at(s)), None, "still down")
	}
}

func TestTrackerResolvesOnlyAfterItStaysUpForSettle(t *testing.T) {
	tr := NewTracker(60 * time.Second)
	expect(t, tr.Observe("k", true, at(0)), Opened, "down")
	expect(t, tr.Observe("k", false, at(10)), None, "up, not settled")
	expect(t, tr.Observe("k", false, at(69)), None, "up 59s")
	expect(t, tr.Observe("k", false, at(70)), Resolved, "up 60s")
	expect(t, tr.Observe("k", false, at(80)), None, "already resolved")
}

func TestTrackerBlipUpThenDownDoesNotResolveNorOpenTwice(t *testing.T) {
	tr := NewTracker(60 * time.Second)
	expect(t, tr.Observe("k", true, at(0)), Opened, "down")
	expect(t, tr.Observe("k", false, at(10)), None, "blip up")
	expect(t, tr.Observe("k", true, at(20)), None, "down again, same incident")
	expect(t, tr.Observe("k", false, at(30)), None, "up again")
	expect(t, tr.Observe("k", false, at(89)), None, "59s after the second up")
	expect(t, tr.Observe("k", false, at(90)), Resolved, "60s after the second up")
}

func TestTrackerKeysAreIndependent(t *testing.T) {
	tr := NewTracker(60 * time.Second)
	expect(t, tr.Observe("a", true, at(0)), Opened, "a down")
	expect(t, tr.Observe("b", true, at(0)), Opened, "b down")
	expect(t, tr.Observe("a", false, at(1)), None, "a up")
	expect(t, tr.Observe("a", false, at(61)), Resolved, "a settled")
	expect(t, tr.Observe("b", false, at(62)), None, "b only just came up")
}

func TestTrackerUpWithoutAnIncidentIsNone(t *testing.T) {
	tr := NewTracker(60 * time.Second)
	expect(t, tr.Observe("k", false, at(0)), None, "up, nothing open")
}

func TestTrackerOpensAtMostThreeTimesPerHour(t *testing.T) {
	tr := NewTracker(60 * time.Second)
	cycle := func(from int, wantOpen, wantResolve Transition) {
		t.Helper()
		expect(t, tr.Observe("k", true, at(from)), wantOpen, "down")
		expect(t, tr.Observe("k", false, at(from+10)), None, "up")
		expect(t, tr.Observe("k", false, at(from+80)), wantResolve, "settled")
	}
	cycle(0, Opened, Resolved)
	cycle(600, Opened, Resolved)
	// The third in the hour says it is flapping, so the reader knows why the next ones stay quiet.
	cycle(1200, OpenedFlapping, Resolved)
	// The fourth is silent, and so is its recovery.
	cycle(1800, None, None)
	// An hour after the first one, there is room again.
	cycle(4300, Opened, Resolved)
}

func TestTrackerAnnouncesAMutedIncidentAgainWhenItGoesOnPastTheHour(t *testing.T) {
	tr := NewTracker(60 * time.Second)
	for _, from := range []int{0, 600, 1200} {
		tr.Observe("k", true, at(from))
		tr.Observe("k", false, at(from+10))
		tr.Observe("k", false, at(from+80))
	}
	expect(t, tr.Observe("k", true, at(1800)), None, "fourth open of the hour is muted")
	expect(t, tr.Observe("k", true, at(3000)), None, "still muted inside the hour")
	// An hour after the first open there is room again, and the outage is still going. It is the
	// third open inside an hour (600, 1200, 3601), so it carries the flapping note.
	expect(t, tr.Observe("k", true, at(3601)), OpenedFlapping, "announced again")
	expect(t, tr.Observe("k", false, at(3700)), None, "up, not settled")
	expect(t, tr.Observe("k", false, at(3761)), Resolved, "its recovery is announced too")
}
