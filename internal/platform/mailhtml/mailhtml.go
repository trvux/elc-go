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
	Mono               bool // numbers and codes, in the mono face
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

// palette: the Rex dark theme (.dark in elc-temp/v2/app/globals.css) as hex, because email clients
// read neither oklch nor var(). Derived the way the tokens are: line = ink 14% over paper,
// tint = ink 9% over paper, warn/bad = the status colour at 14% over paper.
const (
	paper    = "#10120f" // --c-paper (dark)
	ink      = "#ececea" // --c-ink (dark)
	muted    = "#959a91" // --c-muted (dark)
	line     = "#2b2d29"
	tint     = "#232522"
	warn     = "#e0b04a"
	warnBg   = "#2a2314"
	warnLine = "#5f4f22"
	bad      = "#ef8c82"
	badBg    = "#2d1b19"
	badLine  = "#6e3630"
	sans     = `-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,'Helvetica Neue',Arial,sans-serif`
	mono     = `ui-monospace,SFMono-Regular,Menlo,Consolas,monospace`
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

// RenderHTML is the HTML body alone. Spacing steps are 4/8/16/24/32/40 px; the card is a Rex
// pane (14px radius, 1px line, no shadow); the button is the Rex pill (48px, fully round).
func RenderHTML(m Message) string {
	var b strings.Builder
	b.WriteString(`<!DOCTYPE html><html lang="vi"><head><meta charset="utf-8">` +
		`<meta name="viewport" content="width=device-width,initial-scale=1">` +
		`<meta name="color-scheme" content="dark"><meta name="supported-color-schemes" content="dark">` +
		`<title>` + esc(m.Title) + `</title></head>`)
	fmt.Fprintf(&b, `<body style="margin:0;padding:0;background:%s;">`, paper)
	if m.Preheader != "" {
		fmt.Fprintf(&b, `<div style="display:none;max-height:0;overflow:hidden;opacity:0;color:transparent;">%s</div>`, esc(m.Preheader))
	}
	fmt.Fprintf(&b, `<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0" bgcolor="%s" style="background:%s;"><tr><td align="center" style="padding:32px 16px;">`, paper, paper)
	fmt.Fprintf(&b, `<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0" bgcolor="%s" style="max-width:520px;background:%s;border:1px solid %s;border-radius:14px;"><tr><td style="padding:40px 32px;font-family:%s;color:%s;">`, paper, paper, line, sans, ink)

	fmt.Fprintf(&b, `<div style="margin:0 0 40px;font-size:13px;line-height:16px;letter-spacing:.14em;font-weight:500;color:%s;">ELC</div>`, ink)

	// Two tones: the title is the main line, the first paragraph is the quiet one under it.
	if m.Title != "" {
		fmt.Fprintf(&b, `<h1 style="margin:0 0 8px;font-size:28px;line-height:36px;font-weight:400;letter-spacing:-.03em;color:%s;">%s</h1>`, ink, esc(m.Title))
	}
	rest := m.Paragraphs
	if len(rest) > 0 {
		fmt.Fprintf(&b, `<p style="margin:0 0 32px;font-size:16px;line-height:24px;color:%s;">%s</p>`, muted, para(rest[0]))
		rest = rest[1:]
	} else if m.Title != "" {
		b.WriteString(`<div style="height:24px;line-height:24px;font-size:0;">&nbsp;</div>`)
	}
	if n := m.Notice; n != nil {
		bg, bd, col, tag := tint, line, muted, ""
		switch n.Tone {
		case ToneWarn:
			bg, bd, col, tag = warnBg, warnLine, warn, "Gấp"
		case ToneBad:
			bg, bd, col, tag = badBg, badLine, bad, "Lỗi"
		}
		head := ""
		if tag != "" {
			head = fmt.Sprintf(`<span style="color:%s;font-weight:500;">%s</span> · `, col, tag)
		}
		fmt.Fprintf(&b, `<div style="margin:0 0 32px;padding:16px;background:%s;border:1px solid %s;border-radius:14px;font-size:15px;line-height:24px;color:%s;">%s%s</div>`, bg, bd, ink, head, para(n.Text))
	}
	for _, p := range rest {
		fmt.Fprintf(&b, `<p style="margin:0 0 24px;font-size:16px;line-height:24px;color:%s;">%s</p>`, ink, para(p))
	}
	if m.Button != nil {
		if u, ok := safeURL(m.Button.URL); ok {
			fmt.Fprintf(&b, `<table role="presentation" cellpadding="0" cellspacing="0" border="0" style="margin:0 0 32px;"><tr><td bgcolor="%s" style="background:%s;border-radius:999px;"><a href="%s" style="display:inline-block;padding:14px 28px;font-size:16px;line-height:20px;font-weight:500;color:%s;text-decoration:none;border-radius:999px;">%s</a></td></tr></table>`, ink, ink, esc(u), paper, esc(m.Button.Label))
		}
	}
	if m.Code != "" {
		if m.CodeHint != "" {
			fmt.Fprintf(&b, `<p style="margin:0 0 8px;font-size:14px;line-height:20px;color:%s;">%s</p>`, muted, esc(m.CodeHint))
		}
		fmt.Fprintf(&b, `<div style="margin:0 0 32px;padding:16px 20px;background:%s;border-radius:14px;font-family:%s;font-size:28px;line-height:36px;letter-spacing:.24em;color:%s;">%s</div>`, tint, mono, ink, esc(m.Code))
	}
	if len(m.Fields) > 0 {
		fmt.Fprintf(&b, `<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0" style="margin:0 0 32px;border-top:1px solid %s;">`, line)
		for _, f := range m.Fields {
			value := para(f.Value)
			if href, ok := safeHref(f.Href); ok && f.Href != "" {
				value = fmt.Sprintf(`<a href="%s" style="color:%s;text-decoration:underline;text-decoration-color:%s;">%s</a>`, esc(href), ink, muted, value)
			}
			face := ""
			if f.Mono {
				face = "font-family:" + mono + ";"
			}
			if f.Label == "" {
				fmt.Fprintf(&b, `<tr><td colspan="2" style="padding:16px 0;border-bottom:1px solid %s;font-size:15px;line-height:24px;color:%s;">%s</td></tr>`, line, ink, value)
				continue
			}
			fmt.Fprintf(&b, `<tr><td valign="top" width="36%%" style="padding:16px 16px 16px 0;border-bottom:1px solid %s;font-size:14px;line-height:24px;color:%s;">%s</td>`+
				`<td valign="top" style="padding:16px 0;border-bottom:1px solid %s;font-size:15px;line-height:24px;color:%s;%s">%s</td></tr>`,
				line, muted, esc(f.Label), line, ink, face, value)
		}
		b.WriteString(`</table>`)
	}
	if m.Footer != "" {
		fmt.Fprintf(&b, `<p style="margin:0;font-size:13px;line-height:20px;color:%s;">%s</p>`, muted, para(m.Footer))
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
