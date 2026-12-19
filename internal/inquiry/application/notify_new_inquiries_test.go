package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"go.uber.org/zap"

	"github.com/u-huey/elc-go/internal/inquiry/domain"
	"github.com/u-huey/elc-go/internal/platform/mailhtml"
	"github.com/u-huey/elc-go/internal/platform/zalobot"
)

type fakeQueue struct {
	waiting []*domain.Notification
	next    time.Time
	sent    int
	gaveUp  int
}

func (q *fakeQueue) Due(context.Context, time.Time, int) ([]*domain.Notification, error) {
	return slices.Clone(q.waiting), nil
}
func (q *fakeQueue) Retry(_ context.Context, _ *domain.Notification, next time.Time, _ string) error {
	q.next = next
	return nil
}
func (q *fakeQueue) remove(n *domain.Notification) {
	q.waiting = slices.DeleteFunc(q.waiting, func(x *domain.Notification) bool { return x == n })
}
func (q *fakeQueue) Sent(_ context.Context, n *domain.Notification, _ time.Time) error {
	q.sent++
	q.remove(n)
	return nil
}
func (q *fakeQueue) GiveUp(_ context.Context, n *domain.Notification, _ time.Time, _ string) error {
	q.gaveUp++
	q.remove(n)
	return nil
}

type fakeChat struct {
	ids    []string
	broken map[string]bool
	got    map[string][]string
}

func (c *fakeChat) Recipients(context.Context) ([]string, error) { return c.ids, nil }
func (c *fakeChat) Send(_ context.Context, id string, msg zalobot.Rich) error {
	text := msg.Text
	if c.broken[id] {
		return errors.New("zalo down")
	}
	if c.got == nil {
		c.got = map[string][]string{}
	}
	c.got[id] = append(c.got[id], text)
	return nil
}

type fakeMail struct {
	broken bool
	got    []string
}

func (m *fakeMail) SendRich(_ context.Context, to, _, body, _ string) error {
	if m.broken {
		return errors.New("smtp down")
	}
	m.got = append(m.got, to+"\n"+body)
	return nil
}

var created = time.Date(2026, 12, 11, 13, 30, 0, 0, time.UTC)

func notice() *domain.Notification {
	msg := "Gọi sau 17h"
	return &domain.Notification{
		InquiryID: "i1", Name: "Anh Ba", Phone: "0900000000", Message: &msg,
		LeadType: domain.LeadTypeProduct, Interest: "Máy lạnh Daikin 1HP", Attachments: 2,
		QualifyData: json.RawMessage(`{"khuVuc":"TP.HCM","contactPreference":"zalo","brief":"Diện tích: 50 m²"}`),
		CreatedAt:   created,
	}
}

func rig(at time.Time, chat *fakeChat, mail *fakeMail) (*InquiryNotifier, *fakeQueue) {
	q := &fakeQueue{waiting: []*domain.Notification{notice()}}
	n := NewInquiryNotifier(q, chat, mail, []string{"admin@elc.test"}, "https://elc.test", zap.NewNop())
	n.now = func() time.Time { return at }
	return n, q
}

func TestInquiryNotifier_SendsEverythingToEveryChat(t *testing.T) {
	chat, mail := &fakeChat{ids: []string{"a", "b"}}, &fakeMail{}
	n, q := rig(created.Add(time.Second), chat, mail)
	n.RunOnce(context.Background())

	if q.sent != 1 || len(chat.got["a"]) != 1 || len(chat.got["b"]) != 1 || len(mail.got) != 0 {
		t.Fatalf("sent=%d chats=%v mail=%d", q.sent, chat.got, len(mail.got))
	}
	for _, want := range []string{"Anh Ba", "0900000000", "Máy lạnh Daikin 1HP", "Gọi sau 17h", "TP.HCM", "Nhắn tin Zalo", "Diện tích: 50 m²", "2 tệp", "20:30 11/12", "https://elc.test/admin/inquiries"} {
		if !strings.Contains(chat.got["a"][0], want) {
			t.Errorf("message missing %q:\n%s", want, chat.got["a"][0])
		}
	}
}

