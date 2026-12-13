package ui

import (
	"github.com/hanmuk-oh/brugo/internal/jscomplete"
	"image"
	"image/color"
	"sort"
	"strings"
	"unicode"
	"weak"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// Syntax colouring. widget.Editor paints all its text in one colour, so tokens are painted
// again in their own colour on top of it, at the positions the editor reports.

const (
	langNone = iota
	langJSON
	langGraphQL
	langJS
	langXML
)

var (
	synKey     = rgb(0x6cb6ff)
	synString  = rgb(0x98c379)
	synNumber  = rgb(0xd19a66)
	synKeyword = rgb(0xc678dd)
	synVar     = rgb(0xf0a830)
	synComment = rgb(0x6b7280)
	synPunct   = rgb(0x9aa0a8)
)

// span is a run of runes [start, end) painted in col.
type span struct {
	start, end int
	col        color.NRGBA
}

var keywords = map[int]map[string]bool{
	langJSON:    set("true false null"),
	langGraphQL: set("query mutation subscription fragment on true false null"),
	langJS:      jscomplete.Keywords,
}

func set(words string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(words) {
		m[w] = true
	}
	return m
}

// tokenize finds the parts of src worth colouring, in order and without overlaps.
func tokenize(lang int, src string) []span {
	if lang == langNone {
		return nil
	}
	r := []rune(src)
	var out []span
	add := func(a, b int, c color.NRGBA) {
		// Editor positions are per visual line, so no span crosses a newline.
		for i := a; i < b; i++ {
			if r[i] == '\n' {
				if i > a {
					out = append(out, span{a, i, c})
				}
				a = i + 1
			}
		}
		if b > a {
			out = append(out, span{a, b, c})
		}
	}
	has := func(i int, s string) bool {
		for _, c := range s {
			if i >= len(r) || r[i] != c {
				return false
			}
			i++
		}
		return true
	}
	until := func(i int, end string) int {
		for i < len(r) && !has(i, end) {
			i++
		}
		return min(i+len(end), len(r))
	}
	if lang == langXML {
		for i := 0; i < len(r); {
			switch {
			case has(i, "<!--"):
				j := until(i+4, "-->")
				add(i, j, synComment)
				i = j
			case r[i] == '<':
				j := i + 1
				for j < len(r) && r[j] != '>' && !unicode.IsSpace(r[j]) {
					j++
				}
				add(i, j, synKey)
				for j < len(r) && r[j] != '>' {
					if r[j] == '"' || r[j] == '\'' {
						k := until(j+1, string(r[j]))
						add(j, k, synString)
						j = k
						continue
					}
					j++
				}
				if j < len(r) {
					add(j, j+1, synKey)
					j++
				}
				i = j
			default:
				i++
			}
		}
		return out
	}
	for i := 0; i < len(r); {
		c := r[i]
		switch {
		case has(i, "{{"):
			j := until(i+2, "}}")
			add(i, j, synVar)
			i = j
		case c == '"' || (lang == langJS && (c == '\'' || c == '`')):
			j := i + 1
			for j < len(r) && r[j] != c && (r[j] != '\n' || c == '`') {
				if r[j] == '\\' {
					j++
				}
				j++
			}
			j = min(j+1, len(r))
			col := synString
			if lang == langJSON {
				k := j
				for k < len(r) && unicode.IsSpace(r[k]) {
					k++
				}
				if k < len(r) && r[k] == ':' {
					col = synKey
				}
			}
			add(i, j, col)
			i = j
		case (lang == langJS && has(i, "//")) || (lang == langGraphQL && c == '#'):
			j := i
			for j < len(r) && r[j] != '\n' {
				j++
			}
			add(i, j, synComment)
			i = j
		case lang == langJS && has(i, "/*"):
			j := until(i+2, "*/")
			add(i, j, synComment)
			i = j
		case unicode.IsDigit(c) || (c == '-' && i+1 < len(r) && unicode.IsDigit(r[i+1])):
			j := i + 1
			for j < len(r) && (unicode.IsDigit(r[j]) || strings.ContainsRune(".eE+-", r[j])) {
				j++
			}
			add(i, j, synNumber)
			i = j
		case unicode.IsLetter(c) || c == '_' || c == '$':
			j := i + 1
			for j < len(r) && (unicode.IsLetter(r[j]) || unicode.IsDigit(r[j]) || r[j] == '_' || r[j] == '$') {
				j++
			}
			word := string(r[i:j])
			switch {
			case keywords[lang][word]:
				add(i, j, synKeyword)
			case lang == langGraphQL && c == '$':
				add(i, j, synVar)
			case lang == langGraphQL:
				add(i, j, synKey)
			}
			i = j
		case strings.ContainsRune("{}[]():,!@=.", c):
			add(i, i+1, synPunct)
			i++
		default:
			i++
		}
	}
	return out
}

// maxHighlight keeps typing and scrolling quick; longer texts stay plain.
const maxHighlight = 400 << 10

type highlighted struct {
	lang  int
	text  string
	runes []rune
	spans []span
}

// codeText lays out a monospace editor with syntax colouring.
func (u *UI) codeEditor(gtx C, ed *widget.Editor, hint string, lang int) D {
	size := codeSp(13)
	e := material.Editor(u.th, ed, hint)
	e.TextSize, e.Font, e.Color, e.HintColor = size, monoFont, colFg, colMuted
	u.autoIndent(gtx, ed) // before the editor, which would take Enter for itself
	dims := e.Layout(gtx)
	if gtx.Focused(ed) {
		u.find.focused = ed
	}
	defer u.completion(gtx, ed, lang)
	defer u.editorBar(gtx, ed, dims.Size)    // runs after the colours, so it is on top of them
	if lang != langJS && lang != langSpans { // scripts read variables through bru.getVar
		defer u.varOverlay(gtx, ed, size, monoFont, dims)
	}
	if lang == langNone || ed.Len() == 0 || ed.Len() > maxHighlight {
		return dims
	}
	h := u.spans[weak.Make(ed)]
	if h == nil || h.lang != lang || h.text != ed.Text() {
		text := ed.Text()
		h = &highlighted{lang: lang, text: text, runes: []rune(text), spans: tokenize(lang, text)}
		u.spans[weak.Make(ed)] = h
	}
	defer clip.Rect{Max: dims.Size}.Push(gtx.Ops).Pop()

	draw := func(start, end int, col color.NRGBA, reg widget.Region) {
		m := op.Record(gtx.Ops)
		paint.ColorOp{Color: col}.Add(gtx.Ops)
		material := m.Stop()
		lg := gtx
		lg.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
		rec, ld := record(lg, func(gtx C) D {
			return widget.Label{MaxLines: 1}.Layout(gtx, u.th.Shaper, monoFont, size, string(h.runes[start:end]), material)
		})
		at(gtx, image.Pt(reg.Bounds.Min.X, reg.Bounds.Max.Y-reg.Baseline-(ld.Size.Y-ld.Baseline)), rec)
	}
	var regs []widget.Region
	// Skip straight to the first token at or below the top of the view.
	first := sort.Search(len(h.spans), func(i int) bool {
		regs = ed.Regions(0, h.spans[i].end, regs)
		return len(regs) > 0
	})
	for _, s := range h.spans[first:] {
		regs = ed.Regions(s.start, s.end, regs)
		if len(regs) == 0 {
			break
		}
		if len(regs) == 1 {
			draw(s.start, s.end, s.col, regs[0])
			continue
		}
		// The token wraps: place it rune by rune.
		for i := s.start; i < s.end; i++ {
			regs = ed.Regions(i, i+1, regs)
			for _, reg := range regs {
				if reg.Bounds.Dx() > 0 {
					draw(i, i+1, s.col, reg)
					break
				}
			}
		}
	}
	return dims
}
