package infrastructure

import (
	"bufio"
	"context"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strings"
	"testing"
	"time"
)

// TestSMTPEmailSender_send_RespectsContextCancellation proves an explicit
// ctx cancellation (not just ctx reaching its deadline) unblocks send()
// promptly, well before the ceiling — the exact gap code review found in
// the first version of the context.WithDeadline-only rewrite of this
// function (see docs/rfc/2026-09-02-backend-code-review-round2.md §3.5).
// The fake server here accepts the TCP connection but never writes the SMTP
// greeting, so send() would otherwise block inside smtp.NewClient reading
// that greeting until conn's deadline fires.
func TestSMTPEmailSender_send_RespectsContextCancellation(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		// Deliberately never write anything and never close — simulates a
		// hung SMTP server that accepted the connection but never responds.
		<-context.Background().Done()
		_ = conn
	}()

	host, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatalf("split addr: %v", err)
	}

	sender := &SMTPEmailSender{
		host: host, port: port, from: "from@example.com",
		auth: smtp.PlainAuth("", "user", "pass", host),
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(150 * time.Millisecond)
		cancel()
	}()

	start := time.Now()
	err = sender.send(ctx, smtpLoginTimeout, "to@example.com", "subject", "body", "<p>body</p>")
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected an error from a server that never responds")
	}
	// the ceiling is 10s — if cancellation weren't observed, this would
	// take that long (or the ctx.Deadline() computed at call start, which
	// there isn't one of here since ctx has no deadline, only Done()).
	// Generous upper bound to stay non-flaky under CI load while still
	// clearly proving cancellation was honored, not the ceiling.
	if elapsed > 3*time.Second {
		t.Errorf("send() took %v to return after ctx was canceled at ~150ms — cancellation was not observed promptly", elapsed)
	}
}

// SendText is send() under another name; this only proves it is wired to the same code, by
// failing the same way when nothing listens.
func TestSMTPEmailSender_SendText_ReportsADialError(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	ln.Close() // nothing listens on this port any more

	sender := &SMTPEmailSender{host: host, port: port, from: "from@example.com", auth: smtp.PlainAuth("", "u", "p", host)}
	if err := sender.SendText(context.Background(), "to@example.com", "subject", "body"); err == nil {
		t.Fatal("expected a dial error")
	}
}

// fakeSMTP speaks just enough SMTP (EHLO, AUTH PLAIN, MAIL, RCPT, DATA, QUIT) to take one mail,
// and hands back what it was sent.
func fakeSMTP(t *testing.T) (host, port string, mail <-chan [3]string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { ln.Close() })
	got := make(chan [3]string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		r := bufio.NewReader(conn)
		say := func(line string) { _, _ = io.WriteString(conn, line+"\r\n") }
		var from, rcpt string
		say("220 fake ESMTP")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			switch cmd := strings.ToUpper(strings.TrimSpace(line)); {
			case strings.HasPrefix(cmd, "EHLO"):
				say("250-fake")
				say("250 AUTH PLAIN")
			case strings.HasPrefix(cmd, "AUTH"):
				say("235 ok")
			case strings.HasPrefix(cmd, "MAIL FROM:"):
				from = strings.TrimSpace(line[len("MAIL FROM:"):])
				say("250 ok")
			case strings.HasPrefix(cmd, "RCPT TO:"):
				rcpt = strings.TrimSpace(line[len("RCPT TO:"):])
				say("250 ok")
			case cmd == "DATA":
				say("354 go ahead")
				var data strings.Builder
				for {
					l, err := r.ReadString('\n')
					if err != nil || l == ".\r\n" {
						break
					}
					data.WriteString(l)
				}
				got <- [3]string{from, rcpt, data.String()}
				say("250 queued")
			case cmd == "QUIT":
				say("221 bye")
				return
			}
		}
	}()
	host, port, _ = net.SplitHostPort(ln.Addr().String())
	return host, port, got
}