func TestInquiryNotifier_RetriesOnlyTheChatsThatFailed(t *testing.T) {
	chat := &fakeChat{ids: []string{"a", "b"}, broken: map[string]bool{"b": true}}
	at := created.Add(time.Second)
	n, q := rig(at, chat, &fakeMail{})
	n.RunOnce(context.Background())
	if q.sent != 0 || !q.next.Equal(at.Add(time.Minute)) {
		t.Fatalf("want a retry in 1 minute, got sent=%d next=%v", q.sent, q.next)
	}
	chat.broken = nil
	n.RunOnce(context.Background())
	if q.sent != 1 || len(chat.got["a"]) != 1 || len(chat.got["b"]) != 1 {
		t.Fatalf("each chat gets it once: sent=%d %v", q.sent, chat.got)
	}
}

func TestInquiryNotifier_BackoffGrowsAndStopsAtTheEmailDeadline(t *testing.T) {
	chat := &fakeChat{ids: []string{"a"}, broken: map[string]bool{"a": true}}
	for _, c := range []struct {
		attempts int
		age      time.Duration
		wait     time.Duration
	}{
		{0, 0, time.Minute},
		{1, time.Minute, 5 * time.Minute},
		{3, 30 * time.Minute, time.Hour},
		{20, 10 * time.Hour, 6 * time.Hour},
		{20, 23 * time.Hour, time.Hour}, // not past the 24 hour mark
	} {
		at := created.Add(c.age)
		n, q := rig(at, chat, &fakeMail{})
		q.waiting[0].Attempts = c.attempts
		n.RunOnce(context.Background())
		if got := q.next.Sub(at); got != c.wait {
			t.Errorf("attempts=%d age=%v: wait %v, want %v", c.attempts, c.age, got, c.wait)
		}
	}
}

func TestInquiryNotifier_EmailsAfterADay(t *testing.T) {
	chat := &fakeChat{ids: []string{"a"}, broken: map[string]bool{"a": true}}
	mail := &fakeMail{}
	n, q := rig(created.Add(24*time.Hour), chat, mail)
	n.RunOnce(context.Background())
	if q.sent != 1 || len(mail.got) != 1 || !strings.Contains(mail.got[0], "0900000000") {
		t.Fatalf("want one mail and done: sent=%d mail=%v", q.sent, mail.got)
	}
}

func TestInquiryNotifier_NoMailWhenSomeoneAlreadyHasIt(t *testing.T) {
	chat := &fakeChat{ids: []string{"a", "b"}, broken: map[string]bool{"b": true}}
	mail := &fakeMail{}
	n, q := rig(created.Add(24*time.Hour), chat, mail)
	n.RunOnce(context.Background())
	if q.sent != 1 || len(mail.got) != 0 {
		t.Fatalf("sent=%d mail=%d", q.sent, len(mail.got))
	}
}

func TestInquiryNotifier_NobodyOnZaloMailsAtOnce(t *testing.T) {
	mail := &fakeMail{}
	n, q := rig(created, &fakeChat{}, mail)
	n.RunOnce(context.Background())
	if q.sent != 1 || len(mail.got) != 1 {
		t.Fatalf("sent=%d mail=%d", q.sent, len(mail.got))
	}
}

func TestInquiryNotifier_GivesUpAfterTwoDays(t *testing.T) {
	chat := &fakeChat{ids: []string{"a"}, broken: map[string]bool{"a": true}}
	n, q := rig(created.Add(30*time.Hour), chat, &fakeMail{broken: true})
	n.RunOnce(context.Background())
	if q.gaveUp != 0 || q.next.Sub(created.Add(30*time.Hour)) != 6*time.Hour {
		t.Fatalf("mail failed at 30h: want another try, got gaveUp=%d next=%v", q.gaveUp, q.next)
	}
	n.now = func() time.Time { return created.Add(48 * time.Hour) }
	n.RunOnce(context.Background())
	if q.gaveUp != 1 {
		t.Fatalf("want give up at 48h, got %d", q.gaveUp)
	}
}

