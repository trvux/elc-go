// Package mailhtml builds the HTML and the plain-text body of one ELC mail from the same
// content, so the two cannot drift apart.
//
// Layout (chosen by the project owner from six drafts): separate tiles on a tinted page, 12px
// apart, the first tile an inverse block (dark in light mode, light in dark mode, like Rex's
// inverse Pane) holding the title and the actions. Tokens are those of elc-temp/v2/app/globals.css
// copied as hex, since a mail client reads neither oklch nor var(). Every style is inline for the
// light theme; one <style> block flips the colours for clients that follow the device theme
// (prefers-color-scheme). Clients that ignore it, or that recolour mail themselves (Gmail), show
// the light theme.
package mailhtml

import (
	_ "embed"
	"fmt"
	"html"
	"net/url"
	"strings"
)

// The logo is elc-temp/public/logo/logo.svg as a transparent PNG at 160px (shown at 36px, sharp
// on 3x screens). The sender attaches both files under these Content-IDs, so the logo shows without
// the reader loading remote images. LogoPNG keeps the brand colours for the light theme.
// LogoDarkPNG is the same mark with its blue (#243F95, almost invisible on the dark page) lightened
// to #8FA6F0, shown only when the device theme is dark; the yellow is untouched.
const (
	LogoCID     = "elc-logo"
	LogoDarkCID = "elc-logo-dark"
)

//go:embed elc-logo.png
var LogoPNG []byte

//go:embed elc-logo-dark.png
var LogoDarkPNG []byte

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

// Notice is the line under the title that says why this mail matters now. A warn or bad tone
// also tags the brand line ("GẤP", "LỖI").
type Notice struct {
	Tone Tone
	Text string
}

// Button is one action. The first button is the main one (solid); Secondary ones are quiet.
type Button struct {
	Label, URL string
	Secondary  bool
}

// Section is a tile with a short bold heading over a paragraph ("Nếu không phải bạn").
type Section struct {
	Heading, Body string
}

// Message is everything one mail says. Empty parts are left out.
type Message struct {
	Preheader  string // the grey preview line in the inbox list
	Kind       string // what this mail is, small, at the right of the header ("Khách mới")
	Title      string
	Notice     *Notice
	Paragraphs []string // the first sits under the title (unless a Notice does); the rest go in a tile
	Buttons    []Button // in the top block
	CodeHint   string   // the line above the code
	Code       string   // a short code to type by hand, in its own tile
	Tiles      [][]Field
	Sections   []Section
	Note       string // a line of small print under the body
	Recipient  string // the address this copy goes to, named in the footer
	Reason     string // why they get it: "bạn vừa yêu cầu đăng nhập"
}

// Light theme; the dark one is in darkCSS.
const (
	pageBg  = "#ecece9"
	tileBg  = "#ffffff"
	ink     = "#141412"
	muted   = "#62645e"
	line    = "#e1e1de"
	tint    = "#f1f1ef"
	heroBg  = "#10120f"
	heroInk = "#ececea"
	heroMut = "#959a91"
	heroTnt = "#232522"
	warn    = "#e0b04a"
	bad     = "#ef8c82"
	sans    = `-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,'Helvetica Neue',Arial,sans-serif`
	mono    = `ui-monospace,SFMono-Regular,Menlo,Consolas,monospace`
)

const darkCSS = `@media (prefers-color-scheme: dark){` +
	`.pg{background:#10120f!important}.tl{background:#171915!important}` +
	`.tx{color:#ececea!important}.mu{color:#959a91!important}.ln{border-color:#2b2d29!important}` +
	`.tn{background:#232522!important}` +
	`.hero{background:#ececea!important}.hx{color:#10120f!important}.hm{color:#62645e!important}` +
	`.b1{background:#10120f!important}.b1a{color:#ececea!important}` +
	`.b2{background:#d6d6d2!important}.b2a{color:#10120f!important}.lgl{display:none!important}.lgd{display:block!important}.wr{color:#8a5a00!important}.br{color:#b3261e!important}}`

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
	for _, t := range m.Tiles {
		b.WriteString("\n")
		for _, f := range t {
			if f.Label == "" {
				b.WriteString(f.Value + "\n")
				continue
			}
			fmt.Fprintf(&b, "%s: %s\n", f.Label, f.Value)
		}
	}
	for _, bt := range m.Buttons {
		fmt.Fprintf(&b, "\n%s: %s\n", bt.Label, bt.URL)
	}
	if m.Code != "" {
		fmt.Fprintf(&b, "\n%s: %s\n", strings.TrimRight(strings.TrimSpace(m.CodeHint), ":."), m.Code)
	}
	for _, sec := range m.Sections {
		fmt.Fprintf(&b, "\n%s\n%s\n", sec.Heading, sec.Body)
	}
	if m.Note != "" {
		b.WriteString("\n" + m.Note + "\n")
	}
	b.WriteString("\n--\n")
	if m.Recipient != "" && m.Reason != "" {
		fmt.Fprintf(&b, "Mail này gửi tới %s vì %s.\n", m.Recipient, m.Reason)
	}
	b.WriteString(footerName + "\n" + footerAddress + "\n" + footerZalo + "\n" + siteURLHref + "\n")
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

