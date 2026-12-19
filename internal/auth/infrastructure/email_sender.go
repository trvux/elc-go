package infrastructure

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/smtp"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/u-huey/elc-go/internal/auth/domain"
	"github.com/u-huey/elc-go/internal/platform/mailhtml"
)

// net/smtp has no built-in deadline, so a hung/slow provider would otherwise block the request
// (and its goroutine/DB connection) until the OS TCP timeout. These are ceilings: a shorter ctx
// deadline still wins.
//
// smtpLoginTimeout is for login mail, sent while the user waits on the request.
// smtpTextTimeout is for SendText (platform/alert): above the 25s each alert recipient gets
// (elc-go#74); at 10s the sender cut those mails off whatever the caller allowed.
var vietnam = time.FixedZone("ICT", 7*60*60) // the image may carry no tzdata

const (
	smtpLoginTimeout = 10 * time.Second
	smtpTextTimeout  = 30 * time.Second
)

// SMTPEmailSender sends real emails over SMTP — works with any provider that
// speaks SMTP (Gmail app password, Amazon SES, Resend, SendGrid, ...), so
// swapping providers later is a config change, not a code change.
type SMTPEmailSender struct {
	host       string
	port       string
	username   string
	password   string
	from       string
	appBaseURL string
	auth       smtp.Auth

	// Ceilings per kind of mail; zero means the smtpLoginTimeout / smtpTextTimeout constants.
	loginTimeout, textTimeout time.Duration
}

var _ domain.EmailSender = (*SMTPEmailSender)(nil)

func NewSMTPEmailSender(host, port, username, password, from, appBaseURL string) *SMTPEmailSender {
	return &SMTPEmailSender{
		host:       host,
		port:       port,
		username:   username,
		password:   password,
		from:       from,
		appBaseURL: appBaseURL,
		auth:       smtp.PlainAuth("", username, password, host),
	}
}

// SendMagicLink emails both redemption paths for the same token: a clickable
// link carrying the raw token in a URL fragment (never a query param — see
// application.RequestMagicLink) and the 6-digit code for manual entry.
func (s *SMTPEmailSender) SendMagicLink(ctx context.Context, to string, rawToken string, code string) error {
	link := fmt.Sprintf("%s/magic-link#%s", s.appBaseURL, rawToken)
	now := time.Now().In(vietnam)
	subject := code + " là mã đăng nhập ELC của bạn" // the code first, so the lock screen shows it
	text, page := mailhtml.Render(mailhtml.Message{
		Kind:       "Đăng nhập",
		Preheader:  "Bấm nút để đăng nhập, hoặc nhập mã. Hết hạn sau 10 phút.",
		Title:      "Đăng nhập ELC",
		Paragraphs: []string{"Bấm nút bên dưới để vào tài khoản. Đường dẫn hết hạn sau 10 phút."},
		Buttons:    []mailhtml.Button{{Label: "Đăng nhập", URL: link}},
		CodeHint:   "Không bấm được? Nhập mã này vào trang đăng nhập.",
		Code:       code,
		Tiles: [][]mailhtml.Field{{
			{Label: "Tài khoản", Value: to},
			{Label: "Gửi lúc", Value: now.Format("15:04 02/01/2006") + " (giờ Việt Nam)"},
			{Label: "Hết hạn lúc", Value: now.Add(10 * time.Minute).Format("15:04"), Mono: true},
		}},
		Sections: []mailhtml.Section{
			{Heading: "Nếu không phải bạn", Body: "Bỏ qua mail này, không cần làm gì thêm. Đường dẫn và mã tự hết hạn."},
		},
		Recipient: to,
		Reason:    "có người nhập địa chỉ này để đăng nhập ELC",
	})
	return s.send(ctx, orDefault(s.loginTimeout, smtpLoginTimeout), to, subject, text, page)
}

