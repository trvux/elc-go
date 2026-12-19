package application

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/u-huey/elc-go/internal/review/domain"
)

type fakeChat struct {
	mu      sync.Mutex
	to      []string
	toErr   error
	failFor map[string]error
	sent    map[string][]string
}

func (f *fakeChat) Recipients(context.Context) ([]string, error) { return f.to, f.toErr }
func (f *fakeChat) Send(_ context.Context, id, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sent == nil {
		f.sent = map[string][]string{}
	}
	if err := f.failFor[id]; err != nil {
		return err
	}
	f.sent[id] = append(f.sent[id], text)
	return nil
}

func newReview(t *testing.T, rating int, comment, name string) *domain.Review {
	t.Helper()
	pid := "11111111-1111-1111-1111-111111111111"
	phone := "0900000000"
	r, err := domain.NewReview(rating, comment, name, &phone, &pid, nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func notifier(chat Chat) (*ReviewNotifier, *time.Time) {
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	n := NewReviewNotifier(chat, zap.NewNop())
	n.now = func() time.Time { return now }
	return n, &now
}

func TestNotifyTellsEveryRecipientWhatWasWrittenButNeverThePhone(t *testing.T) {
	chat := &fakeChat{to: []string{"a", "b"}}
	n, _ := notifier(chat)
	n.Notify(context.Background(), newReview(t, 4, "Máy chạy êm, lắp nhanh", "Lan"))
	for _, id := range []string{"a", "b"} {
		got := strings.Join(chat.sent[id], "")
		for _, want := range []string{"4/5", "sản phẩm", "Lan", "Máy chạy êm"} {
			if !strings.Contains(got, want) {
				t.Errorf("%s: message %q lacks %q", id, got, want)
			}
		}
		if strings.Contains(got, "0900000000") {
			t.Errorf("the reviewer's phone must not be sent: %q", got)
		}
	}
}

func TestNotifyOneFailingChatDoesNotStopTheOthers(t *testing.T) {
	chat := &fakeChat{to: []string{"a", "b"}, failFor: map[string]error{"a": errors.New("429")}}
	n, _ := notifier(chat)
	n.Notify(context.Background(), newReview(t, 5, "tốt", "An"))
	if len(chat.sent["b"]) != 1 {
		t.Fatalf("b got %v, want one message although a failed", chat.sent["b"])
	}
}

func TestNotifyNeverPanicsWhenNobodyCanBeToldOrTheListFails(t *testing.T) {
	n, _ := notifier(&fakeChat{})
	n.Notify(context.Background(), newReview(t, 5, "tốt", "An"))
	n2, _ := notifier(&fakeChat{toErr: errors.New("db down")})
	n2.Notify(context.Background(), newReview(t, 5, "tốt", "An"))
}

func TestNotifyCutsALongCommentAndFlattensLines(t *testing.T) {
	chat := &fakeChat{to: []string{"a"}}
	n, _ := notifier(chat)
	n.Notify(context.Background(), newReview(t, 1, strings.Repeat("rất tệ ", 200)+"\n\nhết", "Bình"))
	msg := chat.sent["a"][0]
	if len([]rune(msg)) > 700 {
		t.Errorf("message is %d characters, want a short one", len([]rune(msg)))
	}
	if strings.Contains(msg, "hết") {
		t.Error("the end of a long comment should be cut")
	}
}

// A public form must not be able to burn the bot's monthly quota: past the cap in an hour the
// reviews are still saved, but only counted.
func TestNotifyCapsMessagesPerHourAndSaysHowManyWereHeldBack(t *testing.T) {
	chat := &fakeChat{to: []string{"a"}}
	n, now := notifier(chat)
	for i := 0; i < 8; i++ {
		n.Notify(context.Background(), newReview(t, 5, "tốt", "An"))
	}
	if got := len(chat.sent["a"]); got != reviewCapPerWindow {
		t.Fatalf("%d messages in the window, want the cap %d", got, reviewCapPerWindow)
	}
	*now = now.Add(reviewCapWindow + time.Minute)
	n.Notify(context.Background(), newReview(t, 5, "tốt", "An"))
	msgs := chat.sent["a"]
	if len(msgs) != reviewCapPerWindow+1 {
		t.Fatalf("%d messages after the window, want %d", len(msgs), reviewCapPerWindow+1)
	}
	if !strings.Contains(msgs[len(msgs)-1], "3 đánh giá") {
		t.Errorf("the next message should say 3 reviews were held back: %q", msgs[len(msgs)-1])
	}
}