// safeHref also accepts tel: and mailto: for the contact fields and the call button.
func safeHref(raw string) (string, bool) {
	if strings.HasPrefix(raw, "tel:") || strings.HasPrefix(raw, "mailto:") {
		if strings.ContainsAny(raw, " \t\r\n\"'<>") {
			return "", false
		}
		return raw, true
	}
	return safeURL(raw)
}

// The footer is the same in every mail, from what dienmayelc.com.vn already publishes: the legal
// name in its footer, the head office on /thong-tin, the Zalo number in elc-temp/v2/lib/site.ts
// (ZALO), the policy page /chinh-sach-thu-thap-va-xu-ly-du-lieu-ca-nhan. Change one, change it here.
const (
	footerName    = "Công ty Cổ phần Giải pháp Công nghệ Thương mại Dịch vụ ELC"
	footerAddress = "Trụ sở: 577/15/8 Vườn Lài, KP2, An Phú Đông, TP.HCM"
	footerZalo    = "Zalo 0789 978 898"
	zaloHref      = "https://zalo.me/0789978898"
	siteURLHref   = "https://dienmayelc.com.vn"
	policyHref    = "https://dienmayelc.com.vn/chinh-sach-thu-thap-va-xu-ly-du-lieu-ca-nhan"
)

const gap = `<div style="height:12px;line-height:12px;font-size:0;">&nbsp;</div>`

func tile(inner string) string {
	return fmt.Sprintf(`<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0"><tr><td class="tl" bgcolor="%s" style="background:%s;border-radius:14px;padding:24px;font-family:%s;">%s</td></tr></table>`, tileBg, tileBg, sans, inner)
}

