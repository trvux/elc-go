// Package mailhtml builds the HTML and the plain-text body of one ELC mail from the same
// content, so the two cannot drift apart.
//
// Look: design-system of elc-temp (ADR-0012, Rex style): white paper, ink text, a muted second
// tone, a 14px radius, the mono face for data. A mail client reads neither CSS variables nor
// web fonts, so the token values are copied here as plain colours and system font stacks; the
// colours match elc-temp/v2/app/globals.css (--c-paper, --c-ink, --c-muted). Every style is
// inline because Gmail and Outlook drop <style> blocks in places; the one <style> block only
// adds dark mode for clients that read it.
package mailhtml

import (
	"fmt"
	"html"
	"net/url"
	"strings"
)

// Tone picks the colour of a Notice.
type Tone int

const (
	ToneNeutral Tone = iota
	ToneWarn
	ToneBad
)

// Field is one "label: value" line. An empty Label makes it a free paragraph (the customer's
// own words). Href, when set, turns the value into a link (tel:, mailto:).
type Field struct {
	Label, Value, Href string
}

// Notice is a coloured box above the fields: what to read first.
type Notice struct {
	Tone Tone
	Text string
}

// Button is the one action of the mail.
type Button struct {
	Label, URL string
}

// Message is everything one mail says. Empty parts are left out.
type Message struct {
	Preheader  string // the grey preview line in the inbox list
	Title      string
	Notice     *Notice
	Paragraphs []string // plain paragraphs under the title
	Code       string   // a short code to type by hand, shown big in mono, under the button
	CodeHint   string   // the line above the code
	Fields     []Field
	Button     *Button
	Footer     string
}

// palette: values of the elc-temp tokens as hex; email clients do not read oklch or var().
const (
	paper     = "#ffffff"
	page      = "#f4f4f2"
	ink       = "#141412"
	muted     = "#62645e"
	line      = "#dddddc"
	tint      = "#f1f1ef"
	warnBg    = "#fff6e0"
	warnLine  = "#e2b24a"
	badBg     = "#fdecea"
	badLine   = "#d4574d"
	sans      = `-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,'Helvetica Neue',Arial,sans-serif`
	mono      = `ui-monospace,SFMono-Regular,Menlo,Consolas,monospace`
	brandName = "ELC"
)

// Render returns the plain-text body and the HTML body.
func Render(m Message) (text, htmlBody string) {
	return renderText(m), RenderHTML(m)
}

func renderText(m Message) string {
	var b strings.Builder
	if m.Title != "" {
		b.WriteString(m.Title + "\n")
	}
	if m.Notice != nil {
		b.WriteString(m.Notice.Text + "\n")
	}
	for _, p := range m.Paragraphs {
		b.WriteString("\n" + p + "\n")
	}
	if len(m.Fields) > 0 {
		b.WriteString("\n")
	}
	for _, f := range m.Fields {
		if f.Label == "" {
			b.WriteString(f.Value + "\n")
			continue
		}
		fmt.Fprintf(&b, "%s: %s\n", f.Label, f.Value)
	}
	if m.Button != nil {
		fmt.Fprintf(&b, "\n%s: %s\n", m.Button.Label, m.Button.URL)
	}
	if m.Code != "" {
		fmt.Fprintf(&b, "\n%s: %s\n", strings.TrimRight(strings.TrimSpace(m.CodeHint), ":"), m.Code)
	}
	if m.Footer != "" {
		b.WriteString("\n" + m.Footer + "\n")
	}
	return b.String()
}

func esc(s string) string { return html.EscapeString(s) }

// para escapes free text and keeps its line breaks.
func para(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(esc(strings.TrimSpace(s)), "\r\n", "\n"), "\n", "<br>")
}

// safeURL lets only http(s) links through; a mail must never carry a javascript: link built from
// data.
func safeURL(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return "", false
	}
	return u.String(), true
}

// safeHref also accepts tel: and mailto: for the contact fields.
func safeHref(raw string) (string, bool) {
	if strings.HasPrefix(raw, "tel:") || strings.HasPrefix(raw, "mailto:") {
		if strings.ContainsAny(raw, " \t\r\n\"'<>") {
			return "", false
		}
		return raw, true
	}
	return safeURL(raw)
}

