package alert

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// fakeChannel records what it is asked to send. block, when set, holds every send until it is closed.
type fakeChannel struct {
	name     string
	err      error
	block    chan struct{}
	hang     bool // wait for the ctx to end, as a hung provider would
	mu       sync.Mutex
	texts    []string
	deadline bool
	ctxErr   error // the ctx's error at the moment the send went through
}

func (f *fakeChannel) Name() string { return f.name }
func (f *fakeChannel) Send(ctx context.Context, text string) error {
	if f.block != nil {
		<-f.block
	}
	if f.hang {
		<-ctx.Done()
		return ctx.Err()
	}
	_, hasDeadline := ctx.Deadline()
	f.mu.Lock()
	f.texts = append(f.texts, text)
	f.deadline = hasDeadline
	f.ctxErr = ctx.Err()
	f.mu.Unlock()
	return f.err
}
func (f *fakeChannel) got() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.texts...)
}

// clock is a time the test moves by hand.
type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newTestNotifier(chs ...Channel) (*Notifier, *clock, *observer.ObservedLogs) {
	core, logs := observer.New(zap.WarnLevel)
	c := &clock{t: start}
	n := NewNotifier(chs, NewTracker(60*time.Second), zap.New(core))
	n.now = c.now
	return n, c, logs
}

func TestNotifierSendsToEveryChannelWhenOneFails(t *testing.T) {
	broken := &fakeChannel{name: "zalo", err: errors.New("429")}
	working := &fakeChannel{name: "email"}
	n, _, logs := newTestNotifier(broken, working)

	n.Report(context.Background(), "routing.next_missing", true, "Web ELC có sự cố")
	n.Wait()

	if got := working.got(); len(got) != 1 || got[0] != "Web ELC có sự cố" {
		t.Fatalf("email got %v", got)
	}
	if logs.Len() != 1 || logs.All()[0].ContextMap()["channel"] != "zalo" {
		t.Fatalf("want one warning naming the zalo channel, got %v", logs.All())
	}
}

func TestNotifierSendsNothingOnARepeatedDown(t *testing.T) {
	ch := &fakeChannel{name: "zalo"}
	n, c, _ := newTestNotifier(ch)
	for range 3 {
		n.Report(context.Background(), "k", true, "hỏng")
		c.advance(10 * time.Second)
	}
	n.Wait()
	if got := ch.got(); len(got) != 1 {
		t.Fatalf("sent %d times, want 1: %v", len(got), got)
	}
}

func TestNotifierSendsTheRecoveryOnlyAfterItSettles(t *testing.T) {
	ch := &fakeChannel{name: "zalo"}
	n, c, _ := newTestNotifier(ch)
	n.Report(context.Background(), "k", true, "hỏng")
	c.advance(5 * time.Second)
	n.Report(context.Background(), "k", false, "đã ổn")
	c.advance(30 * time.Second)
	n.Report(context.Background(), "k", false, "đã ổn")
	n.Wait()
	if got := ch.got(); len(got) != 1 {
		t.Fatalf("recovery came after 30s: %v", got)
	}
	c.advance(31 * time.Second)
	n.Report(context.Background(), "k", false, "đã ổn")
	n.Wait()
	if got := ch.got(); len(got) != 2 || got[1] != "đã ổn" {
		t.Fatalf("got %v", got)
	}
}

func TestNotifierDoesNotBlockTheCaller(t *testing.T) {
	hung := &fakeChannel{name: "zalo", block: make(chan struct{})}
	n, _, _ := newTestNotifier(hung)
	done := make(chan struct{})
	go func() {
		n.Report(context.Background(), "k", true, "hỏng")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Report waited for a hung channel")
	}
	close(hung.block)
	n.Wait()
}

func TestNotifierSendsInTheOrderReportedEvenWhenTheChannelIsSlow(t *testing.T) {
	ch := &fakeChannel{name: "zalo", block: make(chan struct{})}
	n, c, _ := newTestNotifier(ch)
	n.Report(context.Background(), "k", true, "hỏng")
	c.advance(5 * time.Second)
	n.Report(context.Background(), "k", false, "ổn")
	c.advance(61 * time.Second)
	n.Report(context.Background(), "k", false, "ổn")
	close(ch.block) // both are queued behind a channel that has not answered yet
	n.Wait()
	if got := ch.got(); len(got) != 2 || got[0] != "hỏng" || got[1] != "ổn" {
		t.Fatalf("got %v, want hỏng then ổn", got)
	}
}