// An alert goes through a whole SMTP conversation as a text + HTML UTF-8 mail whose Subject is
// ASCII-safe (RFC 2047), because header lines must not carry raw UTF-8.
func TestSMTPEmailSender_SendText_DeliversAMailWithAnEncodedSubject(t *testing.T) {
	host, port, mail := fakeSMTP(t)
	sender := NewSMTPEmailSender(host, port, "user", "pass", "no-reply@example.com", "https://example.com")

	if err := sender.SendText(context.Background(), "admin@example.com", "ELC: sự cố định tuyến", "Trang web có sự cố.\nKhách vẫn xem được."); err != nil {
		t.Fatalf("SendText: %v", err)
	}
	select {
	case m := <-mail:
		from, rcpt, data := m[0], m[1], m[2]
		if !strings.Contains(from, "no-reply@example.com") || !strings.Contains(rcpt, "admin@example.com") {
			t.Errorf("envelope: from %q, to %q", from, rcpt)
		}
		header, _, _ := strings.Cut(data, "\r\n\r\n")
		if !strings.Contains(header, "Subject: =?utf-8?q?") {
			t.Errorf("Subject is not encoded:\n%s", header)
		}
		parts := readParts(t, data)
		// SMTP carries line breaks as CRLF.
		if got := strings.ReplaceAll(strings.TrimSpace(parts["text/plain"]), "\r\n", "\n"); got != "Trang web có sự cố.\nKhách vẫn xem được." {
			t.Errorf("text part: %q", got)
		}
		if h := parts["text/html"]; !strings.Contains(h, "<h1") || !strings.Contains(h, "Khách vẫn xem được.") || !strings.Contains(h, "cid:elc-logo") {
			t.Errorf("html part has no title, alert text or logo reference: %q", h)
		}
		if png := parts["image/png"]; len(png) < 100 || png[1:4] != "PNG" {
			t.Errorf("the logo did not arrive as a PNG part")
		}
		for _, line := range strings.Split(header, "\r\n") {
			for _, r := range line {
				if r > 127 {
					t.Errorf("non-ASCII character in a header line: %q", line)
					break
				}
			}
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the fake server never got a mail")
	}
}

// hungSMTP accepts connections and never says a word.
func hungSMTP(t *testing.T) *SMTPEmailSender {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { c.Close() })
		}
	}()
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	return &SMTPEmailSender{host: host, port: port, from: "f@example.com", auth: smtp.PlainAuth("", "u", "p", host)}
}

func timeIt(f func() error) (time.Duration, error) {
	start := time.Now()
	err := f()
	return time.Since(start), err
}

// Login mail and alert mail have different ceilings: login waits on a user, alerts may be slow.
func TestSMTPEmailSender_CeilingDiffersByKindOfMail(t *testing.T) {
	s := hungSMTP(t)
	s.loginTimeout, s.textTimeout = 150*time.Millisecond, 700*time.Millisecond

	d, err := timeIt(func() error { return s.SendMagicLink(context.Background(), "to@example.com", "tok", "123456") })
	if err == nil || d < 100*time.Millisecond || d > 500*time.Millisecond {
		t.Errorf("SendMagicLink: err=%v after %v, want failure near the login ceiling (150ms)", err, d)
	}
	d, err = timeIt(func() error { return s.SendText(context.Background(), "to@example.com", "s", "b") })
	if err == nil || d < 500*time.Millisecond || d > 2*time.Second {
		t.Errorf("SendText: err=%v after %v, want failure near the text ceiling (700ms)", err, d)
	}
}

func TestSMTPEmailSender_ShorterContextDeadlineBeatsCeiling(t *testing.T) {
	s := hungSMTP(t)
	s.textTimeout = 10 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	d, err := timeIt(func() error { return s.SendText(ctx, "to@example.com", "s", "b") })
	if err == nil || d > 2*time.Second {
		t.Errorf("err=%v after %v, want the 120ms ctx deadline to win", err, d)
	}
}

func TestSMTPEmailSender_DefaultCeilings(t *testing.T) {
	if smtpLoginTimeout != 10*time.Second || smtpTextTimeout != 30*time.Second {
		t.Fatalf("login %v, text %v", smtpLoginTimeout, smtpTextTimeout)
	}
}

// readParts splits a mail into its decoded bodies by content type, looking inside nested
// multiparts (the HTML sits in multipart/related with the logo).
func readParts(t *testing.T, data string) map[string]string {
	t.Helper()
	msg, err := mail.ReadMessage(strings.NewReader(data))
	if err != nil {
		t.Fatalf("parse mail: %v", err)
	}
	out := map[string]string{}
	var walk func(header textproto.MIMEHeader, body io.Reader)
	walk = func(header textproto.MIMEHeader, body io.Reader) {
		kind, params, err := mime.ParseMediaType(header.Get("Content-Type"))
		if err != nil {
			t.Fatalf("content type %q: %v", header.Get("Content-Type"), err)
		}
		if strings.HasPrefix(kind, "multipart/") {
			mr := multipart.NewReader(body, params["boundary"])
			for {
				p, err := mr.NextPart()
				if err != nil {
					return
				}
				walk(p.Header, p)
			}
		}
		var r io.Reader = body
		switch header.Get("Content-Transfer-Encoding") {
		case "quoted-printable":
			r = quotedprintable.NewReader(body)
		case "base64":
			r = base64.NewDecoder(base64.StdEncoding, body)
		}
		raw, _ := io.ReadAll(r)
		out[kind] = string(raw)
	}
	walk(textproto.MIMEHeader(msg.Header), msg.Body)
	return out
}
