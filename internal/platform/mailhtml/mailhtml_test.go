package mailhtml

import (
	"strings"
	"testing"
)

func TestRender_EscapesWhatACustomerTyped(t *testing.T) {
	_, page := Render(Message{
		Title:  `<script>alert(1)</script>`,
		Fields: []Field{{Label: "Lời nhắn", Value: "a <b>bold</b>\nsecond line"}, {Value: `"><img src=x onerror=1>`}},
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
		_, page := Render(Message{Button: &Button{Label: "Mở", URL: u}})
		if strings.Contains(page, "<a ") {
			t.Errorf("url %q became a link", u)
		}
	}
	_, page := Render(Message{Button: &Button{Label: "Mở", URL: "https://dienmayelc.com.vn/x?a=1&b=2"}})
	if !strings.Contains(page, `href="https://dienmayelc.com.vn/x?a=1&amp;b=2"`) {
		t.Errorf("a good link is missing or not escaped: %s", page)
	}
}

func TestRender_FieldHrefOnlyTelMailtoHTTP(t *testing.T) {
	_, page := Render(Message{Fields: []Field{
		{Label: "SĐT", Value: "0901 234 567", Href: "tel:0901234567"},
		{Label: "Email", Value: "a b", Href: `mailto:a b"x`},
		{Label: "X", Value: "y", Href: "javascript:alert(1)"},
	}})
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
		Button: &Button{Label: "Đăng nhập", URL: "https://x.example/a"}, Footer: "Bỏ qua nếu không phải bạn.",
		Fields: []Field{{Label: "Tên", Value: "An"}},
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
