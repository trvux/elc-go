package alert

import (
	"context"
	"errors"
	"strings"
	"testing"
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