// SendText sends a mail whose plain text is the caller's body; its HTML is that text laid out as a
// title and paragraphs. platform/alert uses it,
// so alerts go out over the same SMTP account and timeouts as the login mails. A header line
// must be ASCII (RFC 5322), so a Vietnamese subject goes out RFC 2047 encoded.
func (s *SMTPEmailSender) SendText(ctx context.Context, to, subject, body string) error {
	m := mailhtml.FromText(body)
	m.Recipient = to
	return s.send(ctx, orDefault(s.textTimeout, smtpTextTimeout), to, subject, body, mailhtml.RenderHTML(m))
}

// SendRich sends a mail with both bodies; the reader's client shows the HTML and falls back to the
// text. The caller builds both from one mailhtml.Message.
func (s *SMTPEmailSender) SendRich(ctx context.Context, to, subject, text, page string) error {
	return s.send(ctx, orDefault(s.textTimeout, smtpTextTimeout), to, subject, text, page)
}

func orDefault(d, def time.Duration) time.Duration {
	if d == 0 {
		return def
	}
	return d
}

// send is a context-aware reimplementation of smtp.SendMail's steps
// (dial -> optional STARTTLS -> auth -> mail/rcpt/data -> quit), because
// smtp.SendMail itself accepts no context and has no way to bound how long
// it blocks. The previous version wrapped smtp.SendMail in a goroutine +
// select on ctx.Done(), but that only made the *caller* stop waiting — the
// goroutine (and its underlying TCP connection) kept running in the
// background until the OS eventually timed it out on its own, sometimes
// minutes later. Here, DialContext bounds the connection step directly, and
// conn.SetDeadline bounds every read/write of the SMTP conversation that
// follows: once the deadline passes, whatever blocking call is in flight on
// this same goroutine fails immediately with an i/o timeout — no separate
// goroutine ever exists to leak. See
// docs/rfc/2026-09-02-backend-code-review-round2.md §3.5.
func (s *SMTPEmailSender) send(ctx context.Context, limit time.Duration, to, subject, text, page string) error {
	msg := buildMultipart(s.from, to, subject, text, page)
	addr := s.host + ":" + s.port

	deadline := time.Now().Add(limit)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}

	dialCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(dialCtx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("smtp dial %s: %w", addr, err)
	}
	defer conn.Close()

	if err := conn.SetDeadline(deadline); err != nil {
		return fmt.Errorf("smtp set deadline: %w", err)
	}

	// conn.SetDeadline above bounds the conversation by wall-clock time, but
	// an explicit ctx cancellation (as opposed to ctx merely reaching its
	// deadline — e.g. the caller's own request context canceled because the
	// client disconnected) needs its own watch: it can fire earlier than
	// `deadline` and nothing else here re-checks ctx once the TCP connection
	// is open. This goroutine's lifetime is bounded by construction — it
	// always exits via whichever of ctx.Done()/done fires first, and done is
	// guaranteed to close (via the defer below) by the time this function
	// returns — so, unlike the old goroutine+select design this function
	// itself replaced, it can never outlive the call and cannot leak.
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.SetDeadline(time.Now())
		case <-done:
		}
	}()

	client, err := smtp.NewClient(conn, s.host)
	if err != nil {
		return fmt.Errorf("smtp new client: %w", err)
	}
	defer client.Close()

	if ok, _ := client.Extension("STARTTLS"); ok {
		if err := client.StartTLS(&tls.Config{ServerName: s.host}); err != nil {
			return fmt.Errorf("smtp starttls: %w", err)
		}
	}
	if err := client.Auth(s.auth); err != nil {
		return fmt.Errorf("smtp auth: %w", err)
	}
	if err := client.Mail(s.from); err != nil {
		return fmt.Errorf("smtp mail from: %w", err)
	}
	if err := client.Rcpt(to); err != nil {
		return fmt.Errorf("smtp rcpt to: %w", err)
	}
	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("smtp data: %w", err)
	}
	if _, err := w.Write([]byte(msg)); err != nil {
		return fmt.Errorf("smtp write body: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("smtp close body: %w", err)
	}
	return client.Quit()
}

