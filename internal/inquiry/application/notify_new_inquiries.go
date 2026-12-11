package application

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/trvux/elc-go/internal/inquiry/domain"
)

// StaffChat is the private chat channel staff linked themselves to (the Zalo bot).
type StaffChat interface {
	Recipients(ctx context.Context) ([]string, error)
	Send(ctx context.Context, chatID, text string) error
}

// Mailer sends one plain-text mail.
type Mailer interface {
	SendText(ctx context.Context, to, subject, body string) error
}

const (
	// emailAfter is how long chat gets before the lead goes by mail instead.
	emailAfter = 24 * time.Hour
	// giveUpAfter ends the retries when mail does not work either.
	giveUpAfter = 48 * time.Hour

	chatTimeout = 5 * time.Second
	mailTimeout = 25 * time.Second

	recordTimeout = 5 * time.Second
	// unrecordedHold keeps a lead quiet when the result of sending it could not be written.
	unrecordedHold = time.Hour

	notifyBatch   = 20
	notifySubject = "[ELC] Khách mới cần gọi lại"
	// maxText is the longest message the Zalo Bot API takes; free text is cut well before.
	maxText    = 2000
	maxMessage = 600
	maxBrief   = 800
)

// retryWaits grows so a short outage is caught quickly and a long one is not hammered; the last
// value repeats.
var retryWaits = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, 3 * time.Hour, 6 * time.Hour}

var vietnam = time.FixedZone("ICT", 7*60*60) // the image may carry no tzdata

// The form stores codes (elc-temp modules/inquiry/domain/qualify-options.ts). A code not listed
// here is shown as it is.
var (
	urgentLabels = map[string]string{
		"gap-1-2-gio":      "trong 1-2 giờ",
		"gap-1-2-ngay":     "trong 1-2 ngày",
		"hom-nay-ngay-mai": "trong hôm nay hoặc ngày mai",
	}
	timingLabels  = map[string]string{"trong-tuan": "Trong tuần này", "tham-khao": "Chỉ tham khảo"}
	contactLabels = map[string]string{"goi-dien": "Gọi điện thoại", "zalo": "Nhắn tin Zalo"}
)

func label(labels map[string]string, code string) string {
	if l, ok := labels[code]; ok {
		return l
	}
	return code
}

// InquiryNotifier tells staff about the leads waiting in the queue.
type InquiryNotifier struct {
	store   domain.NotificationStore
	chat    StaffChat
	mail    Mailer
	mailTo  []string
	siteURL string
	log     *zap.Logger
	now     func() time.Time
	// held is the leads not to be touched before a time. Only the Run goroutine uses it.
	held map[string]time.Time
}

// NewInquiryNotifier: chat is nil when there is no bot, mail is nil without SMTP.
func NewInquiryNotifier(store domain.NotificationStore, chat StaffChat, mail Mailer, mailTo []string, siteURL string, log *zap.Logger) *InquiryNotifier {
	return &InquiryNotifier{store: store, chat: chat, mail: mail, mailTo: mailTo, siteURL: strings.TrimRight(siteURL, "/"), log: log, now: time.Now, held: map[string]time.Time{}}
}

// Run sends what is due, now and then every interval, until ctx ends. The queue is in the
// database, so a restart loses nothing.
func (n *InquiryNotifier) Run(ctx context.Context, interval time.Duration) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		n.RunOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// RunOnce tries every notification that is due. Logs carry the inquiry id only, never the
// customer's details.
func (n *InquiryNotifier) RunOnce(ctx context.Context) {
	due, err := n.store.Due(ctx, n.now(), notifyBatch)
	if err != nil {
		n.log.Warn("inquiry notifier: could not read the queue", zap.Error(err))
		return
	}
	for _, item := range due {
		// Shutting down: what is left stays in the queue for the next start.
		if ctx.Err() != nil {
			return
		}
		if n.now().Before(n.held[item.InquiryID]) {
			continue
		}
		n.one(ctx, item)
	}
}

// one handles a single lead, so a failure or a bug on it does not stop the others.
func (n *InquiryNotifier) one(ctx context.Context, item *domain.Notification) {
	defer func() {
		if r := recover(); r != nil {
			n.held[item.InquiryID] = n.now().Add(unrecordedHold)
			n.log.Error("inquiry notifier panicked", zap.String("inquiry", item.InquiryID), zap.Any("panic", r))
		}
	}()
	if err := n.notify(ctx, item); err != nil {
		n.held[item.InquiryID] = n.now().Add(unrecordedHold)
		n.log.Warn("inquiry notifier: could not record the result", zap.String("inquiry", item.InquiryID), zap.Error(err))
		return
	}
	delete(n.held, item.InquiryID)
}