type brokenQueue struct {
	*fakeQueue
	reasons []string
	ctxErr  error
}

func (q *brokenQueue) Sent(context.Context, *domain.Notification, time.Time) error {
	return errors.New("disk full")
}
func (q *brokenQueue) Retry(ctx context.Context, _ *domain.Notification, _ time.Time, reason string) error {
	q.reasons, q.ctxErr = append(q.reasons, reason), ctx.Err()
	return nil
}

// A database that can be read but not written must not make the same lead go out every tick.
func TestInquiryNotifier_UnrecordedResultIsNotResentEveryTick(t *testing.T) {
	chat := &fakeChat{ids: []string{"a"}}
	q := &brokenQueue{fakeQueue: &fakeQueue{waiting: []*domain.Notification{notice()}}}
	n := NewInquiryNotifier(q, chat, nil, nil, "https://elc.test", zap.NewNop())
	at := created
	n.now = func() time.Time { return at }

	n.RunOnce(context.Background())
	at = at.Add(15 * time.Second)
	n.RunOnce(context.Background())
	if len(chat.got["a"]) != 1 {
		t.Fatalf("want one message, got %d", len(chat.got["a"]))
	}
}

type funcChat struct {
	send func(id, text string) error
}

func (c funcChat) Recipients(context.Context) ([]string, error) { return []string{"a"}, nil }
func (c funcChat) Send(_ context.Context, id string, msg zalobot.Rich) error {
	return c.send(id, msg.Text)
}

func TestInquiryNotifier_OneBadLeadDoesNotBlockTheNext(t *testing.T) {
	bad, good := notice(), notice()
	bad.Name, good.InquiryID = "hỏng", "i2"
	q := &fakeQueue{waiting: []*domain.Notification{bad, good}}
	n := NewInquiryNotifier(q, funcChat{func(_, text string) error {
		if strings.Contains(text, "hỏng") {
			panic("boom")
		}
		return nil
	}}, nil, nil, "", zap.NewNop())
	n.RunOnce(context.Background())
	if q.sent != 1 {
		t.Fatalf("the second lead must still go out, sent=%d", q.sent)
	}
}

// Postgres refuses invalid UTF-8 and NUL, and a deploy cancels the context mid-send; either
// would lose the record and resend.
func TestInquiryNotifier_RecordSurvivesOddErrorsAndShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	q := &brokenQueue{fakeQueue: &fakeQueue{waiting: []*domain.Notification{notice()}}}
	n := NewInquiryNotifier(q, funcChat{func(_, _ string) error {
		cancel()
		return errors.New("bad\x00reply\xff")
	}}, nil, nil, "", zap.NewNop())
	n.now = func() time.Time { return created }
	n.RunOnce(ctx)

	if len(q.reasons) != 1 || q.ctxErr != nil {
		t.Fatalf("result must be recorded after cancel: reasons=%d ctx=%v", len(q.reasons), q.ctxErr)
	}
	if !utf8.ValidString(q.reasons[0]) || strings.ContainsRune(q.reasons[0], 0) {
		t.Errorf("reason not clean: %q", q.reasons[0])
	}
}

// Due re-reads the database, where nothing was written: no chat is marked as having it.
func (q *brokenQueue) Due(context.Context, time.Time, int) ([]*domain.Notification, error) {
	return []*domain.Notification{notice()}, nil
}

