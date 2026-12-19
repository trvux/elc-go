package application

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/u-huey/elc-go/internal/redirect/domain"
)

const grace = 40 * time.Millisecond

type report struct {
	key  string
	down bool
}

type watched struct {
	feed *RoutingFeed
	got  chan report
	src  *fakeRouting
}

// watch makes a feed that is not listening to a database: tests publish tables by hand.
func watch(t *testing.T) *watched {
	t.Helper()
	w := &watched{got: make(chan report, 64), src: &fakeRouting{}}
	w.feed = NewRoutingFeed(w.src, nil, time.Hour, func(error) {})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	w.feed.WatchHealth(ctx, grace, func(key string, down bool, _ string) { w.got <- report{key, down} })
	return w
}

func (w *watched) table(target string) {
	w.feed.publish(domain.RouteTable{Redirects: []domain.RouteRedirect{{From: "/a", To: target}}, Live: []string{}, Gone: []string{}})
}

func (w *watched) version() string { return w.feed.current.Version }

// next waits for a report about key; reports about other keys are skipped.
func (w *watched) next(t *testing.T, key string) report {
	t.Helper()
	deadline := time.After(40 * grace)
	for {
		select {
		case r := <-w.got:
			if r.key == key {
				return r
			}
		case <-deadline:
			t.Fatalf("no report about %s", key)
		}
	}
}

// quiet fails if a report about key arrives within several graces.
func (w *watched) quiet(t *testing.T, key string) {
	t.Helper()
	deadline := time.After(5 * grace)
	for {
		select {
		case r := <-w.got:
			if r.key == key {
				t.Fatalf("unexpected report %+v", r)
			}
		case <-deadline:
			return
		}
	}
}

func TestNoSubscriberForGraceReportsNextMissing(t *testing.T) {
	w := watch(t)
	if r := w.next(t, KeyNextMissing); !r.down {
		t.Fatalf("got %+v, want down", r)
	}
}

func TestASubscriberArrivingBeforeGraceCancelsNextMissing(t *testing.T) {
	w := watch(t)
	time.Sleep(grace / 4)
	_, _, cancel := w.feed.SubscribeHolding("")
	defer cancel()
	w.quiet(t, KeyNextMissing)
}

func TestNextMissingRecoversWhenASubscriberComes(t *testing.T) {
	w := watch(t)
	w.next(t, KeyNextMissing)
	_, _, cancel := w.feed.SubscribeHolding("")
	defer cancel()
	if r := w.next(t, KeyNextMissing); r.down {
		t.Fatalf("got %+v, want recovery", r)
	}
}

func TestSubscriberHoldingAnOldVersionForGraceReportsNextStale(t *testing.T) {
	w := watch(t)
	_, held, cancel := w.feed.SubscribeHolding("")
	defer cancel()
	w.table("/one")
	held(w.version())
	w.table("/two") // the subscriber never confirms this one
	if r := w.next(t, KeyNextStale); !r.down {
		t.Fatalf("got %+v, want down", r)
	}
}

func TestTwoSubscribersOneStaleReportsNextStale(t *testing.T) {
	w := watch(t)
	_, heldA, cancelA := w.feed.SubscribeHolding("")
	defer cancelA()
	_, _, cancelB := w.feed.SubscribeHolding("")
	defer cancelB()
	w.table("/one")
	heldA(w.version()) // B holds nothing it confirmed
	if r := w.next(t, KeyNextStale); !r.down {
		t.Fatalf("got %+v, want down", r)
	}
}

func TestASubscriberThatConfirmsTheNewTableIsNotStale(t *testing.T) {
	w := watch(t)
	_, held, cancel := w.feed.SubscribeHolding("")
	defer cancel()
	w.table("/one")
	held(w.version())
	w.table("/two")
	held(w.version())
	w.quiet(t, KeyNextStale)
}

func TestNoCurrentTableYetIsNotStale(t *testing.T) {
	w := watch(t)
	_, _, cancel := w.feed.SubscribeHolding("")
	defer cancel()
	w.quiet(t, KeyNextStale)
}

