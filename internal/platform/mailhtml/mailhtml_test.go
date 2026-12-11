package mailhtml

import (
	"strings"
	"testing"
)

func TestRender_EscapesWhatACustomerTyped(t *testing.T) {
	_, page := Render(Message{
		Title: `<script>alert(1)</script>`,
		Tiles: [][]Field{{{Label: "Lời nhắn", Value: "a <b>bold</b>\nsecond line"}, {Value: `"><img src=x onerror=1>`}}},
	})
	for _, bad := range []string{"<script>", "<b>bold", "<img src=x"} {
		if strings.Contains(page, bad) {
			t.Errorf("unescaped %q in the HTML", bad)
		}
	}
	if !strings.Contains(page, "second line") || !strings.Contains(page, "<br>") {
		t.Errorf("a line break in a value should become <br>")
	}
}

func TestRender_OnlyHTTPLinksBecomeAButton(t *testing.T) {
	for _, u := range []string{"javascript:alert(1)", "data:text/html,x", "//evil.example", "/admin", ""} {
		_, page := Render(Message{Buttons: []Button{{Label: "Mở", URL: u}}})
		if strings.Contains(page, `class="b1a"`) {
			t.Errorf("url %q became a button", u)
		}
	}
	_, page := Render(Message{Buttons: []Button{{Label: "Mở", URL: "https://dienmayelc.com.vn/x?a=1&b=2"}}})
	if !strings.Contains(page, `href="https://dienmayelc.com.vn/x?a=1&amp;b=2"`) {
		t.Errorf("a good link is missing or not escaped: %s", page)
	}
}

func TestRender_FieldHrefOnlyTelMailtoHTTP(t *testing.T) {
	_, page := Render(Message{Tiles: [][]Field{{
		{Label: "SĐT", Value: "0901 234 567", Href: "tel:0901234567"},
		{Label: "Email", Value: "a b", Href: `mailto:a b"x`},
		{Label: "X", Value: "y", Href: "javascript:alert(1)"},
	}}})
	if !strings.Contains(page, `href="tel:0901234567"`) {
		t.Errorf("tel link missing")
	}
	if strings.Contains(page, "javascript:") || strings.Contains(page, `mailto:a b`) {
		t.Errorf("an unsafe href got through")
	}
}

func TestRender_TextAndHTMLCarryTheSameContent(t *testing.T) {
	text, page := Render(Message{
		Title: "Đăng nhập", Paragraphs: []string{"Bấm nút."}, Code: "123456", CodeHint: "Hoặc nhập mã",
		Buttons: []Button{{Label: "Đăng nhập", URL: "https://x.example/a"}}, Note: "Bỏ qua nếu không phải bạn.",
		Tiles: [][]Field{{{Label: "Tên", Value: "An"}}},
	})
	for _, want := range []string{"Đăng nhập", "Bấm nút.", "123456", "https://x.example/a", "Bỏ qua nếu không phải bạn.", "An"} {
		if !strings.Contains(text, want) || !strings.Contains(page, want) {
			t.Errorf("%q missing from text or HTML", want)
		}
	}
	if strings.Contains(text, "<") {
		t.Errorf("markup leaked into the text part: %q", text)
	}
}

func TestFromText_FirstLineIsTheTitle(t *testing.T) {
	m := FromText("Có sự cố\nDòng một\nDòng hai\n\nĐoạn hai")
	if m.Title != "Có sự cố" || len(m.Paragraphs) != 2 || m.Paragraphs[0] != "Dòng một\nDòng hai" {
		t.Errorf("got %+v", m)
	}
}

func TestRender_CallButtonIsATelLinkAndTheSecondOneIsQuiet(t *testing.T) {
	_, page := Render(Message{Title: "Khách", Buttons: []Button{
		{Label: "Gọi An", URL: "tel:0900000000"},
		{Label: "Xem khách", URL: "https://x.example/admin", Secondary: true},
	}})
	if !strings.Contains(page, `href="tel:0900000000"`) || !strings.Contains(page, `class="b1"`) || !strings.Contains(page, `class="b2"`) {
		t.Errorf("want a solid tel button and a quiet admin button: %s", page)
	}
}

func TestRender_FollowsTheDeviceTheme(t *testing.T) {
	_, page := Render(Message{Title: "x"})
	if !strings.Contains(page, "prefers-color-scheme: dark") {
		t.Errorf("no dark-mode rules")
	}
}

func TestRender_HasHeaderWithLogoAndFooterWithContact(t *testing.T) {
	text, page := Render(Message{Kind: "Khách mới", Title: "x"})
	for _, want := range []string{`src="cid:elc-logo"`, `src="cid:elc-logo-dark"`, "Khách mới", "0789 978 898", "dienmayelc.com.vn"} {
		if !strings.Contains(page, want) {
			t.Errorf("HTML missing %q", want)
		}
	}
	if !strings.Contains(text, "0789 978 898") {
		t.Errorf("text part has no footer: %q", text)
	}
	if len(LogoPNG) < 100 || string(LogoPNG[1:4]) != "PNG" {
		t.Errorf("the embedded logo is not a PNG")
	}
}

func TestRender_FooterSaysWhoGotItAndWhy(t *testing.T) {
	text, page := Render(Message{Title: "x", Recipient: "a@example.com", Reason: "bạn là người nhận tin khách mới của ELC",
		Sections: []Section{{Heading: "Nếu không phải bạn", Body: "Bỏ qua."}}})
	for _, want := range []string{"a@example.com", "bạn là người nhận tin khách mới của ELC", "Nếu không phải bạn", "577/15/8 Vườn Lài", "zalo.me/0789978898", "Công ty Cổ phần Giải pháp"} {
		if !strings.Contains(page, want) {
			t.Errorf("HTML missing %q", want)
		}
	}
	if !strings.Contains(text, "Mail này gửi tới a@example.com vì") || !strings.Contains(text, "Nếu không phải bạn\nBỏ qua.") {
		t.Errorf("text part: %q", text)
	}
}