func (n *InquiryNotifier) notify(ctx context.Context, item *domain.Notification) error {
	text := n.text(item)
	complete, nobody, reason := n.sendChat(ctx, item, text)
	now := n.now()
	age := now.Sub(item.CreatedAt)

	// After a day, one person having it is enough: they can call the customer.
	if complete || (age >= emailAfter && len(item.Delivered) > 0) {
		n.log.Info("inquiry notification sent", zap.String("inquiry", item.InquiryID), zap.Int("chats", len(item.Delivered)))
		return n.write(ctx, func(w context.Context) error { return n.store.Sent(w, item, now) })
	}
	// With nobody on chat, waiting a day would only delay the call.
	if (nobody && len(item.Delivered) == 0) || age >= emailAfter {
		err := n.sendMail(ctx, text)
		if err == nil {
			n.log.Info("inquiry notification sent by email", zap.String("inquiry", item.InquiryID), zap.String("chat", reason))
			return n.write(ctx, func(w context.Context) error { return n.store.Sent(w, item, now) })
		}
		reason += "; email: " + err.Error()
	}
	if age >= giveUpAfter {
		n.log.Error("inquiry notification NOT delivered, giving up", zap.String("inquiry", item.InquiryID), zap.String("reason", reason))
		return n.write(ctx, func(w context.Context) error { return n.store.GiveUp(w, item, now, clean(reason)) })
	}

	wait := retryWaits[min(item.Attempts, len(retryWaits)-1)]
	switch {
	case age >= emailAfter:
		wait = retryWaits[len(retryWaits)-1]
	case age+wait > emailAfter:
		wait = emailAfter - age
	}
	item.Attempts++
	n.log.Warn("inquiry notification will be retried", zap.String("inquiry", item.InquiryID), zap.Duration("in", wait), zap.String("reason", reason))
	return n.write(ctx, func(w context.Context) error { return n.store.Retry(w, item, now.Add(wait), clean(reason)) })
}

// write records what was sent, which must happen even if the server is stopping.
func (n *InquiryNotifier) write(ctx context.Context, record func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
	defer cancel()
	return record(ctx)
}

// clean makes an error text something Postgres accepts.
func clean(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, "?"), "\x00", "")
}

// sendChat sends to every linked chat that does not have it yet. complete means all of them now
// do; nobody means there is no chat to send to at all.
func (n *InquiryNotifier) sendChat(ctx context.Context, item *domain.Notification, text string) (complete, nobody bool, reason string) {
	if n.chat == nil {
		return false, true, "no chat bot"
	}
	ids, err := n.chat.Recipients(ctx)
	if err != nil {
		return false, false, "recipients: " + err.Error()
	}
	if len(ids) == 0 {
		return false, true, "nobody linked"
	}
	failed := 0
	for _, id := range ids {
		if slices.Contains(item.Delivered, id) {
			continue
		}
		sendCtx, cancel := context.WithTimeout(ctx, chatTimeout)
		err := n.chat.Send(sendCtx, id, text)
		cancel()
		if err != nil {
			failed++
			reason = err.Error()
			continue
		}
		item.Delivered = append(item.Delivered, id)
	}
	return failed == 0, false, reason
}

// sendMail succeeds when at least one mailbox took it.
func (n *InquiryNotifier) sendMail(ctx context.Context, text string) error {
	if n.mail == nil || len(n.mailTo) == 0 {
		return fmt.Errorf("not set up")
	}
	var last error
	sent := false
	for _, to := range n.mailTo {
		sendCtx, cancel := context.WithTimeout(ctx, mailTimeout)
		err := n.mail.SendText(sendCtx, to, notifySubject, text)
		cancel()
		if err != nil {
			last = err
			continue
		}
		sent = true
	}
	if sent {
		return nil
	}
	return last
}

func (n *InquiryNotifier) text(item *domain.Notification) string {
	var answers map[string]any
	_ = json.Unmarshal(item.QualifyData, &answers) // extra detail only; a bad value is left out
	answer := func(key string) string {
		s, _ := answers[key].(string)
		return strings.TrimSpace(s)
	}

	var b strings.Builder
	line := func(label, value string) {
		if value != "" {
			fmt.Fprintf(&b, "%s: %s\n", label, value)
		}
	}
	deref := func(s *string) string {
		if s == nil {
			return ""
		}
		return strings.TrimSpace(*s)
	}

	b.WriteString("Khách mới cần gọi lại\n")
	urgency := answer("urgency")
	line("GẤP", urgentLabels[urgency]) // first, so it shows in the chat preview
	line("Tên", item.Name)
	line("SĐT", item.Phone)
	line("Email", deref(item.Email))
	interest := item.Interest
	for _, fallback := range []string{answer("entityName"), answer("service"), leadLabel(item.LeadType)} {
		if interest == "" {
			interest = fallback
		}
	}
	line("Quan tâm", interest)
	line("Khu vực", answer("khuVuc"))
	line("Muốn liên hệ qua", label(contactLabels, answer("contactPreference")))
	if urgentLabels[urgency] == "" {
		line("Thời gian", label(timingLabels, urgency))
	}
	line("Lời nhắn", cut(deref(item.Message), maxMessage))
	if brief := answer("brief"); brief != "" {
		b.WriteString(cut(brief, maxBrief) + "\n")
	}
	if item.Attachments > 0 {
		fmt.Fprintf(&b, "Đính kèm: %d tệp\n", item.Attachments)
	}
	line("Gửi lúc", item.CreatedAt.In(vietnam).Format("15:04 02/01"))

	tail := "Xem: " + n.siteURL + "/admin/inquiries"
	return cut(b.String(), maxText-len([]rune(tail))) + tail
}

func leadLabel(t domain.LeadType) string {
	switch t {
	case domain.LeadTypeProduct:
		return "Sản phẩm"
	case domain.LeadTypeService:
		return "Dịch vụ"
	case domain.LeadTypeProject:
		return "Dự án"
	default:
		return "Tư vấn chung"
	}
}

// cut shortens s to at most limit characters, marking that it did.
func cut(s string, limit int) string {
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return string(r[:limit-2]) + "…\n"
}
