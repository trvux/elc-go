package infrastructure

import (
	"mime"
	"strings"
	"testing"
)

func TestBuildMessage_EncodesANonASCIISubject(t *testing.T) {
	const subject = "Đăng nhập dienmayelc.com.vn"
	msg := buildMessage("no-reply@example.com", "a@example.com", subject, "nội dung")

	header, body, _ := strings.Cut(msg, "\r\n\r\n")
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
	if body != "nội dung" {
		t.Fatalf("the body must stay UTF-8 as written: %q", body)
	}
}

func TestBuildMessage_LeavesAnASCIISubjectAlone(t *testing.T) {
	msg := buildMessage("f@example.com", "t@example.com", "Plain subject", "x")
	if !strings.Contains(msg, "\r\nSubject: Plain subject\r\n") {
		t.Fatalf("an ASCII subject changed:\n%s", msg)
	}
}

// A subject carrying a line break must not start a new header line (header injection).
func TestBuildMessage_ASubjectCannotAddAHeader(t *testing.T) {
	msg := buildMessage("f@example.com", "t@example.com", "hi\r\nBcc: evil@example.com", "x")
	header, _, _ := strings.Cut(msg, "\r\n\r\n")
	for _, l := range strings.Split(header, "\r\n") {
		if strings.HasPrefix(l, "Bcc:") {
			t.Fatalf("the subject added a header: %q", l)
		}
	}
}