// The form stores codes; staff must read words, and an urgent lead must say so up front.
func TestInquiryNotifier_ShowsFormCodesAsWords(t *testing.T) {
	for _, c := range []struct{ urgency, want string }{
		{"gap-1-2-gio", "Khách mới cần gọi lại\nGẤP: trong 1-2 giờ\n"},
		{"gap-1-2-ngay", "Khách mới cần gọi lại\nGẤP: trong 1-2 ngày\n"},
		{"hom-nay-ngay-mai", "Khách mới cần gọi lại\nGẤP: trong hôm nay hoặc ngày mai\n"},
		{"trong-tuan", "Thời gian: Trong tuần này\n"},
		{"tham-khao", "Thời gian: Chỉ tham khảo\n"},
		{"ma-moi", "Thời gian: ma-moi\n"},
	} {
		chat := &fakeChat{ids: []string{"a"}}
		n, q := rig(created, chat, &fakeMail{})
		q.waiting[0].QualifyData = json.RawMessage(`{"contactPreference":"goi-dien","urgency":"` + c.urgency + `"}`)
		n.RunOnce(context.Background())
		got := chat.got["a"][0]
		if !strings.Contains(got, c.want) || !strings.Contains(got, "Muốn liên hệ qua: Gọi điện thoại\n") {
			t.Errorf("urgency %s: want %q in:\n%s", c.urgency, c.want, got)
		}
	}
}

type fakeStaff []Staff

func (f fakeStaff) Staff(context.Context) ([]Staff, error) { return f, nil }

type fakeAlerts struct{ down []string }

func (a *fakeAlerts) Report(_ context.Context, _ string, down bool, text string) {
	if down {
		a.down = append(a.down, text)
	}
}

func mailedTo(m *fakeMail) []string {
	var to []string
	for _, g := range m.got {
		addr, _, _ := strings.Cut(g, "\n")
		to = append(to, addr)
	}
	slices.Sort(to)
	return to
}

func TestInquiryNotifier_MailsThePersonZaloKeepsFailing(t *testing.T) {
	chat := &fakeChat{ids: []string{"a", "b"}, broken: map[string]bool{"b": true}}
	mail, alerts := &fakeMail{}, &fakeAlerts{}
	n, q := rig(created, chat, mail)
	n.Escalate(fakeStaff{
		{Name: "Admin", Email: "admin@elc.test", ChatID: "a", Admin: true},
		{Name: "Chị Tư", Email: "tu@elc.test", ChatID: "b"},
	}, alerts)

	for range 3 { // the first send and two retries
		n.RunOnce(context.Background())
	}
	if len(mail.got) != 0 || len(alerts.down) != 0 {
		t.Fatalf("too early: mail=%v alerts=%v", mail.got, alerts.down)
	}
	n.RunOnce(context.Background())

	if q.sent != 1 || !slices.Equal(mailedTo(mail), []string{"tu@elc.test"}) || len(chat.got["a"]) != 1 {
		t.Fatalf("sent=%d mail=%v chats=%v", q.sent, mailedTo(mail), chat.got)
	}
	if len(alerts.down) != 1 || !strings.Contains(alerts.down[0], "tu@elc.test") || !strings.Contains(alerts.down[0], "zalo down") {
		t.Fatalf("alert must name the account and the error: %v", alerts.down)
	}
	for _, secret := range []string{"Anh Ba", "0900000000", "Gọi sau 17h"} {
		if strings.Contains(alerts.down[0], secret) {
			t.Errorf("alert carries customer data %q", secret)
		}
	}
}

func TestInquiryNotifier_AdminsWithoutZaloAlwaysGetMailOnce(t *testing.T) {
	chat := &fakeChat{ids: []string{"a", "b"}, broken: map[string]bool{"b": true}}
	mail := &fakeMail{}
	n, q := rig(created, chat, mail) // admin@elc.test is on the allowlist
	n.Escalate(fakeStaff{
		{Email: "admin@elc.test", Admin: true},
		{Email: "sep@elc.test", Admin: true},
		{Email: "linked@elc.test", ChatID: "a", Admin: true},
		{Email: "nv@elc.test"},
	}, &fakeAlerts{})
	n.RunOnce(context.Background())
	chat.broken = nil
	n.RunOnce(context.Background())
	if q.sent != 1 || !slices.Equal(mailedTo(mail), []string{"admin@elc.test", "sep@elc.test"}) {
		t.Fatalf("sent=%d mail=%v", q.sent, mailedTo(mail))
	}
}

