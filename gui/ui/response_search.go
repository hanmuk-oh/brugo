package ui

import (
	"fmt"
	"image"
	"image/color"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// Search in the response body. A body small enough for the editor is one "line" of text;
// larger ones are searched line by line, as they are shown.

// maxMatches keeps a one-letter search in a big body responsive.
const maxMatches = 10000

// match is a run of runes [start, end) in a line.
type match struct{ line, start, end int }

type findKey struct {
	of    *runner.Result
	raw   bool
	query string
}

type findState struct {
	open, focus       bool
	ed                widget.Editor
	prev, next, close widget.Clickable

	key     findKey
	matches []match
	cur     int
	jump    bool // scroll the current match into view

	textOf      findKey // what lines were split from
	lines       []string
	cont        []bool // which lines carry on in the next: see chunkLines
	shaped      map[int]struct{}
	shapedBytes int
	lineEds     map[int]*widget.Editor // large bodies: editors for the lines that have matches
	pendingAt   layout.Position        // large bodies: scroll to apply next frame
	pending     bool

	panel    image.Point // size of the floating panel, this frame
	drop     int         // how far it is lowered to show the current match
	settle   int         // frames in which the text may still be scrolled clear of it
	panelTag bool
}

func (u *UI) openFind() {
	f := &u.extra.find
	u.tab = TabBody
	f.open, f.focus = true, true
	f.ed.SingleLine = true
	f.ed.SetCaret(f.ed.Len(), 0) // select the old query, so typing replaces it
}

// findMatches is a case-insensitive search returning rune positions. cont[i], where given, says
// that lines[i] carries on in the next one: a match across such a break is found, and is marked
// where it starts.
func findMatches(lines []string, query string, cont ...bool) []match {
	if query == "" {
		return nil
	}
	q := strings.Map(unicode.ToLower, query)
	n := utf8.RuneCountInString(q)
	var out []match
	for i, j := 0, 0; i < len(lines); i = j + 1 {
		for j = i; j < len(cont) && cont[j]; j++ {
		}
		line := lines[i]
		if j > i {
			line = strings.Join(lines[i:j+1], "")
		}
		low := strings.Map(unicode.ToLower, line)
		runes := 0
		k, before := i, 0 // the piece the match starts in, and the runes ahead of it
		for {
			at := strings.Index(low, q)
			if at < 0 {
				break
			}
			runes += utf8.RuneCountInString(low[:at])
			for k < j {
				in := utf8.RuneCountInString(lines[k])
				if runes < before+in {
					break
				}
				k, before = k+1, before+in
			}
			out = append(out, match{k, runes - before, runes - before + n})
			if len(out) == maxMatches {
				return out
			}
			runes += n
			low = low[at+len(q):]
		}
	}
	return out
}

// bodyLines is the text the Body tab shows, split the way it is shown.
func (u *UI) bodyLines(r *runner.Result) []string {
	f := &u.extra.find
	k := findKey{of: r, raw: u.resp.raw}
	if f.textOf == k {
		return f.lines
	}
	f.textOf = k
	clear(f.lineEds)
	clear(f.shaped)
	f.cont = nil
	u.resp.show(r)
	s := u.resp.pretty
	if u.resp.raw {
		s = r.Raw
	}
	if len(r.Body) <= maxHighlight {
		f.lines = []string{s}
	} else {
		f.lines, f.cont = chunkLines(splitLines(strings.ReplaceAll(s, "\t", "    ")))
	}
	return f.lines
}

// maxLineBytes is where a line of a large body is broken: shaping a minified document as one
// line takes hundreds of times its size.
const maxLineBytes = 1 << 10

// chunkLines breaks the long lines. cont marks the pieces that the next one carries on from,
// and is nil when nothing was broken.
func chunkLines(lines []string) (out []string, cont []bool) {
	if !slices.ContainsFunc(lines, func(l string) bool { return len(l) > maxLineBytes }) {
		return lines, nil
	}
	for _, l := range lines {
		for len(l) > maxLineBytes {
			n := maxLineBytes
			for n > 0 && !utf8.RuneStart(l[n]) {
				n--
			}
			if n == 0 {
				n = maxLineBytes
			}
			out, cont, l = append(out, l[:n]), append(cont, true), l[n:]
		}
		out, cont = append(out, l), append(cont, false)
	}
	return out, cont
}

// The shaper keeps the layout of the last thousand strings it was given, at some hundred times
// their size. Scrolling through a large body feeds it new ones without end, so after this much
// text it starts afresh.
const (
	maxShaped  = 128 << 10
	maxLineEds = 64 // editors for lines with matches
)

// shaped counts line i towards maxShaped.
func (f *findState) countShaped(i int, line string) {
	if _, ok := f.shaped[i]; ok {
		return
	}
	if f.shaped == nil {
		f.shaped = map[int]struct{}{}
	}
	f.shaped[i] = struct{}{}
	f.shapedBytes += len(line)
}

// search brings the matches up to date; a new query or text starts at the first one.
func (u *UI) search(r *runner.Result) {
	f := &u.extra.find
	k := findKey{r, u.resp.raw, f.ed.Text()}
	if k == f.key {
		return
	}
	f.key = k
	lines := u.bodyLines(r)
	f.matches = findMatches(lines, k.query, f.cont...)
	f.cur, f.jump = 0, len(f.matches) > 0
}

func (f *findState) step(by int) {
	if n := len(f.matches); n > 0 {
		f.cur = (f.cur + by + n) % n
		f.jump = true
	}
}

func (f *findState) count() string {
	switch n := len(f.matches); {
	case f.ed.Len() == 0:
		return ""
	case n == 0:
		return "No matches"
	case n == maxMatches:
		return fmt.Sprintf("%d of %d+", f.cur+1, n)
	default:
		return fmt.Sprintf("%d of %d", f.cur+1, n)
	}
}

func (u *UI) findBar(gtx C, r *runner.Result) D {
	f := &u.extra.find
	if f.focus {
		f.focus = false
		gtx.Execute(key.FocusCmd{Tag: &f.ed})
	}
	// Taken before the editor sees them, so Shift+Enter isn't typed into it.
	for {
		ev, ok := gtx.Event(
			key.Filter{Focus: &f.ed, Name: key.NameReturn, Optional: key.ModShift},
			key.Filter{Focus: &f.ed, Name: key.NameEnter, Optional: key.ModShift})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			u.search(r)
			if e.Modifiers.Contain(key.ModShift) {
				f.step(-1)
			} else {
				f.step(1)
			}
		}
	}
	for {
		if _, ok := f.ed.Update(gtx); !ok {
			break
		}
	}
	u.search(r)
	if f.prev.Clicked(gtx) {
		f.step(-1)
	}
	if f.next.Clicked(gtx) {
		f.step(1)
	}
	if f.close.Clicked(gtx) {
		f.open = false
		gtx.Execute(op.InvalidateCmd{})
	}
	return u.findPanel(gtx, &f.panelTag, gtx.Constraints.Max.X, &f.ed, f.count(), &f.prev, &f.next, &f.close, len(f.matches) > 0)
}