// RenderHTML is the HTML body alone.
func RenderHTML(m Message) string {
	var b strings.Builder
	b.WriteString(`<!DOCTYPE html><html lang="vi"><head><meta charset="utf-8">` +
		`<meta name="viewport" content="width=device-width,initial-scale=1">` +
		`<meta name="color-scheme" content="light dark"><meta name="supported-color-schemes" content="light dark">` +
		`<title>` + esc(m.Title) + `</title>` +
		`<style>@media (prefers-color-scheme: dark){` +
		`.bg{background:#10120f!important}.card{background:#10120f!important;border-color:#2c2e2a!important}` +
		`.tx{color:#ececea!important}.mu{color:#959a91!important}.rule{border-color:#2c2e2a!important}` +
		`.box{background:#1b1d1a!important;border-color:#2c2e2a!important;color:#ececea!important}` +
		`.btn{background:#ececea!important;color:#10120f!important}}</style></head>`)
	fmt.Fprintf(&b, `<body class="bg" style="margin:0;padding:0;background:%s;">`, page)
	if m.Preheader != "" {
		fmt.Fprintf(&b, `<div style="display:none;max-height:0;overflow:hidden;opacity:0;color:transparent;">%s</div>`, esc(m.Preheader))
	}
	fmt.Fprintf(&b, `<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0" class="bg" style="background:%s;"><tr><td align="center" style="padding:24px 12px;">`, page)
	fmt.Fprintf(&b, `<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0" class="card" style="max-width:560px;background:%s;border:1px solid %s;border-radius:14px;"><tr><td style="padding:32px 28px;font-family:%s;color:%s;">`, paper, line, sans, ink)

	fmt.Fprintf(&b, `<div class="mu" style="font-size:12px;letter-spacing:.08em;color:%s;margin:0 0 20px;">%s</div>`, muted, brandName)
	if m.Title != "" {
		fmt.Fprintf(&b, `<h1 class="tx" style="margin:0 0 16px;font-size:24px;line-height:1.3;font-weight:500;letter-spacing:-.02em;color:%s;">%s</h1>`, ink, esc(m.Title))
	}
	if n := m.Notice; n != nil {
		bg, bd := tint, line
		switch n.Tone {
		case ToneWarn:
			bg, bd = warnBg, warnLine
		case ToneBad:
			bg, bd = badBg, badLine
		}
		// An inline colour that the dark rule cannot beat would be unreadable on the dark box, so
		// the tinted tones keep a dark text in both schemes and no .box class.
		cls, col := ` class="box"`, ""
		if n.Tone != ToneNeutral {
			cls, col = "", "color:"+ink+";"
		}
		fmt.Fprintf(&b, `<div%s style="margin:0 0 16px;padding:12px 14px;background:%s;border:1px solid %s;border-radius:10px;font-size:15px;line-height:1.5;%s">%s</div>`, cls, bg, bd, col, para(n.Text))
	}
	for _, p := range m.Paragraphs {
		fmt.Fprintf(&b, `<p class="tx" style="margin:0 0 16px;font-size:16px;line-height:1.55;color:%s;">%s</p>`, ink, para(p))
	}
	if m.Button != nil {
		if u, ok := safeURL(m.Button.URL); ok {
			fmt.Fprintf(&b, `<table role="presentation" cellpadding="0" cellspacing="0" border="0" style="margin:0 0 20px;"><tr><td><a class="btn" href="%s" style="display:inline-block;padding:12px 22px;background:%s;color:%s;font-size:15px;font-weight:500;text-decoration:none;border-radius:12px;">%s</a></td></tr></table>`, esc(u), ink, paper, esc(m.Button.Label))
			fmt.Fprintf(&b, `<p class="mu" style="margin:0 0 20px;font-size:12px;line-height:1.5;color:%s;word-break:break-all;">Nếu nút không bấm được, chép đường dẫn này vào trình duyệt:<br>%s</p>`, muted, esc(u))
		}
	}
	if m.Code != "" {
		if m.CodeHint != "" {
			fmt.Fprintf(&b, `<p class="tx" style="margin:0 0 8px;font-size:15px;line-height:1.5;color:%s;">%s</p>`, ink, esc(m.CodeHint))
		}
		fmt.Fprintf(&b, `<div class="box" style="margin:0 0 20px;padding:16px;text-align:center;background:%s;border:1px solid %s;border-radius:10px;font-family:%s;font-size:32px;letter-spacing:.3em;font-weight:500;color:%s;">%s</div>`, tint, line, mono, ink, esc(m.Code))
	}
	if len(m.Fields) > 0 {
		fmt.Fprintf(&b, `<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0" style="margin:0 0 20px;border-top:1px solid %s;" class="rule">`, line)
		for _, f := range m.Fields {
			value := para(f.Value)
			if href, ok := safeHref(f.Href); ok && f.Href != "" {
				value = fmt.Sprintf(`<a href="%s" style="color:inherit;">%s</a>`, esc(href), value)
			}
			if f.Label == "" {
				fmt.Fprintf(&b, `<tr><td colspan="2" class="tx rule" style="padding:12px 0;border-bottom:1px solid %s;font-size:15px;line-height:1.55;color:%s;">%s</td></tr>`, line, ink, value)
				continue
			}
			fmt.Fprintf(&b, `<tr><td class="mu rule" valign="top" width="34%%" style="padding:10px 12px 10px 0;border-bottom:1px solid %s;font-size:13px;color:%s;">%s</td>`+
				`<td class="tx rule" valign="top" style="padding:10px 0;border-bottom:1px solid %s;font-size:15px;line-height:1.5;color:%s;">%s</td></tr>`,
				line, muted, esc(f.Label), line, ink, value)
		}
		b.WriteString(`</table>`)
	}
	if m.Footer != "" {
		fmt.Fprintf(&b, `<p class="mu" style="margin:0;font-size:12px;line-height:1.5;color:%s;">%s</p>`, muted, para(m.Footer))
	}
	b.WriteString(`</td></tr></table></td></tr></table></body></html>`)
	return b.String()
}

// FromText turns a free-text body (a system alert) into a Message: the first line is the
// title, blank-line separated blocks are paragraphs.
func FromText(body string) Message {
	body = strings.ReplaceAll(strings.TrimSpace(body), "\r\n", "\n")
	title, rest, _ := strings.Cut(body, "\n")
	m := Message{Title: strings.TrimSpace(title), Preheader: strings.TrimSpace(title)}
	for _, block := range strings.Split(rest, "\n\n") {
		if block = strings.TrimSpace(block); block != "" {
			m.Paragraphs = append(m.Paragraphs, block)
		}
	}
	return m
}
