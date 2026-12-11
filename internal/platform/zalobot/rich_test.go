package zalobot

import (
	"context"
	"strings"
	"testing"
)

func TestBuilder_OffsetsCountUTF16UnitsNotRunes(t *testing.T) {
	var b Builder
	b.Write("😀 ").Write("Tên", "b") // the emoji is 2 UTF-16 units, 1 rune
	r := b.Rich()
	if len(r.Styles) != 1 || r.Styles[0].Start != 3 || r.Styles[0].Len != 3 {
		t.Fatalf("styles %+v, want start 3 len 3", r.Styles)
	}
	if r.Text != "😀 Tên" {
		t.Errorf("text %q", r.Text)
	}
}

func TestBuilder_CutsStylesWithTheTextAt2000(t *testing.T) {
	var b Builder
	b.Write("a", "b").Write(strings.Repeat("x", 3000), "i").Write("tail", "b")
	r := b.Rich()
	if n := len([]rune(r.Text)); n != 2000 {
		t.Fatalf("text has %d characters", n)
	}
	for _, s := range r.Styles {
		if s.Start+s.Len > 1999 {
			t.Errorf("style %+v reaches past the kept text", s)
		}
	}
	if len(r.Styles) != 2 {
		t.Errorf("the style after the cut should be dropped: %+v", r.Styles)
	}
}

func TestSendRich_SendsTextStyles(t *testing.T) {
	srv, calls := serve(t, 200, `{"ok":true}`)
	var b Builder
	b.Write("Khách ", "b", "c_f27806").Write("mới")
	if err := New(srv.URL, testToken, srv.Client()).SendRich(context.Background(), "c", b.Rich()); err != nil {
		t.Fatal(err)
	}
	body := (*calls)[0].Body
	styles, _ := body["text_styles"].([]any)
	if len(styles) != 1 || body["text"] != "Khách mới" || body["parse_mode"] != nil {
		t.Errorf("body %v", body)
	}
}

func TestSendRich_FallsBackToPlainTextWhenZaloRefusesTheStyles(t *testing.T) {
	srv, calls := serve(t, 200, `{"ok":false,"error_code":400,"description":"bad text_styles"}`)
	var b Builder
	b.Write("x", "b")
	err := New(srv.URL, testToken, srv.Client()).SendRich(context.Background(), "c", b.Rich())
	if err == nil || len(*calls) != 2 {
		t.Fatalf("want a styled try then a plain try (both refused here): err=%v calls=%d", err, len(*calls))
	}
	if _, has := (*calls)[1].Body["text_styles"]; has {
		t.Errorf("the second try still carries styles")
	}
}

func TestSendRich_DoesNotRetryWhenTheQuotaOrChatIsTheProblem(t *testing.T) {
	for _, code := range []string{"429", "410", "422", "401"} {
		srv, calls := serve(t, 200, `{"ok":false,"error_code":`+code+`}`)
		var b Builder
		b.Write("x", "b")
		if err := New(srv.URL, testToken, srv.Client()).SendRich(context.Background(), "c", b.Rich()); err == nil || len(*calls) != 1 {
			t.Errorf("code %s: err=%v calls=%d, want one failed call", code, err, len(*calls))
		}
	}
}
