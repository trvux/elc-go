package zalobot

import (
	"unicode/utf16"
)

// Style is one run of text_styles: Start and Len count UTF-16 code units of the raw text (not
// runes, not bytes), St are style codes. The closed set of codes the Zalo client shows (the rest
// are ignored by Zalo): b i u s, f_13 f_15 f_18 f_20 (size), c_f27806 (orange) c_db342e (red)
// c_f7b503 (yellow) c_15a85f (green) c_050a19 (default), lst_1 (bullets) lst_2 (numbers),
// ind_1..ind_5 (indent). See bot.zaloplatforms.com/docs/apis/sendMessage.
type Style struct {
	Start int      `json:"start"`
	Len   int      `json:"len"`
	St    []string `json:"st"`
}

// Rich is a message with styles over its text. text_styles is used rather than parse_mode on
// purpose: with parse_mode the text a customer typed ("<b>", "**") would be read as markup; with
// text_styles it stays literal, since the styles are offsets we computed.
type Rich struct {
	Text   string
	Styles []Style
}

// Builder builds a Rich, tracking the UTF-16 offset of everything written.
type Builder struct {
	text   []rune
	units  int
	styles []Style
}

// Write appends text with the given style codes (none for plain text).
func (b *Builder) Write(s string, st ...string) *Builder {
	n := len(utf16.Encode([]rune(s)))
	if len(st) > 0 && n > 0 {
		b.styles = append(b.styles, Style{Start: b.units, Len: n, St: st})
	}
	b.text = append(b.text, []rune(s)...)
	b.units += n
	return b
}

// Len is the characters written so far (runes, the unit of Zalo's 2000 limit).
func (b *Builder) Len() int { return len(b.text) }

// Span styles everything f writes, for a block (a bulleted list, an indented quote) made of runs
// that carry styles of their own.
func (b *Builder) Span(f func(), st ...string) *Builder {
	start := b.units
	f()
	if n := b.units - start; n > 0 {
		b.styles = append(b.styles, Style{Start: start, Len: n, St: st})
	}
	return b
}

// Rich returns the message, cut to what Zalo accepts: past the limit the text ends with an
// ellipsis and any style reaching beyond it is cut back or dropped.
func (b *Builder) Rich() Rich {
	if len(b.text) <= textLimit {
		return Rich{Text: string(b.text), Styles: append([]Style(nil), b.styles...)}
	}
	text := append(append([]rune(nil), b.text[:textLimit-1]...), '…')
	limit := len(utf16.Encode(text[:textLimit-1])) // styles may cover the kept text, not the ellipsis
	var out []Style
	for _, s := range b.styles {
		if s.Start >= limit {
			continue
		}
		if s.Start+s.Len > limit {
			s.Len = limit - s.Start
		}
		out = append(out, s)
	}
	return Rich{Text: string(text), Styles: out}
}
