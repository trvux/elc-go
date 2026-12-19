package application

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/u-huey/elc-go/internal/review/domain"
)

// Chat is the private chat staff linked themselves to (the Zalo bot) and who may be told.
type Chat interface {
	Recipients(ctx context.Context) ([]string, error)
	Send(ctx context.Context, chatID, text string) error
}

const (
	// A public form must not be able to burn the bot's monthly quota (shared with the system
	// alerts, elc-go#106): past the cap in a window the reviews are saved as always but only
	// counted, and the next message says how many were held back.
	reviewCapPerWindow = 5
	reviewCapWindow    = time.Hour

	maxReviewComment = 300
	maxReviewerName  = 60
	reviewChatLimit  = 5 * time.Second
)

// ReviewNotifier tells staff that a review was just left. The review is already saved and public
// when this runs, and nothing here can undo or delay that: a failure is only logged (elc-go#56).
type ReviewNotifier struct {
	chat Chat
	log  *zap.Logger
	now  func() time.Time

	mu      sync.Mutex
	sentAt  []time.Time // when each message of the current window went out
	dropped int         // reviews held back since the last message
}

func NewReviewNotifier(chat Chat, log *zap.Logger) *ReviewNotifier {
	return &ReviewNotifier{chat: chat, log: log, now: time.Now}
}

// Notify sends one short message per recipient. It never panics and never returns an error.
func (n *ReviewNotifier) Notify(ctx context.Context, r *domain.Review) {
	defer func() {
		if p := recover(); p != nil {
			n.log.Error("review notice panicked", zap.Any("panic", p))
		}
	}()
	held, ok := n.allow()
	if !ok {
		n.log.Warn("review notice held back by the hourly cap", zap.String("review", r.ID()))
		return
	}
	text := reviewText(r, held)

	ids, err := n.chat.Recipients(ctx)
	if err != nil {
		n.log.Warn("review notice: cannot read the recipients", zap.Error(err))
		return
	}
	if len(ids) == 0 {
		n.log.Warn("review notice: nobody has linked Zalo, nobody was told", zap.String("review", r.ID()))
		return
	}
	for _, id := range ids {
		sendCtx, cancel := context.WithTimeout(ctx, reviewChatLimit)
		if err := n.chat.Send(sendCtx, id, text); err != nil {
			n.log.Warn("review notice: a send failed", zap.Error(err))
		}
		cancel()
	}
}

// allow reports whether one more message may go out now, and how many reviews were held back
// before it (to be mentioned in it).
func (n *ReviewNotifier) allow() (held int, ok bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	now := n.now()
	keep := n.sentAt[:0]
	for _, t := range n.sentAt {
		if now.Sub(t) < reviewCapWindow {
			keep = append(keep, t)
		}
	}
	n.sentAt = keep
	if len(n.sentAt) >= reviewCapPerWindow {
		n.dropped++
		return 0, false
	}
	n.sentAt = append(n.sentAt, now)
	held, n.dropped = n.dropped, 0
	return held, true
}

func reviewText(r *domain.Review, held int) string {
	kind := "sản phẩm"
	switch {
	case r.ProjectID() != nil:
		kind = "dự án"
	case r.ServiceID() != nil:
		kind = "dịch vụ"
	case r.NewsID() != nil:
		kind = "bài viết"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Đánh giá mới %d/5 cho %s, từ %s:\n", r.Rating(), kind, clip(oneLine(r.ReviewerName()), maxReviewerName))
	b.WriteString(clip(oneLine(r.Comment()), maxReviewComment))
	b.WriteString("\nĐã hiện trên web. Xem hoặc xử lý ở trang quản trị, mục Đánh giá.")
	if held > 0 {
		fmt.Fprintf(&b, "\n(%d đánh giá nữa trong giờ qua chưa báo từng cái.)", held)
	}
	return b.String()
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func clip(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}
