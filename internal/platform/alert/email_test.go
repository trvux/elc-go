package alert

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

type mail struct{ To, Subject, Body string }

type fakeMailer struct {
	sent []mail
	fail map[string]error
}

func (f *fakeMailer) SendText(_ context.Context, to, subject, body string) error {
	f.sent = append(f.sent, mail{to, subject, body})
	return f.fail[to]
}

func TestEmailSendsOneMailPerRecipient(t *testing.T) {
	m := &fakeMailer{}
	err := NewEmail(m, []string{"a@x.vn", "b@x.vn"}, "ELC: sự cố").Send(context.Background(), "nội dung")
	if err != nil {
		t.Fatal(err)
	}
	want := []mail{{"a@x.vn", "ELC: sự cố", "nội dung"}, {"b@x.vn", "ELC: sự cố", "nội dung"}}
	if len(m.sent) != 2 || m.sent[0] != want[0] || m.sent[1] != want[1] {
		t.Fatalf("got %+v, want %+v", m.sent, want)
	}
}

func TestEmailKeepsGoingAfterOneRecipientFails(t *testing.T) {
	m := &fakeMailer{fail: map[string]error{"a@x.vn": errors.New("mailbox full")}}
	err := NewEmail(m, []string{"a@x.vn", "b@x.vn"}, "s").Send(context.Background(), "x")
	if err == nil || !strings.Contains(err.Error(), "mailbox full") {
		t.Fatalf("got %v, want the first error", err)
	}
	if strings.Contains(err.Error(), "a@x.vn") {
		t.Fatalf("error shows an address: %v", err)
	}
	if len(m.sent) != 2 {
		t.Fatalf("the second recipient was not tried: %+v", m.sent)
	}
}

// slowMailer takes `delay` per mail, or gives up when its ctx ends, as the real SMTP sender does.
type slowMailer struct {
	delay time.Duration
	per   map[string]time.Duration // overrides delay for one address
	mu    sync.Mutex
	done  []string
	fail  map[string]error
}

func (s *slowMailer) SendText(ctx context.Context, to, _, _ string) error {
	d := s.delay
	if x, ok := s.per[to]; ok {
		d = x
	}
	select {
	case <-time.After(d):
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := s.fail[to]; err != nil {
		return err
	}
	s.mu.Lock()
	s.done = append(s.done, to)
	s.mu.Unlock()
	return nil
}

func (s *slowMailer) got() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.done...)
}

// Scaled down: 80ms per mail stands for ~8s, the per-recipient limit 100ms for 25s.
func slowEmail(m TextMailer, to ...string) *emailChannel {
	e := NewEmail(m, to, "s").(*emailChannel)
	e.perRecipient = 100 * time.Millisecond
	return e
}

func TestEmailGivesEachRecipientItsOwnDeadline(t *testing.T) {
	m := &slowMailer{delay: 80 * time.Millisecond}
	e := slowEmail(m, "a@x.vn", "b@x.vn", "c@x.vn")
	// 3 x 80ms is far past one 100ms limit; each recipient must get a fresh one.
	ctx, cancel := context.WithTimeout(context.Background(), e.Budget())
	defer cancel()
	if err := e.Send(ctx, "x"); err != nil {
		t.Fatal(err)
	}
	if got := m.got(); len(got) != 3 {
		t.Fatalf("got %v, want all three recipients served", got)
	}
}

func TestEmailBudgetCoversEveryRecipient(t *testing.T) {
	e := slowEmail(&slowMailer{}, "a@x.vn", "b@x.vn", "c@x.vn")
	if got, want := e.Budget(), 300*time.Millisecond; got != want {
		t.Fatalf("budget %v, want %v", got, want)
	}
}

func TestEmailSlowRecipientDoesNotBlockTheNext(t *testing.T) {
	// a@ takes longer than its own limit; b@ still gets a full one.
	m := &slowMailer{delay: 20 * time.Millisecond, per: map[string]time.Duration{"a@x.vn": 500 * time.Millisecond}}
	e := slowEmail(m, "a@x.vn", "b@x.vn")
	err := e.Send(context.Background(), "x")
	if err == nil || !strings.Contains(err.Error(), "recipient 1") || strings.Contains(err.Error(), "recipient 2") {
		t.Fatalf("got %v, want only recipient 1 failing", err)
	}
	if got := m.got(); len(got) != 1 || got[0] != "b@x.vn" {
		t.Fatalf("got %v, want b@x.vn served", got)
	}
}
