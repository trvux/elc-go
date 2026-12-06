//go:build integration

package infrastructure

import (
	"context"
	"os"
	"testing"
	"time"
)

// Sends one real mail through the real SMTP account. It is skipped unless SMTP_HOST and
// ALERT_TEST_TO are set, and it never prints the password. Run it by hand:
//
//	set -a; . ./smtp.env; set +a   # SMTP_HOST, SMTP_PORT, SMTP_USERNAME, SMTP_PASSWORD, SMTP_FROM
//	ALERT_TEST_TO=you@example.com go test -tags integration -run RealServer -v ./internal/auth/infrastructure/
func TestSMTPEmailSender_SendText_RealServer(t *testing.T) {
	host, to := os.Getenv("SMTP_HOST"), os.Getenv("ALERT_TEST_TO")
	if host == "" || to == "" {
		t.Skip("set SMTP_HOST (and the other SMTP_* variables) and ALERT_TEST_TO to send a real mail")
	}
	port := os.Getenv("SMTP_PORT")
	if port == "" {
		port = "587"
	}
	sender := NewSMTPEmailSender(host, port, os.Getenv("SMTP_USERNAME"), os.Getenv("SMTP_PASSWORD"), os.Getenv("SMTP_FROM"), "https://dienmayelc.com.vn")

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	err := sender.SendText(ctx, to, "ELC: thư thử cảnh báo", "Đây là thư thử của đường gửi cảnh báo ELC.\nNếu bạn đọc được, tiêu đề và tiếng Việt hiển thị đúng.")
	if err != nil {
		t.Fatalf("real SMTP send failed: %v", err)
	}
}