// RenderHTML is the HTML body alone.
func RenderHTML(m Message) string {
	var b strings.Builder
	b.WriteString(`<!DOCTYPE html><html lang="vi"><head><meta charset="utf-8">` +
		`<meta name="viewport" content="width=device-width,initial-scale=1">` +
		`<meta name="color-scheme" content="light dark"><meta name="supported-color-schemes" content="light dark">` +
		`<title>` + esc(m.Title) + `</title><style>` + darkCSS + `</style></head>`)
	fmt.Fprintf(&b, `<body class="pg" style="margin:0;padding:0;background:%s;">`, pageBg)
	if m.Preheader != "" {
		fmt.Fprintf(&b, `<div style="display:none;max-height:0;overflow:hidden;opacity:0;color:transparent;">%s</div>`, esc(m.Preheader))
	}
	fmt.Fprintf(&b, `<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0" class="pg" bgcolor="%s" style="background:%s;"><tr><td align="center" style="padding:24px 12px;">`, pageBg, pageBg)
	fmt.Fprintf(&b, `<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0" style="max-width:520px;"><tr><td>`)
	b.WriteString(header(m.Kind))

	// Top block: brand (+ urgency tag), title, the one quiet line, the actions.
	var hero strings.Builder
	tag := ""
	if n := m.Notice; n != nil {
		switch n.Tone {
		case ToneWarn:
			tag = fmt.Sprintf(`<span class="wr" style="color:%s;">GẤP</span>`, warn)
		case ToneBad:
			tag = fmt.Sprintf(`<span class="br" style="color:%s;">LỖI</span>`, bad)
		}
	}
	if tag != "" {
		fmt.Fprintf(&hero, `<div style="margin:0 0 20px;font-size:12px;line-height:16px;letter-spacing:.14em;font-weight:500;">%s</div>`, tag)
	}
	if m.Title != "" {
		fmt.Fprintf(&hero, `<h1 class="hx" style="margin:0 0 12px;font-size:28px;line-height:36px;font-weight:400;letter-spacing:-.03em;color:%s;">%s</h1>`, heroInk, esc(m.Title))
	}
	rest := m.Paragraphs
	sub := ""
	switch {
	case m.Notice != nil:
		sub = m.Notice.Text
	case len(rest) > 0:
		sub, rest = rest[0], rest[1:]
	}
	if sub != "" {
		fmt.Fprintf(&hero, `<p class="hm" style="margin:0 0 28px;font-size:16px;line-height:24px;color:%s;">%s</p>`, heroMut, para(sub))
	}
	for i, bt := range m.Buttons {
		href, ok := safeHref(bt.URL)
		if !ok {
			continue
		}
		cls, bg, fg := "b1", heroInk, heroBg
		if bt.Secondary {
			cls, bg, fg = "b2", heroTnt, heroInk
		}
		margin := "0"
		if i < len(m.Buttons)-1 {
			margin = "0 0 12px"
		}
		fmt.Fprintf(&hero, `<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0" style="margin:%s;"><tr><td class="%s" align="center" bgcolor="%s" style="background:%s;border-radius:999px;"><a class="%sa" href="%s" style="display:block;padding:14px 24px;font-size:16px;line-height:20px;font-weight:500;color:%s;text-decoration:none;">%s</a></td></tr></table>`, margin, cls, bg, bg, cls, esc(href), fg, esc(bt.Label))
	}
	fmt.Fprintf(&b, `<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0"><tr><td class="hero" bgcolor="%s" style="background:%s;border-radius:14px;padding:32px 24px;font-family:%s;">%s</td></tr></table>`, heroBg, heroBg, sans, hero.String())

	if m.Code != "" {
		var c strings.Builder
		if m.CodeHint != "" {
			fmt.Fprintf(&c, `<p class="mu" style="margin:0 0 12px;font-size:14px;line-height:20px;color:%s;">%s</p>`, muted, esc(m.CodeHint))
		}
		fmt.Fprintf(&c, `<div class="tn tx" style="padding:16px 20px;background:%s;border-radius:12px;font-family:%s;font-size:28px;line-height:36px;letter-spacing:.24em;color:%s;">%s</div>`, tint, mono, ink, esc(m.Code))
		b.WriteString(gap + tile(c.String()))
	}
	if len(rest) > 0 {
		var p strings.Builder
		for i, t := range rest {
			margin := "0 0 16px"
			if i == len(rest)-1 {
				margin = "0"
			}
			fmt.Fprintf(&p, `<p class="tx" style="margin:%s;font-size:15px;line-height:24px;color:%s;">%s</p>`, margin, ink, para(t))
		}
		b.WriteString(gap + tile(p.String()))
	}
	for _, fields := range m.Tiles {
		if len(fields) == 0 {
			continue
		}
		b.WriteString(gap + tile(fieldRows(fields)))
	}
	for _, sec := range m.Sections {
		b.WriteString(gap + tile(fmt.Sprintf(`<p class="tx" style="margin:0 0 4px;font-size:15px;line-height:24px;font-weight:500;color:%s;">%s</p><p class="mu" style="margin:0;font-size:15px;line-height:24px;color:%s;">%s</p>`, ink, esc(sec.Heading), muted, para(sec.Body))))
	}
	if m.Note != "" {
		fmt.Fprintf(&b, `<p class="mu" style="margin:16px 12px 0;font-family:%s;font-size:13px;line-height:20px;color:%s;">%s</p>`, sans, muted, para(m.Note))
	}
	b.WriteString(footer(m))
	b.WriteString(`</td></tr></table></td></tr></table></body></html>`)
	return b.String()
}

// header: the bare logo at the left, what the mail is at the right, on the page outside the tiles
// so the first tile is the mail's own subject. Level with the tiles' edges.
func header(kind string) string {
	right := ""
	if kind != "" {
		right = fmt.Sprintf(`<td align="right" valign="middle" class="mu" style="font-family:%s;font-size:13px;line-height:16px;color:%s;">%s</td>`, sans, muted, esc(kind))
	}
	img := func(cid, cls, hide string) string {
		return fmt.Sprintf(`<img class="%s" src="cid:%s" width="36" height="36" alt="ELC" style="display:%s;width:36px;height:36px;border:0;">`, cls, cid, hide)
	}
	return fmt.Sprintf(`<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0" style="margin:0 0 16px;"><tr>`+
		`<td valign="middle" style="font-size:0;line-height:0;">%s%s</td>%s</tr></table>`, img(LogoCID, "lgl", "block"), img(LogoDarkCID, "lgd", "none"), right)
}

