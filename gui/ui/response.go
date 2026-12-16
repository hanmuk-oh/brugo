package ui

import (
	"encoding/json"
	"github.com/hanmuk-oh/brugo/internal/xmlfmt"
	"strings"
	"unsafe"

	"gioui.org/layout"
	"gioui.org/widget"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// The response body: a read-only, selectable editor, reindented and coloured in the Pretty view.

type respView struct {
	raw    bool
	ed     widget.Editor
	of     *runner.Result // what pretty/lang were computed from
	pretty string
	lang   int
	shown  *runner.Result // what ed holds
	asRaw  bool
}

// indented reports whether s is JSON as the run writes it out, two spaces a level.
func indented(s string) bool {
	return strings.HasPrefix(s, "{\n  ") || strings.HasPrefix(s, "[\n  ")
}

func (v *respView) show(r *runner.Result) {
	if v.of == r {
		return
	}
	v.of, v.pretty, v.lang = r, r.Body, langNone
	trimmed := strings.TrimSpace(r.Body)
	switch {
	case indented(trimmed): // the run did it: a second pass costs several times the body
		v.lang = langJSON
	case json.Valid(unsafe.Slice(unsafe.StringData(trimmed), len(trimmed))): // only read
		v.lang = langJSON
		if s, ok := prettyJSON(trimmed); ok && s != r.Body { // usually it is: keep one copy
			v.pretty = s
		}
	case strings.HasPrefix(trimmed, "<"):
		v.lang = langXML
		if x, ok := xmlfmt.Pretty(trimmed); ok && x != r.Body {
			v.pretty = x
		}
	}
}

func (u *UI) responseText(gtx C, r *runner.Result) D {
	v := &u.resp
	v.show(r)
	if v.shown != r || v.asRaw != v.raw {
		v.shown, v.asRaw = r, v.raw
		v.ed.ReadOnly = true
		text := v.pretty
		if v.raw {
			u.whole(r)
			text = r.Raw
		}
		v.ed.SetText(text)
		v.ed.SetCaret(0, 0)
	}
	lang := v.lang
	if v.raw {
		lang = langNone
	}
	return layout.Inset{Top: 6}.Layout(gtx, func(gtx C) D { return u.searchableCode(gtx, &v.ed, lang, r) })
}
