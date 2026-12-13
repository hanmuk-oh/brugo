package ui

import (
	"image"
	"regexp"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

// A small Markdown renderer for the Docs preview: headings, lists, quotes, code fences,
// rules, and inline code, bold, italic and links. Tables are shown as their source.

type mdKind int

const (
	mdPara mdKind = iota
	mdHeading
	mdItem
	mdQuote
	mdCode
	mdRule
)

type mdBlock struct {
	kind   mdKind
	level  int    // heading level, or list nesting
	marker string // list bullet or number
	text   string
}

var (
	mdHeadingRE = regexp.MustCompile(`^(#{1,6})\s+(.*?)\s*#*$`)
	mdItemRE    = regexp.MustCompile(`^(\s*)([-*+]|\d+[.)])\s+(.*)$`)
	mdRuleRE    = regexp.MustCompile(`^\s*(?:(?:-\s*){3,}|(?:\*\s*){3,}|(?:_\s*){3,})$`)
)

func parseMarkdown(src string) []mdBlock {
	var out []mdBlock
	open := false // the last block takes continuation lines
	add := func(b mdBlock, more bool) { out, open = append(out, b), more }
	all := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	for i := 0; i < len(all); i++ {
		s := all[i]
		t := strings.TrimSpace(s)
		switch {
		case strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~"):
			var code []string
			for i++; i < len(all) && !strings.HasPrefix(strings.TrimSpace(all[i]), t[:3]); i++ {
				code = append(code, all[i])
			}
			add(mdBlock{kind: mdCode, text: strings.Join(code, "\n")}, false)
		case t == "":
			open = false
		case strings.HasPrefix(t, "|"):
			if n := len(out); n > 0 && open && out[n-1].kind == mdCode {
				out[n-1].text += "\n" + t
			} else {
				add(mdBlock{kind: mdCode, text: t}, true)
			}
		case mdHeadingRE.MatchString(t):
			m := mdHeadingRE.FindStringSubmatch(t)
			add(mdBlock{kind: mdHeading, level: len(m[1]), text: m[2]}, false)
		case mdRuleRE.MatchString(s):
			add(mdBlock{kind: mdRule}, false)
		case mdItemRE.MatchString(s):
			m := mdItemRE.FindStringSubmatch(s)
			marker := m[2]
			if len(marker) == 1 && strings.ContainsAny(marker, "-*+") {
				marker = "•"
			}
			add(mdBlock{kind: mdItem, level: len(strings.ReplaceAll(m[1], "\t", "  ")) / 2, marker: marker, text: m[3]}, true)
		case strings.HasPrefix(t, ">"):
			q := strings.TrimSpace(t[1:])
			if n := len(out); n > 0 && open && out[n-1].kind == mdQuote {
				out[n-1].text += " " + q
			} else {
				add(mdBlock{kind: mdQuote, text: q}, true)
			}
		default:
			if n := len(out); n > 0 && open && out[n-1].kind != mdCode {
				out[n-1].text += " " + t
			} else {
				add(mdBlock{kind: mdPara, text: t}, true)
			}
		}
	}
	return out
}

type mdSpan struct {
	text               string
	code, bold, italic bool
	link               bool
}

// Alternatives in order: code, image, link, bold, italic.
var mdInlineRE = regexp.MustCompile("`([^`]+)`" + `|!\[([^\]]*)\]\([^)]*\)|\[([^\]]+)\]\(([^)\s]+)[^)]*\)|\*\*(.+?)\*\*|__(.+?)__|\*([^*\s][^*]*?)\*|\b_([^_]+)_\b`)

func parseInline(s string, base mdSpan) []mdSpan {
	var out []mdSpan
	add := func(sp mdSpan, text string) {
		if text != "" {
			sp.text = text
			out = append(out, sp)
		}
	}
	for {
		m := mdInlineRE.FindStringSubmatchIndex(s)
		if m == nil {
			add(base, s)
			return out
		}
		add(base, s[:m[0]])
		group := func(i int) string {
			if m[2*i] < 0 {
				return ""
			}
			return s[m[2*i]:m[2*i+1]]
		}
		sp := base
		switch {
		case m[2] >= 0:
			sp.code = true
			add(sp, group(1))
		case m[4] >= 0:
			add(base, "[image: "+group(2)+"]")
		case m[6] >= 0:
			sp.link = true
			add(sp, group(3))
			if url := group(4); url != group(3) {
				add(base, " ("+url+")")
			}
		case m[10] >= 0 || m[12] >= 0:
			sp.bold = true
			out = append(out, parseInline(group(5)+group(6), sp)...)
		default:
			sp.italic = true
			out = append(out, parseInline(group(7)+group(8), sp)...)
		}
		s = s[m[1]:]
	}
}

// flow lays spans out word by word, so that styles can change within a line.
func (u *UI) flow(gtx C, size unit.Sp, spans []mdSpan) D {
	x, y, first := 0, 0, -1
	// The words of a line are placed together, on one baseline.
	type word struct {
		x    int
		call op.CallOp
		dims D
	}
	var line []word
	flush := func() {
		asc, desc := 0, 0
		for _, w := range line {
			asc, desc = max(asc, w.dims.Size.Y-w.dims.Baseline), max(desc, w.dims.Baseline)
		}
		for _, w := range line {
			at(gtx, image.Pt(w.x, y+asc-(w.dims.Size.Y-w.dims.Baseline)), w.call)
		}
		if first < 0 && len(line) > 0 {
			first = y + asc
		}
		y, line = y+asc+desc, line[:0]
	}
	space := gtx.Sp(size) * 28 / 100
	pending := false // white space since the last word
	for _, sp := range spans {
		words := strings.Fields(sp.text)
		if strings.TrimLeft(sp.text, " \t") != sp.text {
			pending = true
		}
		for i, w := range words {
			if i > 0 {
				pending = true
			}
			rec, dims := record(gtx, func(gtx C) D {
				gtx.Constraints.Min = image.Point{}
				l := material.Label(u.th, size, w)
				l.Color = colFg
				if sp.bold {
					l.Font.Weight = font.Bold
				}
				if sp.italic {
					l.Font.Style = font.Italic
				}
				if sp.code {
					l.Font.Typeface, l.Color = codeFaces, colCyan
				}
				if sp.link {
					l.Color = colAccent
				}
				return l.Layout(gtx)
			})
			sw := 0
			if pending && x > 0 {
				sw = space
			}
			if x > 0 && x+sw+dims.Size.X > gtx.Constraints.Max.X {
				flush()
				x, sw = 0, 0
			}
			line = append(line, word{x + sw, rec, dims})
			x += sw + dims.Size.X
			pending = false
		}
		if strings.TrimRight(sp.text, " \t") != sp.text {
			pending = true
		}
	}
	flush()
	return D{Size: image.Pt(gtx.Constraints.Max.X, y), Baseline: max(y-first, 0)}
}

func (u *UI) markdownBlock(gtx C, b mdBlock) D {
	switch b.kind {
	case mdHeading:
		size := []unit.Sp{22, 19, 17, 15, 14, 14}[b.level-1]
		return layout.Inset{Top: 4}.Layout(gtx, func(gtx C) D { return u.flow(gtx, size, parseInline(b.text, mdSpan{bold: true})) })
	case mdItem:
		return layout.Inset{Left: unit.Dp(8 + 18*b.level)}.Layout(gtx, func(gtx C) D {
			return textRow(gtx,
				layout.Rigid(fixedWidth(22, u.label(fsBody, b.marker, colMuted, font.Font{}))),
				layout.Flexed(1, func(gtx C) D { return u.flow(gtx, 14, parseInline(b.text, mdSpan{})) }),
			)
		})
	case mdQuote:
		m := op.Record(gtx.Ops)
		dims := layout.Inset{Left: 12}.Layout(gtx, func(gtx C) D { return u.flow(gtx, 14, parseInline(b.text, mdSpan{italic: true})) })
		call := m.Stop()
		rounded(gtx, image.Pt(gtx.Dp(3), dims.Size.Y), 1, colBorder)
		call.Add(gtx.Ops)
		return dims
	case mdCode:
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return card(gtx, colRow, radCtl, func(gtx C) D {
			return layout.UniformInset(10).Layout(gtx, u.monoLabel(b.text, colFg))
		})
	case mdRule:
		return layout.Inset{Top: 4, Bottom: 4}.Layout(gtx, hline)
	}
	return u.flow(gtx, 14, parseInline(b.text, mdSpan{}))
}

func (u *UI) markdownBlocks(gtx C, src string) D {
	var children []layout.FlexChild
	for _, b := range parseMarkdown(src) {
		children = append(children, layout.Rigid(func(gtx C) D {
			return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx C) D { return u.markdownBlock(gtx, b) })
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// docsEditor is the Docs section: Markdown source, or how it reads.
func (u *UI) docsEditor(gtx C, d *draft) D {
	for i := range d.docsBtns {
		if d.docsBtns[i].Clicked(gtx) {
			d.preview = i == 1
		}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(u.tabButton(&d.docsBtns[0], "Edit", !d.preview)),
				layout.Rigid(u.tabButton(&d.docsBtns[1], "Preview", d.preview)),
			)
		}),
		layout.Rigid(vgap(8)),
		layout.Flexed(1, func(gtx C) D {
			if !d.preview {
				return u.code(gtx, &d.docs, "Documentation (Markdown)", langNone)
			}
			blocks := parseMarkdown(d.docs.Text())
			if len(blocks) == 0 {
				return u.para(fsBody, "Nothing to preview.", colMuted, font.Font{})(gtx)
			}
			return material.List(u.th, &d.docsList).Layout(gtx, len(blocks), func(gtx C, i int) D {
				return layout.Inset{Bottom: 8, Right: 8}.Layout(gtx, func(gtx C) D { return u.markdownBlock(gtx, blocks[i]) })
			})
		}),
	)
}