// footer: why this copy exists and who it went to, how to reach ELC, the legal name and address.
// Small and muted, flush with the tiles' edges, under the last tile.
func footer(m Message) string {
	var b strings.Builder
	fmt.Fprintf(&b, `<div class="mu ln" style="margin:28px 0 0;padding-top:20px;border-top:1px solid %s;font-family:%s;font-size:12px;line-height:20px;color:%s;">`, line, sans, muted)
	if m.Recipient != "" && m.Reason != "" {
		fmt.Fprintf(&b, `<p style="margin:0 0 16px;">Mail này gửi tới <a class="mu" href="mailto:%s" style="color:%s;text-decoration:underline;">%s</a> vì %s.</p>`, esc(m.Recipient), muted, esc(m.Recipient), esc(m.Reason))
	}
	link := func(href, label string) string {
		return fmt.Sprintf(`<a class="tx" href="%s" style="color:%s;font-weight:500;text-decoration:none;white-space:nowrap;">%s</a>`, href, ink, label)
	}
	fmt.Fprintf(&b, `<p style="margin:0 0 16px;">%s &nbsp;·&nbsp; %s &nbsp;·&nbsp; %s</p>`, link(zaloHref, footerZalo), link(siteURLHref, "Website"), link(policyHref, "Chính sách dữ liệu"))
	fmt.Fprintf(&b, `<p style="margin:0;">%s<br>%s</p></div>`, footerName, footerAddress)
	return b.String()
}

// fieldRows is a two-column list inside a tile, a hairline between rows and none after the last.
func fieldRows(fields []Field) string {
	var b strings.Builder
	b.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0">`)
	for i, f := range fields {
		border := fmt.Sprintf("border-bottom:1px solid %s;", line)
		pad := "12px 0"
		if i == len(fields)-1 {
			border = ""
		}
		if i == 0 {
			pad = "0 0 12px"
		}
		if i == 0 && len(fields) == 1 {
			pad = "0"
		}
		if i == len(fields)-1 && i > 0 {
			pad = "12px 0 0"
		}
		value := para(f.Value)
		if href, ok := safeHref(f.Href); ok && f.Href != "" {
			value = fmt.Sprintf(`<a class="tx" href="%s" style="color:%s;text-decoration:underline;text-decoration-color:%s;">%s</a>`, esc(href), ink, muted, value)
		}
		face := ""
		if f.Mono {
			face = "font-family:" + mono + ";"
		}
		if f.Label == "" {
			fmt.Fprintf(&b, `<tr><td colspan="2" class="tx ln" style="padding:%s;%sfont-size:15px;line-height:24px;color:%s;">%s</td></tr>`, pad, border, ink, value)
			continue
		}
		fmt.Fprintf(&b, `<tr><td class="mu ln" valign="top" width="38%%" style="padding:%s;padding-right:12px;%sfont-size:14px;line-height:24px;color:%s;">%s</td>`+
			`<td class="tx ln" valign="top" style="padding:%s;%sfont-size:15px;line-height:24px;color:%s;%s">%s</td></tr>`,
			pad, border, muted, esc(f.Label), pad, border, ink, face, value)
	}
	b.WriteString(`</table>`)
	return b.String()
}

// FromText turns a free-text body (a system alert) into a Message: the first line is the
// title, blank-line separated blocks are paragraphs.
func FromText(body string) Message {
	body = strings.ReplaceAll(strings.TrimSpace(body), "\r\n", "\n")
	title, rest, _ := strings.Cut(body, "\n")
	m := Message{Kind: "Cảnh báo", Reason: "bạn nhận cảnh báo hệ thống của ELC", Title: strings.TrimSpace(title), Preheader: strings.TrimSpace(title)}
	for _, block := range strings.Split(rest, "\n\n") {
		if block = strings.TrimSpace(block); block != "" {
			m.Paragraphs = append(m.Paragraphs, block)
		}
	}
	return m
}