func TestNotifierGivesUpOnASendThatTakesTooLong(t *testing.T) {
	hung := &fakeChannel{name: "zalo", hang: true}
	n, _, logs := newTestNotifier(hung)
	n.timeout = 30 * time.Millisecond
	n.Report(context.Background(), "k", true, "hỏng")
	n.Wait()
	if logs.Len() != 1 {
		t.Fatalf("want one warning for the send that timed out, got %v", logs.All())
	}
}

func TestNotifierSurvivesAChannelThatPanics(t *testing.T) {
	good := &fakeChannel{name: "email"}
	n, _, _ := newTestNotifier(panicChannel{}, good)
	n.Report(context.Background(), "k", true, "hỏng")
	n.Wait()
	if len(good.got()) != 1 {
		t.Fatal("the other channel was not served")
	}
}

type panicChannel struct{}

func (panicChannel) Name() string                       { return "boom" }
func (panicChannel) Send(context.Context, string) error { panic("provider bug") }

func TestNotifierBoundsEverySendAndKeepsGoingAfterTheCallerCancels(t *testing.T) {
	ch := &fakeChannel{name: "zalo", block: make(chan struct{})}
	n, _, _ := newTestNotifier(ch)
	ctx, cancel := context.WithCancel(context.Background())
	n.Report(ctx, "k", true, "hỏng")
	cancel() // the stream or request that reported it is gone: the alert must still go out
	close(ch.block)
	n.Wait()
	ch.mu.Lock()
	defer ch.mu.Unlock()
	if len(ch.texts) != 1 || !ch.deadline {
		t.Fatalf("sent %v, with a deadline: %v", ch.texts, ch.deadline)
	}
	if ch.ctxErr != nil {
		t.Fatalf("the send saw a cancelled context: %v", ch.ctxErr)
	}
}

func TestNotifierAddsAFlappingNoteOnTheThirdOpenInAnHour(t *testing.T) {
	ch := &fakeChannel{name: "zalo"}
	n, c, _ := newTestNotifier(ch)
	for range 4 {
		n.Report(context.Background(), "k", true, "hỏng")
		c.advance(10 * time.Second)
		n.Report(context.Background(), "k", false, "ổn")
		c.advance(61 * time.Second)
		n.Report(context.Background(), "k", false, "ổn")
		c.advance(10 * time.Second)
	}
	n.Wait()
	got := ch.got()
	// Opens 1 to 3 and their recoveries; the fourth open and its recovery stay quiet.
	if len(got) != 6 {
		t.Fatalf("sent %d messages, want 6: %v", len(got), got)
	}
	if strings.Contains(got[0], "chập chờn") || !strings.Contains(got[4], "chập chờn") {
		t.Fatalf("the flapping note belongs on the third open only: %v", got)
	}
}

func TestNotifierSendsEmailWhenZaloHasNoRecipients(t *testing.T) {
	to := func(context.Context) ([]string, error) { return nil, errors.New("database is down") }
	zalo := NewZaloBot("http://127.0.0.1:1", testToken, to, nil)
	m := &fakeMailer{}
	n, _, logs := newTestNotifier(zalo, NewEmail(m, []string{"a@x.vn"}, "s"))
	n.Report(context.Background(), "k", true, "hỏng")
	n.Wait()
	if len(m.sent) != 1 {
		t.Fatalf("email was not sent: %+v", m.sent)
	}
	if logs.Len() != 1 {
		t.Fatalf("want one warning for zalo, got %v", logs.All())
	}
}

