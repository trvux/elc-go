package application

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/u-huey/elc-go/internal/inquiry/domain"
	"github.com/u-huey/elc-go/internal/platform/mailhtml"
	"github.com/u-huey/elc-go/internal/platform/zalobot"
)

// StaffChat is the private chat channel staff linked themselves to (the Zalo bot).
type StaffChat interface {
	Recipients(ctx context.Context) ([]string, error)
	Send(ctx context.Context, chatID string, msg zalobot.Rich) error
}

// Mailer sends one mail with a plain-text and an HTML body.
type Mailer interface {
	SendRich(ctx context.Context, to, subject, text, html string) error
}

// note is one lead (or digest) told two ways: Chat for the Zalo chat, Mail for the mailbox.
type note struct {
	Chat zalobot.Rich
	Mail mailhtml.Message
}

// Staff is one active account that is told about leads.
type Staff struct {
	Name, Email string
	ChatID      string // empty when no Zalo is linked
	Admin       bool   // admin or super_admin
}

// StaffDirectory says who those accounts are.
type StaffDirectory interface {
	Staff(ctx context.Context) ([]Staff, error)
}

// Alerter tells admins that something is broken; *alert.Notifier is one.
type Alerter interface {
	Report(ctx context.Context, key string, down bool, text string)
}

const (
	// escalateAfter is the retries a chat may fail before its owner gets the lead by mail: the
	// fourth send, about 20 minutes in.
	escalateAfter = 3
	// mailed marks, among the delivered chats, a mailbox that already has the lead.
	mailed = "mail:"

	// emailAfter is how long chat gets before the lead goes by mail instead.
	emailAfter = 24 * time.Hour
	// giveUpAfter ends the retries when mail does not work either.
	giveUpAfter = 48 * time.Hour

	chatTimeout = 5 * time.Second
	mailTimeout = 25 * time.Second

	recordTimeout = 5 * time.Second
	// unrecordedHold keeps a lead quiet when the result of sending it could not be written.
	unrecordedHold = time.Hour

	// notifyBatch is large so one digest can take a whole burst.
	maxDigestRows = 100 // rows of the mail table; the rest is one line
	// divider separates the header, the body and the footer of a chat message. Zalo has no rule
	// element, so it is a run of box-drawing characters that fits one line of a phone.
	divider = "────────────────"

	notifyBatch = 500
	// capPerWindow leads get their own message in any capWindow; the rest share at most one
	// digest per capWindow. The bot's monthly quota is shared with the system alerts (elc-go#106).
	capPerWindow = 5
	capWindow    = time.Hour
	maxName      = 60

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
	staff   StaffDirectory
	alerts  Alerter
	log     *zap.Logger
	now     func() time.Time
	// held is the leads not to be touched before a time. Only the Run goroutine uses it.
	held map[string]time.Time
	// announced is when each lead of the last capWindow got its own message. It and digested are
	// kept in memory: a restart allows one more burst, no lead is lost.
	announced []time.Time
	digested  time.Time
}

// NewInquiryNotifier: chat is nil when there is no bot, mail is nil without SMTP.
func NewInquiryNotifier(store domain.NotificationStore, chat StaffChat, mail Mailer, mailTo []string, siteURL string, log *zap.Logger) *InquiryNotifier {
	return &InquiryNotifier{store: store, chat: chat, mail: mail, mailTo: mailTo, siteURL: strings.TrimRight(siteURL, "/"), log: log, now: time.Now, held: map[string]time.Time{}}
}

// Escalate adds the mail for admins who have no Zalo and for a person whose Zalo keeps failing,
// and the alert about the latter (elc-go#110).
func (n *InquiryNotifier) Escalate(staff StaffDirectory, alerts Alerter) *InquiryNotifier {
	n.staff, n.alerts = staff, alerts
	return n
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
	var over []*domain.Notification
	for _, item := range due {
		// Shutting down: what is left stays in the queue for the next start.
		if ctx.Err() != nil {
			return
		}
		if n.now().Before(n.held[item.InquiryID]) {
			continue
		}
		// Retries are not counted again: only the chats that failed get another send.
		if item.Attempts == 0 && len(item.Delivered) == 0 {
			now := n.now()
			n.announced = slices.DeleteFunc(n.announced, func(t time.Time) bool { return now.Sub(t) >= capWindow })
			if len(n.announced) >= capPerWindow {
				over = append(over, item)
				continue
			}
			n.announced = append(n.announced, now)
		}
		n.one(ctx, item)
	}
	if len(over) > 0 && ctx.Err() == nil {
		n.digest(ctx, over)
	}
}