var (
	colMatch   = color.NRGBA{R: 0xf0, G: 0xc8, B: 0x40, A: 0x48}
	colCurrent = color.NRGBA{R: 0xff, G: 0x80, B: 0x10, A: 0x90}
)

// paintMatches tints ms (all in ed's text, in order) over an editor just laid out at the origin.
func paintMatches(gtx C, ed *widget.Editor, size image.Point, ms []match, cur match) {
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	var regs []widget.Region
	first := sort.Search(len(ms), func(i int) bool {
		regs = ed.Regions(0, ms[i].end, regs)
		return len(regs) > 0
	})
	for _, m := range ms[first:] {
		regs = ed.Regions(m.start, m.end, regs)
		if len(regs) == 0 {
			break
		}
		col := colMatch
		if m == cur {
			col = colCurrent
		}
		for _, reg := range regs {
			paint.FillShape(gtx.Ops, col, clip.Rect(reg.Bounds).Op())
		}
	}
}

// searchableCode is u.code with the search matches painted over the text.
func (u *UI) searchableCode(gtx C, ed *widget.Editor, lang int, r *runner.Result) D {
	f := &u.extra.find
	if !f.open {
		return u.code(gtx, ed, "", lang)
	}
	u.search(r)
	var cur match
	if len(f.matches) > 0 {
		cur = f.matches[f.cur]
		if f.jump {
			f.jump = false
			ed.SetCaret(cur.start, cur.start)
			f.settle = 2
		}
	}
	gtx.Constraints.Min = gtx.Constraints.Max
	return area(gtx, func(gtx C) D {
		gtx.Constraints.Min = gtx.Constraints.Max
		dims := u.codeText(gtx, ed, "", lang)
		paintMatches(gtx, ed, dims.Size, f.matches, cur)
		if len(f.matches) > 0 {
			// The panel, seen from here: responseContent puts it 8dp down the content and 14dp
			// from its right, and the editor is areaPad in from a box that starts 6dp down.
			right, top := dims.Size.X+gtx.Dp(areaPad)-gtx.Dp(14), gtx.Dp(2)-gtx.Dp(areaPad)
			r := image.Rect(right-f.panel.X, top, right, top+f.panel.Y)
			f.drop = clearMatch(gtx, ed, cur, r, f.settle > 0)
		}
		f.settle = max(f.settle-1, 0)
		return dims
	})
}