func TestNotifierLetsAnEmailChannelUseItsOwnBudget(t *testing.T) {
	m := &slowMailer{delay: 40 * time.Millisecond}
	e := slowEmail(m, "a@x.vn", "b@x.vn", "c@x.vn")
	other := &fakeChannel{name: "zalo"}
	n, _, logs := newTestNotifier(e, other)
	n.timeout = 20 * time.Millisecond // the general limit would cut the first mail

	start := time.Now()
	n.Report(context.Background(), "k", true, "hỏng")
	if time.Since(start) > 30*time.Millisecond {
		t.Fatal("Report waited for the slow channel")
	}
	n.Wait()

	if got := m.got(); len(got) != 3 {
		t.Fatalf("got %v, want all three mailed (warnings: %v)", got, logs.All())
	}
	if len(other.got()) != 1 {
		t.Fatal("the other channel was held back by the slow email")
	}
}

func TestNotifierRunsChannelsInParallel(t *testing.T) {
	m := &slowMailer{delay: 40 * time.Millisecond}
	e := slowEmail(m, "a@x.vn", "b@x.vn")
	other := &fakeChannel{name: "zalo"}
	n, _, _ := newTestNotifier(e, other)
	n.Report(context.Background(), "k", true, "hỏng")
	time.Sleep(15 * time.Millisecond)
	if len(other.got()) != 1 {
		t.Fatal("zalo waited for email to finish")
	}
	n.Wait()
}

func TestNotifierKeepsOrderOnAChannelWithItsOwnBudget(t *testing.T) {
	m := &slowMailer{delay: 40 * time.Millisecond}
	e := slowEmail(m, "a@x.vn")
	n, c, _ := newTestNotifier(e)
	n.Report(context.Background(), "k", true, "hỏng")
	c.advance(5 * time.Second)
	n.Report(context.Background(), "k", false, "ổn")
	c.advance(61 * time.Second)
	n.Report(context.Background(), "k", false, "ổn")
	n.Wait()
	m.mu.Lock()
	got := append([]string(nil), m.bodies...)
	m.mu.Unlock()
	if len(got) != 2 || got[0] != "hỏng" || got[1] != "ổn" {
		t.Fatalf("got %v, want hỏng then ổn", got)
	}
}

func TestNotifierLogsEachDeliveredSendWithoutTheText(t *testing.T) {
	broken := &fakeChannel{name: "zalo", err: errors.New("429")}
	working := &fakeChannel{name: "email"}
	core, logs := observer.New(zap.InfoLevel)
	n := NewNotifier([]Channel{broken, working}, NewTracker(60*time.Second), zap.New(core))

	n.Report(context.Background(), "routing.go_read", true, "Web ELC có sự cố")
	n.Wait()

	delivered := logs.FilterMessage("alert delivered").All()
	if len(delivered) != 1 {
		t.Fatalf("want one delivered line (email only), got %v", logs.All())
	}
	fields := delivered[0].ContextMap()
	if fields["channel"] != "email" || fields["incident"] != "routing.go_read" {
		t.Fatalf("delivered line fields: %v", fields)
	}
	for _, v := range fields {
		if v == "Web ELC có sự cố" {
			t.Fatalf("delivered line must not carry the message text: %v", fields)
		}
	}
}

func TestWaitTimeoutWaitsForASlowSend(t *testing.T) {
	ch := &fakeChannel{name: "zalo", block: make(chan struct{})}
	n, _, _ := newTestNotifier(ch)
	n.Report(context.Background(), "k", true, "hỏng")
	go func() {
		time.Sleep(50 * time.Millisecond)
		close(ch.block)
	}()
	if !n.WaitTimeout(2 * time.Second) {
		t.Fatal("timed out although the send finishes in 50ms")
	}
	if got := ch.got(); len(got) != 1 {
		t.Fatalf("returned before the send finished: %v", got)
	}
}

func TestWaitTimeoutGivesUpOnAStuckSend(t *testing.T) {
	ch := &fakeChannel{name: "zalo", block: make(chan struct{})}
	n, _, _ := newTestNotifier(ch)
	n.Report(context.Background(), "k", true, "hỏng")
	defer close(ch.block)
	start := time.Now()
	if n.WaitTimeout(50 * time.Millisecond) {
		t.Fatal("reported done although the send is stuck")
	}
	if time.Since(start) > time.Second {
		t.Fatalf("took %v, want about 50ms", time.Since(start))
	}
}