// digest tells staff about the leads over the cap in one message. Until one is due they stay in
// the queue with no attempt counted, so they can still go one by one when there is room.
func (n *InquiryNotifier) digest(ctx context.Context, items []*domain.Notification) {
	defer func() {
		if r := recover(); r != nil {
			n.log.Error("inquiry digest panicked", zap.Any("panic", r))
		}
	}()
	now := n.now()
	if next := n.digested.Add(capWindow); now.Before(next) {
		n.postpone(ctx, items, next, "over the hourly cap")
		return
	}
	reason := n.sendDigest(ctx, n.digestNote(items))
	if reason == "" {
		n.digested = now
		n.log.Info("inquiry digest sent", zap.Int("leads", len(items)))
		for _, item := range items {
			n.record(item, n.write(ctx, func(w context.Context) error { return n.store.Sent(w, item, now) }))
		}
		return
	}
	n.log.Warn("inquiry digest not delivered", zap.Int("leads", len(items)), zap.String("reason", reason))
	n.postpone(ctx, items, now.Add(retryWaits[1]), reason)
}

// postpone leaves the leads in the queue, giving up on those too old to retry.
func (n *InquiryNotifier) postpone(ctx context.Context, items []*domain.Notification, next time.Time, reason string) {
	now := n.now()
	for _, item := range items {
		n.record(item, n.write(ctx, func(w context.Context) error {
			if now.Sub(item.CreatedAt) >= giveUpAfter {
				n.log.Error("inquiry notification NOT delivered, giving up", zap.String("inquiry", item.InquiryID), zap.String("reason", reason))
				return n.store.GiveUp(w, item, now, clean(reason))
			}
			return n.store.Retry(w, item, next, clean(reason))
		}))
	}
}

// sendDigest sends to every chat and to the admins with no chat. It is empty when someone got it,
// otherwise it says why nobody did.
func (n *InquiryNotifier) sendDigest(ctx context.Context, text note) (reason string) {
	var once domain.Notification // collects who has this one message
	failed, _, reason := n.sendChat(ctx, &once, text.Chat)
	for id, err := range failed {
		n.log.Warn("inquiry digest: a chat refused", zap.String("chat", chatKey(id)), zap.Error(err))
	}
	var mailTo []string
	if n.staff != nil {
		if staff, err := n.staff.Staff(ctx); err == nil {
			mailTo = n.adminsOffChat(staff)
		}
	}
	if len(once.Delivered) == 0 {
		mailTo = append(mailTo, n.mailTo...) // mailOne skips a repeat
	}
	for _, to := range mailTo {
		if err := n.mailOne(ctx, &once, to, text); err != nil {
			reason += "; email: " + err.Error()
		}
	}
	if len(once.Delivered) > 0 {
		return ""
	}
	return reason
}

func (n *InquiryNotifier) digestNote(items []*domain.Notification) note {
	tail := "Xem: " + n.siteURL + "/admin/inquiries"
	var b zalobot.Builder
	b.Write(fmt.Sprintf("%d khách mới nữa cần gọi lại\n", len(items)), "b", "f_18")
	b.Write(fmt.Sprintf("Quá %d tin mỗi giờ nên gộp lại. Nếu lạ, có thể form đang bị spam.\n", capPerWindow))
	b.Write(divider + "\n")
	// room keeps space for the tail and the line saying how many are left out.
	room := maxText - len([]rune(tail)) - 80
	var rowsText []string
	mail := mailhtml.Message{
		Kind:      "Tin gộp",
		Reason:    "bạn là người nhận tin khách mới của ELC",
		Preheader: fmt.Sprintf("%d khách mới nữa, gộp vì quá %d tin mỗi giờ.", len(items), capPerWindow),
		Title:     fmt.Sprintf("%d khách mới nữa cần gọi lại", len(items)),
		Notice: &mailhtml.Notice{Tone: mailhtml.ToneNeutral,
			Text: fmt.Sprintf("Quá %d tin mỗi giờ nên gộp lại. Nếu lạ, có thể form đang bị spam.", capPerWindow)},
		Buttons: []mailhtml.Button{{Label: "Xem khách trong admin", URL: n.siteURL + "/admin/inquiries"}},
	}
	var rows []mailhtml.Field
	for i, item := range items {
		name := strings.TrimSpace(cut(item.Name, maxName))
		when := item.CreatedAt.In(vietnam).Format("15:04")
		if i < maxDigestRows {
			rows = append(rows, mailhtml.Field{Label: when + " " + name, Value: item.Phone, Href: telHref(item.Phone), Mono: true})
		} else if i == maxDigestRows {
			mail.Paragraphs = append(mail.Paragraphs, fmt.Sprintf("… và %d khách khác, xem trong admin.", len(items)-i))
		}
		line := fmt.Sprintf("%s %s: %s\n", when, name, item.Phone)
		if room >= 0 && b.Len()+len([]rune(strings.Join(rowsText, "")))+len([]rune(line)) > room {
			rowsText = append(rowsText, fmt.Sprintf("… và %d khách khác\n", len(items)-i))
			room = -1
			continue
		}
		if room >= 0 {
			rowsText = append(rowsText, line)
		}
	}
	b.Write(strings.Join(rowsText, ""))
	mail.Tiles = [][]mailhtml.Field{rows}
	b.Write(divider + "\n")
	b.Write(tail)
	return note{Chat: b.Rich(), Mail: mail}
}