func leads(from, to int, at time.Time) []*domain.Notification {
	var out []*domain.Notification
	for i := from; i <= to; i++ {
		l := notice()
		l.InquiryID, l.Name, l.CreatedAt = fmt.Sprintf("i%d", i), fmt.Sprintf("Khách %d.", i), at
		out = append(out, l)
	}
	return out
}

// Form spam must not eat the bot's monthly quota, which system alerts share (elc-go#106).
func TestInquiryNotifier_OverTheHourlyCapGoesInOneDigest(t *testing.T) {
	chat, mail := &fakeChat{ids: []string{"a"}}, &fakeMail{}
	n, q := rig(created, chat, mail)
	at := created
	n.now = func() time.Time { return at }

	q.waiting = leads(1, 8, at)
	n.RunOnce(context.Background())
	got := chat.got["a"]
	if len(got) != 6 || q.sent != 8 {
		t.Fatalf("want 5 messages and one digest, got %d messages, sent=%d", len(got), q.sent)
	}
	for _, want := range []string{"3 khách mới", "Khách 6.", "Khách 8.", "0900000000", "https://elc.test/admin/inquiries"} {
		if !strings.Contains(got[5], want) {
			t.Errorf("digest missing %q:\n%s", want, got[5])
		}
	}

	// Still within the hour: the next ones wait for the next digest.
	at = created.Add(time.Minute)
	q.waiting = leads(9, 10, at)
	n.RunOnce(context.Background())
	if len(chat.got["a"]) != 6 || q.sent != 8 || !q.next.Equal(created.Add(time.Hour)) {
		t.Fatalf("want them held: messages=%d sent=%d next=%v", len(chat.got["a"]), q.sent, q.next)
	}
	if q.waiting[0].Attempts != 0 {
		t.Fatalf("waiting for the cap is not a failed attempt: %d", q.waiting[0].Attempts)
	}

	// An hour on, there is room again and they go one by one.
	at = created.Add(time.Hour)
	n.RunOnce(context.Background())
	if len(chat.got["a"]) != 8 || q.sent != 10 {
		t.Fatalf("messages=%d sent=%d", len(chat.got["a"]), q.sent)
	}
}

func TestInquiryNotifier_LongDigestFitsOneMessageAndSaysHowManyAreLeft(t *testing.T) {
	chat := &fakeChat{ids: []string{"a"}}
	n, q := rig(created, chat, &fakeMail{})
	q.waiting = leads(1, 205, created)
	n.RunOnce(context.Background())
	got := chat.got["a"]
	if len(got) != 6 || q.sent != 205 {
		t.Fatalf("messages=%d sent=%d", len(got), q.sent)
	}
	if utf8.RuneCountInString(got[5]) > 2000 || !strings.Contains(got[5], "200 khách mới") || !strings.Contains(got[5], "khách khác") || !strings.HasSuffix(got[5], "/admin/inquiries") {
		t.Errorf("digest (%d characters):\n%s", utf8.RuneCountInString(got[5]), got[5])
	}
}

func TestInquiryNotifier_UndeliveredDigestKeepsTheLeads(t *testing.T) {
	chat := &fakeChat{ids: []string{"a"}}
	mail := &fakeMail{broken: true}
	n, q := rig(created, chat, mail)
	at := created
	n.now = func() time.Time { return at }
	q.waiting = leads(1, 5, at)
	n.RunOnce(context.Background())

	chat.broken = map[string]bool{"a": true}
	q.waiting = leads(6, 7, at)
	n.RunOnce(context.Background())
	if q.sent != 5 || len(q.waiting) != 2 || !q.next.Equal(at.Add(5*time.Minute)) {
		t.Fatalf("want them kept: sent=%d waiting=%d next=%v", q.sent, len(q.waiting), q.next)
	}

	// Zalo still down: the digest goes by mail.
	mail.broken = false
	at = created.Add(5 * time.Minute)
	n.RunOnce(context.Background())
	if q.sent != 7 || len(mail.got) != 1 || !strings.Contains(mail.got[0], "Khách 7.") {
		t.Fatalf("sent=%d mail=%v", q.sent, mail.got)
	}
}

