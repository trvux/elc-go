package infrastructure

import (
	"mime"
	"strings"
	"testing"
)

func TestBuildMessage_EncodesANonASCIISubject(t *testing.T) {
	const subject = "Đăng nhập dienmayelc.com.vn"
	msg := buildMultipart("no-reply@example.com", "a@example.com", subject, "nội dung", "<p>nội dung</p>")

	header, _, _ := strings.Cut(msg, "\r\n\r\n")
	line := ""
	for _, l := range strings.Split(header, "\r\n") {
		if strings.HasPrefix(l, "Subject: ") {
			line = strings.TrimPrefix(l, "Subject: ")
		}
	}
	if !strings.HasPrefix(line, "=?utf-8?q?") {
		t.Fatalf("Subject is not RFC 2047 encoded: %q", line)
	}
	if decoded, err := new(mime.WordDecoder).DecodeHeader(line); err != nil || decoded != subject {
		t.Fatalf("decoded %q, %v; want %q", decoded, err, subject)
	}
	for _, l := range strings.Split(header, "\r\n") {
		for _, r := range l {
			if r > 127 {
				t.Fatalf("a header line has a character outside ASCII: %q", l)
			}
		}
	}
	if got := readParts(t, msg)["text/plain"]; strings.TrimSpace(got) != "nội dung" {
		t.Fatalf("the text part must decode back to UTF-8 as written: %q", got)
	}
}

func TestBuildMessage_LeavesAnASCIISubjectAlone(t *testing.T) {
	msg := buildMultipart("f@example.com", "t@example.com", "Plain subject", "x", "<p>x</p>")
	if !strings.Contains(msg, "\r\nSubject: Plain subject\r\n") {
		t.Fatalf("an ASCII subject changed:\n%s", msg)
	}
}

// A subject carrying a line break (CRLF or a bare LF or CR) must not start a new header line.
func TestBuildMessage_ASubjectCannotAddAHeader(t *testing.T) {
	for _, subject := range []string{"hi\r\nBcc: evil@example.com", "hi\nBcc: evil@example.com", "hi\rBcc: evil@example.com"} {
		msg := buildMultipart("f@example.com", "t@example.com", subject, "x", "<p>x</p>")
		header, _, _ := strings.Cut(msg, "\r\n\r\n")
		for _, l := range strings.Split(header, "\r\n") {
			if strings.HasPrefix(l, "Bcc:") || strings.ContainsAny(l, "\r\n") {
				t.Fatalf("subject %q added a header or a break: %q", subject, l)
			}
		}
	}
}