// telHref is a tel: link from a phone as typed, or "" when it holds nothing dialable.
func telHref(phone string) string {
	var d strings.Builder
	for i, r := range phone {
		if (r >= '0' && r <= '9') || (r == '+' && i == 0) {
			d.WriteRune(r)
		}
	}
	if len(d.String()) < 6 {
		return ""
	}
	return "tel:" + d.String()
}

// one handles a single lead, so a failure or a bug on it does not stop the others.
func (n *InquiryNotifier) one(ctx context.Context, item *domain.Notification) {
	defer func() {
		if r := recover(); r != nil {
			n.held[item.InquiryID] = n.now().Add(unrecordedHold)
			n.log.Error("inquiry notifier panicked", zap.String("inquiry", item.InquiryID), zap.Any("panic", r))
		}
	}()
	n.record(item, n.notify(ctx, item))
}

// record holds a lead back when the result of handling it could not be written.
func (n *InquiryNotifier) record(item *domain.Notification, err error) {
	if err != nil {
		n.held[item.InquiryID] = n.now().Add(unrecordedHold)
		n.log.Warn("inquiry notifier: could not record the result", zap.String("inquiry", item.InquiryID), zap.Error(err))
		return
	}
	delete(n.held, item.InquiryID)
}

func (n *InquiryNotifier) notify(ctx context.Context, item *domain.Notification) error {
	text := n.note(item)
	var staff []Staff
	var staffErr error
	if n.staff != nil {
		staff, staffErr = n.staff.Staff(ctx)
	}
	adminsDone := true
	var adminReason string
	switch {
	case staffErr != nil:
		adminsDone, adminReason = false, "staff: "+staffErr.Error()
	case n.staff != nil && n.mail != nil:
		for _, to := range n.adminsOffChat(staff) {
			if err := n.mailOne(ctx, item, to, text); err != nil {
				adminsDone, adminReason = false, "email: "+err.Error()
			}
		}
	}

	failed, nobody, reason := n.sendChat(ctx, item, text.Chat)
	for id, err := range failed {
		if item.Attempts >= escalateAfter && n.escalate(ctx, item, staff, id, text, err) {
			delete(failed, id)
		}
	}
	// failed is nil when the chats could not even be listed.
	complete := failed != nil && len(failed) == 0 && adminsDone
	if reason == "" {
		reason = adminReason
	}
	onChat := slices.ContainsFunc(item.Delivered, func(d string) bool { return !strings.HasPrefix(d, mailed) })
	now := n.now()
	age := now.Sub(item.CreatedAt)

	// After a day, one person having it is enough: they can call the customer.
	if complete || (age >= emailAfter && len(item.Delivered) > 0) {
		n.log.Info("inquiry notification sent", zap.String("inquiry", item.InquiryID), zap.Int("delivered", len(item.Delivered)))
		return n.write(ctx, func(w context.Context) error { return n.store.Sent(w, item, now) })
	}
	// With nobody on chat, waiting a day would only delay the call.
	if (nobody && !onChat) || age >= emailAfter {
		err := n.sendMail(ctx, item, text)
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

// sendChat sends to every linked chat that does not have it yet. failed holds the chats that
// refused; nobody means there is no chat to send to at all; reason is empty when all went well.
func (n *InquiryNotifier) sendChat(ctx context.Context, item *domain.Notification, text zalobot.Rich) (failed map[string]error, nobody bool, reason string) {
	if n.chat == nil {
		return nil, true, "no chat bot"
	}
	ids, err := n.chat.Recipients(ctx)
	if err != nil {
		return nil, false, "recipients: " + err.Error()
	}
	if len(ids) == 0 {
		return nil, true, "nobody linked"
	}
	failed = map[string]error{}
	for _, id := range ids {
		if slices.Contains(item.Delivered, id) {
			continue
		}
		sendCtx, cancel := context.WithTimeout(ctx, chatTimeout)
		err := n.chat.Send(sendCtx, id, text)
		cancel()
		if err != nil {
			failed[id] = err
			reason = err.Error()
			continue
		}
		item.Delivered = append(item.Delivered, id)
		if n.alerts != nil {
			n.alerts.Report(ctx, chatKey(id), false, "Zalo đã nhận lại tin khách mới của tài khoản bị lỗi trước đó ("+chatKey(id)+").")
		}
	}
	return failed, false, reason
}

// escalate mails the lead to the owner of a chat that keeps failing and tells the admins. It
// reports whether that person now has the lead.
func (n *InquiryNotifier) escalate(ctx context.Context, item *domain.Notification, staff []Staff, chatID string, text note, cause error) bool {
	who, outcome, has := "chat cấu hình sẵn, không gắn tài khoản", "Không có email để gửi thay.", false
	if i := slices.IndexFunc(staff, func(s Staff) bool { return s.ChatID == chatID }); i >= 0 {
		who = fmt.Sprintf("%s (%s)", staff[i].Name, staff[i].Email)
		if err := n.mailOne(ctx, item, staff[i].Email, text); err != nil {
			outcome = "Gửi email thay cũng lỗi."
		} else {
			item.Delivered = append(item.Delivered, chatID) // has it: no more chat retries
			outcome, has = "Đã gửi tin khách qua email cho người này.", true
		}
	}
	if n.alerts != nil {
		n.alerts.Report(ctx, chatKey(chatID), true, fmt.Sprintf("Không gửi được tin khách mới qua Zalo cho %s.\nMã: %s\nLỗi: %s\n%s\nChuyển dev kiểm tra.",
			who, chatKey(chatID), cut(cause.Error(), 300), outcome))
	}
	return has
}

// chatKey names a chat in alerts and logs without writing the whole id.
func chatKey(id string) string {
	return "lead-chat-" + id[max(0, len(id)-4):]
}

// adminsOffChat is every admin mailbox, from the allowlist and from the accounts, that no Zalo
// message will reach.
func (n *InquiryNotifier) adminsOffChat(staff []Staff) []string {
	skip := map[string]bool{}
	all := slices.Clone(n.mailTo)
	for _, s := range staff {
		if s.ChatID != "" && n.chat != nil {
			skip[strings.ToLower(s.Email)] = true
		}
		if s.Admin {
			all = append(all, s.Email)
		}
	}
	var out []string
	for _, to := range all {
		if key := strings.ToLower(to); !skip[key] {
			skip[key] = true
			out = append(out, to)
		}
	}
	return out
}

// mailOne sends the lead to one mailbox unless it already has it.
func (n *InquiryNotifier) mailOne(ctx context.Context, item *domain.Notification, to string, text note) error {
	if n.mail == nil {
		return fmt.Errorf("not set up")
	}
	mark := mailed + strings.ToLower(to)
	if slices.Contains(item.Delivered, mark) {
		return nil
	}
	sendCtx, cancel := context.WithTimeout(ctx, mailTimeout)
	defer cancel()
	msg := text.Mail
	msg.Recipient = to
	plain, page := mailhtml.Render(msg)
	if err := n.mail.SendRich(sendCtx, to, notifySubject, plain, page); err != nil {
		return err
	}
	item.Delivered = append(item.Delivered, mark)
	return nil
}

// sendMail succeeds when at least one admin mailbox has it.
func (n *InquiryNotifier) sendMail(ctx context.Context, item *domain.Notification, text note) error {
	// An admin known only from the accounts may have it already.
	sent := slices.ContainsFunc(item.Delivered, func(d string) bool { return strings.HasPrefix(d, mailed) })
	if !sent && (n.mail == nil || len(n.mailTo) == 0) {
		return fmt.Errorf("not set up")
	}
	var last error
	for _, to := range n.mailTo {
		if err := n.mailOne(ctx, item, to, text); err != nil {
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

func (n *InquiryNotifier) note(item *domain.Notification) note {
	var answers map[string]any
	_ = json.Unmarshal(item.QualifyData, &answers) // extra detail only; a bad value is left out
	answer := func(key string) string {
		s, _ := answers[key].(string)
		return strings.TrimSpace(s)
	}

	var b zalobot.Builder
	var fields []mailhtml.Field
	// line adds a "label: value" line to the chat and the mail; boldValue makes the value bold in
	// the chat (who to call), the rest is plain.
	line := func(label, value string, boldValue bool) {
		if value == "" {
			return
		}
		b.Write(label + ": ")
		if boldValue {
			b.Write(value+"\n", "b")
		} else {
			b.Write(value + "\n")
		}
		if label != "GẤP" { // the mail shows urgency as a box, not a row
			fields = append(fields, mailhtml.Field{Label: label, Value: value})
		}
	}
	deref := func(s *string) string {
		if s == nil {
			return ""
		}
		return strings.TrimSpace(*s)
	}
	tail := "Xem: " + n.siteURL + "/admin/inquiries"

	b.Write("Khách mới cần gọi lại\n", "b", "f_18")
	urgency := answer("urgency")
	if when := urgentLabels[urgency]; when != "" {
		b.Write("GẤP: "+when+"\n", "b", "c_f27806")
	}
	b.Write(divider + "\n")
	line("Tên", cut(item.Name, maxName), true)
	line("SĐT", item.Phone, true)
	line("Email", cut(deref(item.Email), 100), false)
	interest := item.Interest
	for _, fallback := range []string{answer("entityName"), answer("service"), leadLabel(item.LeadType)} {
		if interest == "" {
			interest = fallback
		}
	}
	line("Quan tâm", cut(interest, 200), false)
	line("Khu vực", cut(answer("khuVuc"), 100), false)
	line("Muốn liên hệ qua", label(contactLabels, answer("contactPreference")), false)
	if urgentLabels[urgency] == "" {
		line("Thời gian", label(timingLabels, urgency), false)
	}
	// What is left of the 2000 characters after the lines still to come, shared by the two free texts.
	room := maxText - b.Len() - len([]rune(tail)) - 120
	msgLimit := min(maxMessage, max(room*2/5, 0))
	if msg := strings.TrimSpace(cut(deref(item.Message), msgLimit)); msg != "" && msgLimit > 0 {
		line("Lời nhắn", msg, false)
		room -= len([]rune(msg))
	}
	if brief, limit := answer("brief"), min(maxBrief, max(room, 0)); brief != "" && limit > 0 {
		brief = cut(brief, limit)
		b.Write(brief + "\n")
		fields = append(fields, mailhtml.Field{Value: brief})
	}
	// Footer of the chat message: when it came, how many files, then the link.
	sent := item.CreatedAt.In(vietnam).Format("15:04 02/01")
	foot := "Gửi lúc " + sent
	if item.Attachments > 0 {
		foot += fmt.Sprintf(" · %d tệp", item.Attachments)
		fields = append(fields, mailhtml.Field{Label: "Đính kèm", Value: fmt.Sprintf("%d tệp", item.Attachments)})
	}
	fields = append(fields, mailhtml.Field{Label: "Gửi lúc", Value: sent})
	b.Write(divider + "\n")
	b.Write(foot + "\n")
	for i := range fields {
		switch fields[i].Label {
		case "SĐT":
			fields[i].Href, fields[i].Mono = telHref(fields[i].Value), true
		case "Email":
			if !strings.ContainsAny(fields[i].Value, " \t\r\n\"'<>") {
				fields[i].Href = "mailto:" + fields[i].Value
			}
		}
	}
	mail := mailhtml.Message{
		Kind:      "Khách mới",
		Reason:    "bạn là người nhận tin khách mới của ELC",
		Preheader: strings.TrimSpace(item.Name + " " + item.Phone),
		Title:     "Khách mới cần gọi lại",
		Buttons:   []mailhtml.Button{{Label: "Xem khách trong admin", URL: n.siteURL + "/admin/inquiries"}},
	}
	// Who to call and what they want first; what they wrote and when after.
	var who, more []mailhtml.Field
	for _, f := range fields {
		switch f.Label {
		case "Tên", "SĐT", "Email", "Quan tâm", "Khu vực", "Muốn liên hệ qua", "Thời gian":
			who = append(who, f)
		default:
			more = append(more, f)
		}
	}
	mail.Tiles = [][]mailhtml.Field{who, more}
	// A phone that can be dialled gets the main button; the admin link goes quiet beside it.
	if tel := telHref(item.Phone); tel != "" {
		call := "Gọi " + strings.TrimSpace(cut(item.Name, 24))
		mail.Buttons = []mailhtml.Button{{Label: call, URL: tel}, {Label: "Xem khách trong admin", URL: n.siteURL + "/admin/inquiries", Secondary: true}}
	}
	if when := urgentLabels[urgency]; when != "" {
		mail.Notice = &mailhtml.Notice{Tone: mailhtml.ToneWarn, Text: "Khách muốn được gọi " + when + "."}
	}
	b.Write(tail)
	return note{Chat: b.Rich(), Mail: mail}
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