func TestInquiryNotifier_MailHasRowsLinksAndAnUrgentBox(t *testing.T) {
	n, _ := rig(created, &fakeChat{}, &fakeMail{})
	item := notice()
	item.QualifyData = json.RawMessage(`{"urgency":"gap-1-2-gio","brief":"<b>50 m²</b>"}`)
	mail := n.note(item).Mail
	plain, page := mailhtml.Render(mail)

	for _, want := range []string{`href="tel:0900000000"`, "Anh Ba", "Máy lạnh Daikin 1HP", "trong 1-2 giờ", `href="https://elc.test/admin/inquiries"`, "Gọi Anh Ba", `href="tel:0900000000"`, "&lt;b&gt;50 m²&lt;/b&gt;"} {
		if !strings.Contains(page, want) {
			t.Errorf("HTML missing %q", want)
		}
	}
	if strings.Contains(page, "<b>50") {
		t.Errorf("customer text was not escaped")
	}
	if !strings.Contains(plain, "SĐT: 0900000000") {
		t.Errorf("plain part wrong:\n%s", plain)
	}
	// The chat text is unchanged by the mail: it still starts the urgency line first.
	if !strings.HasPrefix(n.note(item).Chat.Text, "Khách mới cần gọi lại\nGẤP: trong 1-2 giờ\n") {
		t.Errorf("chat text changed:\n%s", n.note(item).Chat.Text)
	}
}

func TestInquiryNotifier_ChatMessageIsStyledAndAlwaysKeepsItsLink(t *testing.T) {
	n, _ := rig(created, &fakeChat{}, &fakeMail{})
	item := notice()
	long := strings.Repeat("đ", 5000)
	item.Interest, item.Name = long, long
	item.Message = &long
	item.QualifyData = json.RawMessage(`{"urgency":"gap-1-2-gio","khuVuc":"` + long + `","brief":"` + long + `"}`)
	r := n.note(item).Chat

	if got := len([]rune(r.Text)); got > 2000 {
		t.Fatalf("chat text has %d characters, Zalo takes 2000", got)
	}
	if !strings.HasSuffix(r.Text, "https://elc.test/admin/inquiries") {
		t.Errorf("the link to the lead was cut off: …%s", r.Text[len(r.Text)-60:])
	}
	units := len(utf16.Encode([]rune(r.Text)))
	var orange, bold bool
	for _, s := range r.Styles {
		if s.Start < 0 || s.Len <= 0 || s.Start+s.Len > units {
			t.Errorf("style %+v is outside the text (%d units)", s, units)
		}
		orange = orange || slices.Contains(s.St, "c_f27806")
		bold = bold || slices.Contains(s.St, "b")
	}
	if !orange || !bold {
		t.Errorf("an urgent lead needs a bold orange line: %+v", r.Styles)
	}
}

func TestInquiryNotifier_ChatMessageStyleCoversExactlyTheUrgentLine(t *testing.T) {
	n, _ := rig(created, &fakeChat{}, &fakeMail{})
	item := notice()
	item.QualifyData = json.RawMessage(`{"urgency":"gap-1-2-gio"}`)
	r := n.note(item).Chat
	u := utf16.Encode([]rune(r.Text))
	for _, s := range r.Styles {
		if slices.Contains(s.St, "c_f27806") {
			if got := string(utf16.Decode(u[s.Start : s.Start+s.Len])); got != "GẤP: trong 1-2 giờ\n" {
				t.Errorf("the orange run covers %q", got)
			}
			return
		}
	}
	t.Error("no orange run")
}
