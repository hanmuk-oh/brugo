package ui

import (
	"github.com/hanmuk-oh/brugo/internal/jscomplete"
	"strings"

	"gioui.org/io/key"
	"gioui.org/widget"
)

// Auto-indent in multi-line editors. widget.Editor has none, so Enter is taken before the
// editor sees it and the whole insertion is one step of its undo history.

var closerOf = map[rune]rune{'{': '}', '[': ']', '(': ')'}

// newline is what Enter does with the selection [start, end) of text: it replaces [start, to)
// with insert and leaves the caret `caret` runes into it.
func newline(text []rune, start, end int) (to int, insert string, caret int) {
	indent := jscomplete.LineIndent(text, start)
	before := strings.TrimRight(string(text[:start]), " \t")
	unit := "  "
	if strings.Contains(indent, "\t") {
		unit = "\t"
	}
	for to = end; to < len(text) && (text[to] == ' ' || text[to] == '\t'); to++ {
		// Blanks after the caret would add to the new line's indentation.
	}
	insert = "\n" + indent
	var opened rune
	if before != "" {
		opened = closerOf[rune(before[len(before)-1])]
	}
	if opened != 0 {
		insert += unit
	}
	caret = len([]rune(insert))
	if opened != 0 && to < len(text) && text[to] == opened {
		insert += "\n" + indent // the closer goes on a line of its own
	}
	return to, insert, caret
}

// autoIndent is called before a multi-line editor handles its events. An open completion
// list has taken Enter already.
func (u *UI) autoIndent(gtx C, ed *widget.Editor) {
	if ed.SingleLine || ed.Submit || ed.ReadOnly {
		return
	}
	for {
		ev, ok := gtx.Event(
			key.Filter{Focus: ed, Name: key.NameReturn, Optional: key.ModShift},
			key.Filter{Focus: ed, Name: key.NameEnter, Optional: key.ModShift})
		if !ok {
			return
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		caret, other := ed.Selection()
		start := min(caret, other)
		to, insert, at := newline([]rune(ed.Text()), start, max(caret, other))
		ed.SetCaret(start, to)
		ed.Insert(insert)
		ed.SetCaret(start+at, start+at)
	}
}