// buildMessage is the whole mail as it goes over SMTP. A header line must be ASCII (RFC 5322), so
// a subject with Vietnamese letters is RFC 2047 encoded; the same encoding turns a line break in
// the subject into escape characters, so a subject can never start another header.
func buildMessage(from, to, subject, body string) string {
	return fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n%s",
		from, to, mime.QEncoding.Encode("utf-8", subject), body)
}

// buildMultipart is a mail with a plain-text and an HTML body (multipart/alternative, the HTML
// last so a client prefers it). Both go as quoted-printable: HTML lines are far longer than the
// 998 characters a mail line may have, and the Vietnamese letters stay intact.
func buildMultipart(from, to, subject, text, page string) string {
	outer, inner := boundary(), boundary()

	var b strings.Builder
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\n", from, to, mime.QEncoding.Encode("utf-8", subject))
	fmt.Fprintf(&b, "Content-Type: multipart/alternative; boundary=%q\r\n\r\n", outer)
	fmt.Fprintf(&b, "--%s\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n%s\r\n", outer, quoted(text))
	// The HTML and the logo it shows travel together (multipart/related), so the logo needs no
	// remote image load.
	fmt.Fprintf(&b, "--%s\r\nContent-Type: multipart/related; boundary=%q\r\n\r\n", outer, inner)
	fmt.Fprintf(&b, "--%s\r\nContent-Type: text/html; charset=UTF-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n%s\r\n", inner, quoted(page))
	for _, img := range []struct {
		cid  string
		data []byte
	}{{mailhtml.LogoCID, mailhtml.LogoPNG}, {mailhtml.LogoDarkCID, mailhtml.LogoDarkPNG}} {
		fmt.Fprintf(&b, "--%s\r\nContent-Type: image/png; name=\"%s.png\"\r\nContent-Transfer-Encoding: base64\r\nContent-ID: <%s>\r\nContent-Disposition: inline; filename=\"%s.png\"\r\n\r\n%s\r\n", inner, img.cid, img.cid, img.cid, wrap76(base64.StdEncoding.EncodeToString(img.data)))
	}
	fmt.Fprintf(&b, "--%s--\r\n--%s--\r\n", inner, outer)
	return b.String()
}

func boundary() string {
	var raw [12]byte
	_, _ = rand.Read(raw[:])
	return "elc-" + hex.EncodeToString(raw[:])
}

// wrap76 breaks base64 into the 76-character lines a mail body allows.
func wrap76(s string) string {
	var b strings.Builder
	for len(s) > 76 {
		b.WriteString(s[:76] + "\r\n")
		s = s[76:]
	}
	return b.String() + s
}

func quoted(s string) string {
	var buf bytes.Buffer
	w := quotedprintable.NewWriter(&buf)
	_, _ = w.Write([]byte(s))
	_ = w.Close()
	return buf.String()
}

// LogEmailSender is the fallback used when SMTP isn't configured (local dev
// without real credentials). It logs the link instead of sending it, so
// development isn't blocked on having a mailbox set up.
type LogEmailSender struct {
	log        *zap.Logger
	appBaseURL string
}

var _ domain.EmailSender = (*LogEmailSender)(nil)

func NewLogEmailSender(log *zap.Logger, appBaseURL string) *LogEmailSender {
	return &LogEmailSender{log: log, appBaseURL: appBaseURL}
}

func (s *LogEmailSender) SendMagicLink(ctx context.Context, to string, rawToken string, code string) error {
	link := fmt.Sprintf("%s/magic-link#%s", s.appBaseURL, rawToken)
	s.log.Warn("SMTP not configured — logging magic link instead of emailing it",
		zap.String("to", to), zap.String("code", code), zap.String("link", link))
	return nil
}