// largeBody is the virtualised line list for bodies too big for the editor. Lines with matches
// get an editor of their own, which knows where wrapped text ends up.
func (u *UI) largeBody(gtx C, r *runner.Result) D {
	f := &u.extra.find
	lines := u.bodyLines(r)
	if f.shapedBytes > maxShaped {
		u.resetShaper()
	}
	var cur match
	if f.open {
		u.search(r)
		if len(f.matches) > 0 {
			cur = f.matches[f.cur]
		}
	}
	if f.pending {
		f.pending = false
		u.content.Position = f.pendingAt
	}
	if f.open && f.jump && len(f.matches) > 0 {
		// A few lines above come along, so the panel doesn't cover the match.
		u.content.Position = layout.Position{First: max(cur.line-3, 0), BeforeEnd: true}
	}
	return boxed(gtx, func(gtx C) D {
		view, width := gtx.Constraints.Max.Y, gtx.Constraints.Max.X
		rowY := 0 // of the next line, while the list shows the first one
		return material.List(u.th, &u.content).Layout(gtx, len(lines), func(gtx C, i int) D {
			var here []match
			if f.open {
				a := sort.Search(len(f.matches), func(k int) bool { return f.matches[k].line >= i })
				b := sort.Search(len(f.matches), func(k int) bool { return f.matches[k].line > i })
				here = f.matches[a:b]
			}
			if i == 0 {
				rowY = 0
			}
			f.countShaped(i, lines[i])
			if len(here) == 0 {
				// A copy: what the shaper keeps would otherwise hold the whole body in memory.
				d := u.monoLabel(strings.Clone(lines[i]), colFg)(gtx)
				rowY += d.Size.Y
				return d
			}
			if f.lineEds == nil {
				f.lineEds = map[int]*widget.Editor{}
			}
			ed := f.lineEds[i]
			if ed == nil {
				if len(f.lineEds) >= maxLineEds {
					clear(f.lineEds) // those still in view are made again
				}
				ed = &widget.Editor{ReadOnly: true}
				ed.SetText(lines[i])
				f.lineEds[i] = ed
			}
			gtx.Constraints.Min.Y = 0
			dims := u.codeText(gtx, ed, "", langNone)
			paintMatches(gtx, ed, dims.Size, here, cur)
			if i == cur.line && u.content.Position.First == 0 {
				// The first lines can't be scrolled further down: the panel gives way. It sits
				// 8dp down the content; the lines start areaPad into a box 6dp down.
				pad := gtx.Dp(areaPad)
				hit := matchBounds(ed, cur).Add(image.Pt(pad, gtx.Dp(6)+pad+rowY-u.content.Position.Offset))
				right, top := width+2*pad-gtx.Dp(14), gtx.Dp(8)
				if hit.Overlaps(image.Rect(right-f.panel.X, top, right, top+f.panel.Y)) {
					f.drop = hit.Max.Y + gtx.Dp(2) - top
				}
			}
			rowY += dims.Size.Y
			if f.jump && i == cur.line {
				// A wrapped line may be taller than the view: go to the match inside it.
				f.jump = false
				if regs := ed.Regions(cur.start, cur.end, nil); len(regs) > 0 {
					y := max(regs[0].Bounds.Min.Y-view/3, 0)
					f.pendingAt, f.pending = layout.Position{First: i, Offset: y, BeforeEnd: true}, true
					gtx.Execute(op.InvalidateCmd{})
				}
			}
			return dims
		})
	})
}