func TestASubscriberThatDropsAfterEachTableAndReconnectsWithTheOldOneIsStale(t *testing.T) {
	w := watch(t)
	w.table("/one")
	old := w.version()
	_, _, c := w.feed.SubscribeHolding(old)
	w.table("/two")
	c() // drops before it could confirm /two
	stop := time.After(6 * grace)
	for {
		_, _, c := w.feed.SubscribeHolding(old) // and comes back still holding /one
		time.Sleep(grace / 8)
		c()
		select {
		case r := <-w.got:
			if r.key == KeyNextStale && r.down {
				return
			}
		case <-stop:
			t.Fatal("never reported next_stale")
		default:
		}
	}
}

func TestHaveThatIsNotAVersionIsIgnored(t *testing.T) {
	w := watch(t)
	w.table("/one")
	_, _, cancel := w.feed.SubscribeHolding("not-a-version")
	defer cancel()
	w.feed.mu.Lock()
	for _, s := range w.feed.subs {
		if s.held != "" {
			t.Errorf("held %q, want nothing", s.held)
		}
	}
	w.feed.mu.Unlock()
}

func TestReadsFailingForGraceReportGoReadAndOneSuccessClearsIt(t *testing.T) {
	w := watch(t)
	_, _, cancel := w.feed.SubscribeHolding("")
	defer cancel()
	w.src.set("/one", errors.New("db down"))
	ctx := context.Background()
	for i := 0; i < 4; i++ {
		w.feed.reload(ctx)
		time.Sleep(grace / 2)
	}
	if r := w.next(t, KeyGoRead); !r.down {
		t.Fatalf("got %+v, want down", r)
	}
	w.src.set("/one", nil)
	w.feed.reload(ctx)
	if r := w.next(t, KeyGoRead); r.down {
		t.Fatalf("got %+v, want recovery", r)
	}
}

func TestHealthTextSaysGoJustRestartedOnlyEarly(t *testing.T) {
	early := HealthText(KeyNextStale, true, time.Minute)
	late := HealthText(KeyNextStale, true, time.Hour)
	if !strings.Contains(early, "Go vừa khởi động lại") || strings.Contains(late, "Go vừa khởi động lại") {
		t.Fatalf("early %q late %q", early, late)
	}
	for _, key := range []string{KeyNextMissing, KeyNextStale, KeyGoRead} {
		if !strings.Contains(HealthText(key, false, time.Hour), "hồi phục") {
			t.Errorf("%s: recovery text missing", key)
		}
		if HealthText(key, true, time.Hour) == "" {
			t.Errorf("%s: no text", key)
		}
	}
}

func TestShuttingDownIsNotAnIncident(t *testing.T) {
	w := watch(t)
	time.Sleep(grace / 2) // next_missing is already waiting
	w.feed.Close()
	w.quiet(t, KeyNextMissing)
}

func TestShuttingDownAfterAnAlertDoesNotSendARecovery(t *testing.T) {
	w := watch(t)
	if r := w.next(t, KeyNextMissing); !r.down {
		t.Fatalf("got %+v, want down", r)
	}
	w.feed.Close()
	w.quiet(t, KeyNextMissing)
}

func TestAReadSucceedingAfterCloseReportsNothing(t *testing.T) {
	w := watch(t)
	_, _, cancel := w.feed.SubscribeHolding("")
	defer cancel()
	w.src.set("/one", errors.New("db down"))
	for i := 0; i < 4; i++ {
		w.feed.reload(context.Background())
		time.Sleep(grace / 2)
	}
	w.next(t, KeyGoRead) // down reported
	w.feed.Close()
	w.src.set("/one", nil)
	w.feed.reload(context.Background()) // a read that finishes while Go shuts down
	w.quiet(t, KeyGoRead)
}

func TestBadGoodBadFastReportsDownOnlyAfterAFullGrace(t *testing.T) {
	w := watch(t)
	if r := w.next(t, KeyNextMissing); !r.down { // nobody listens: reported down
		t.Fatalf("got %+v, want down", r)
	}
	_, _, c := w.feed.SubscribeHolding("") // good (a recovery goes out)
	c()                                    // bad again at once: a fresh grace must start
	start := time.Now()
	for {
		r := w.next(t, KeyNextMissing)
		if r.down {
			break
		}
	}
	if since := time.Since(start); since < grace-grace/4 {
		t.Fatalf("down reported %v after going bad, before a full grace (%v)", since, grace)
	}
}
