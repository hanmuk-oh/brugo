package ui

import (
	"image/color"
	"strings"
	"unicode/utf8"
	"weak"

	"gioui.org/op"
	"gioui.org/widget"
)

// Read-only text that can be selected, copied and searched: logs, headers, listings.

// langSpans marks text whose colours come with it instead of from a tokenizer.
const langSpans = 99

// seg is a run of one colour.
type seg struct {
	text string
	col  color.NRGBA
}

type textView struct {
	ed  widget.Editor
	key string
}

// set fills the view when key changed, keeping the scroll position, and reports where it
// should be scrolled to after layout: -1 = leave it.
func (u *UI) setText(tv *textView, key string, follow bool, build func() [][]seg) (scroll int) {
	tv.ed.ReadOnly = true
	old := u.spans[weak.Make(&tv.ed)]
	if old != nil && tv.key == key {
		return -1
	}
	scroll = -1
	if s, ok := scrollOf(&tv.ed); ok && old != nil {
		scroll = int(s.off.Int())
		if follow && (s.total <= s.view || scroll >= s.total-s.view-4) {
			scroll = 1 << 30 // it was at the end: stay there
		}
	} else if follow {
		scroll = 1 << 30
	}
	tv.key = key
	var text strings.Builder
	var spans []span
	n := 0
	for i, line := range build() {
		if i > 0 {
			text.WriteByte('\n')
			n++
		}
		for _, s := range line {
			// The editor shows tabs as one narrow space, and colours are placed by rune.
			part := strings.ReplaceAll(s.text, "\t", "    ")
			size := utf8.RuneCountInString(part)
			if s.col != colFg && size > 0 {
				spans = append(spans, span{start: n, end: n + size, col: s.col})
			}
			text.WriteString(part)
			n += size
		}
	}
	all := text.String()
	tv.ed.SetText(all)
	u.spans[weak.Make(&tv.ed)] = &highlighted{lang: langSpans, text: tv.ed.Text(), runes: []rune(tv.ed.Text()), spans: spans}
	return scroll
}

// textView fills the space it is given.
func (u *UI) textView(gtx C, tv *textView, key string, follow bool, build func() [][]seg) D {
	gtx.Constraints.Min = gtx.Constraints.Max
	scroll := u.setText(tv, key, follow, build)
	dims := u.codeText(gtx, &tv.ed, "", langSpans)
	if s, ok := scrollOf(&tv.ed); ok && scroll >= 0 {
		s.off.SetInt(int64(max(min(scroll, s.total-s.view), 0)))
		gtx.Execute(op.InvalidateCmd{})
	}
	return dims
}

// textBlock is as tall as its text, for a place inside a list.
func (u *UI) textBlock(gtx C, tv *textView, key string, build func() [][]seg) D {
	gtx.Constraints.Min.Y = 0
	u.setText(tv, key, false, build)
	return u.codeText(gtx, &tv.ed, "", langSpans)
}

// plainLines turns lines into segments, colouring the name of "name: value" ones if asked.
func plainLines(lines []string, pairs bool) [][]seg {
	out := make([][]seg, len(lines))
	for i, line := range lines {
		if k, v, ok := strings.Cut(line, ": "); pairs && ok {
			out[i] = []seg{{k + ": ", colCyan}, {v, colFg}}
			continue
		}
		out[i] = []seg{{line, colFg}}
	}
	return out
}
