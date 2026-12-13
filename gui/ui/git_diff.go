package ui

// The diff pane of the Git screen: reading both versions of a file, turning them into rows off
// the UI goroutine, and drawing those.

import (
	"context"
	"image"
	"image/color"
	"path"
	"strconv"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/gitdiff"
	"github.com/hanmuk-oh/brugo/internal/runner"
)

const vertical = layout.Vertical

type layoutPosition = layout.Position

// gitSide is one version of a file.
type gitSide struct {
	exists bool
	work   bool   // the working tree
	rev    string // else this revision, "" = the index
	path   string
}

// gitSpec is a comparison to show.
type gitSpec struct {
	key      string // identifies the pane, to keep the scroll position
	old, new gitSide
	title    string
	status   string // Added, Modified…
}

const (
	rowSection = iota + 1
	rowField
	rowLine
	rowNote
)

type diffRow struct {
	kind     int
	text     string // section, field name, note or line
	note     string // of a field: disabled and the like
	change   byte   // of a field: + - ~
	line     gitdiff.Line
	numbered bool
	warn     bool
}

type gitDiff struct {
	title, status string
	path          string // of the file, from the top
	name          gitName
	notes         []diffRow
	fields        []diffRow // nil when there is no field view
	text          []diffRow
}

type gitDiffView struct {
	key     string
	seq     int
	loading bool
	diff    *gitDiff
	raw     bool // show the text of a file that has a field view
	list    widget.List

	fieldsBtn, textBtn, openBtn widget.Clickable
}

func (v *gitDiffView) clear() {
	v.seq++
	v.key, v.diff, v.loading = "", nil, false
}

// gitShowDiff loads a comparison into the pane, leaving what is there until it arrives.
func (u *UI) gitShowDiff(spec gitSpec) {
	g := &u.git
	v := &g.view
	if v.key != spec.key {
		v.key, v.diff, v.raw = spec.key, nil, false
		v.list.Position = layout.Position{}
	}
	v.seq++
	v.loading = true
	seq, repo, engine := v.seq, g.repo, u.engine
	u.gitGo(func() func() {
		d := loadGitDiff(context.Background(), repo, engine, spec)
		return func() {
			if g.view.seq == seq {
				g.view.diff, g.view.loading = d, false
			}
		}
	})
}

// shared is a side as the gitdiff package takes it.
func (s gitSide) shared() gitdiff.Side {
	return gitdiff.Side{Exists: s.exists, Work: s.work, Rev: s.rev, Path: s.path}
}

func binary(b []byte) bool { return gitdiff.Binary(b) }

func loadGitDiff(ctx context.Context, repo *runner.GitRepo, parser gitdiff.Parser, spec gitSpec) *gitDiff {
	d := &gitDiff{title: spec.title, status: spec.status, path: spec.new.path}
	old, err := gitdiff.Read(ctx, repo, spec.old.shared())
	if err == nil {
		var cur runner.GitContent
		if cur, err = gitdiff.Read(ctx, repo, spec.new.shared()); err == nil {
			d.name = gitdiff.NameFile(spec.old.path, spec.new.path, old.Data, cur.Data)
			d.build(parser, spec, old, cur)
		}
	}
	if err != nil {
		d.say(true, "Couldn't read the file: "+err.Error())
	}
	return d
}

func (d *gitDiff) say(warn bool, text string) {
	d.notes = append(d.notes, diffRow{kind: rowNote, text: text, warn: warn})
}

func (d *gitDiff) build(parser gitdiff.Parser, spec gitSpec, old, cur runner.GitContent) {
	sizes := func() string {
		switch {
		case !old.Exists:
			return humanBytes(int(cur.Size))
		case !cur.Exists:
			return humanBytes(int(old.Size))
		}
		return humanBytes(int(old.Size)) + " → " + humanBytes(int(cur.Size))
	}
	switch {
	case old.Submodule != "" || cur.Submodule != "":
		d.say(false, "A submodule or nested repository · "+strings.Trim(old.Submodule+" → "+cur.Submodule, " →"))
		return
	case old.TooBig || cur.TooBig:
		d.say(false, "Too large to show ("+sizes()+").")
		return
	case binary(old.Data) || binary(cur.Data):
		d.say(false, "Binary file · "+sizes())
		return
	case !old.Exists && !cur.Exists:
		d.say(false, "The file is no longer there.")
		return
	}
	a, b := string(old.Data), string(cur.Data)
	linesA, linesB := gitdiff.TextLines(a), gitdiff.TextLines(b)
	if old.Exists && cur.Exists {
		switch {
		case a == b && spec.old.path != spec.new.path:
			d.say(false, "Renamed; the contents are the same.")
		case a == b:
			d.say(false, "The contents are the same (the file mode may differ).")
		case strings.Join(linesA, "\n") == strings.Join(linesB, "\n"):
			d.say(false, "Only the line endings differ.")
		}
	} else if a+b == "" {
		d.say(false, "An empty file.")
	}

	var r gitdiff.Redactor
	p := spec.new.path
	if !cur.Exists {
		p = spec.old.path
	}
	kind, format := gitdiff.Kind(p, a, b)
	parsed := false
	if kind != "" {
		oldDoc, newDoc, err := gitdiff.ParseSides(parser, kind, format, old, cur)
		if err != "" {
			d.say(true, err+" Showing the text instead.")
		} else {
			parsed = true
			changes, reordered := gitdiff.Docs(kind, oldDoc, newDoc, &r, gitAuth)
			d.fields = fieldRows(changes)
			switch {
			case reordered:
				d.fields = []diffRow{{kind: rowNote, text: "Only the order of entries changed. The Text view shows where."}}
			case len(changes) == 0 && a != b:
				d.fields = []diffRow{{kind: rowNote, text: "No field changed: only formatting, comments or keys brugo doesn't read. See the Text view."}}
			case len(changes) == 0:
				d.fields = []diffRow{}
			}
		}
	}

	how := gitdiff.MaskingFor(p, kind, parsed)
	if how == gitdiff.EnvFile && strings.HasSuffix(p, ".bru") {
		how = gitdiff.DotEnv // `name: value` there
	}
	shownA, shownB := r.Lines(linesA, how), r.Lines(linesB, how)
	lines := gitdiff.Hunks(gitdiff.Lines(linesA, linesB), 3) // compared as they are, shown cleaned
	if len(lines) == 0 && !(old.Exists && cur.Exists) {
		return
	}
	for _, l := range lines {
		switch {
		case l.Old > 0 && l.Op != '+':
			l.Text = shownA[l.Old-1]
		case l.New > 0:
			l.Text = shownB[l.New-1]
		}
		d.text = append(d.text, diffRow{kind: rowLine, line: l, numbered: true})
	}
}

// fieldRows lays out field changes under section headings.
func fieldRows(changes []gitdiff.Change) []diffRow {
	out := []diffRow{}
	kinds := map[gitdiff.RowKind]int{gitdiff.RowSection: rowSection, gitdiff.RowField: rowField, gitdiff.RowLine: rowLine}
	for _, r := range gitdiff.Rows(changes) {
		out = append(out, diffRow{kind: kinds[r.Kind], text: r.Text, note: r.Note, change: r.Change, line: r.Line})
	}
	return out
}

// ---------------------------------------------------------------- drawing

func tint(c color.NRGBA, alpha uint8) color.NRGBA {
	c.A = alpha
	return c
}

// wash is c laid faintly over the window background. Blended here, not with alpha: Gio mixes in
// linear light, which all but loses a faint colour on white.
func wash(c color.NRGBA, amount float32) color.NRGBA {
	blend := func(a, b uint8) uint8 { return uint8(float32(a)*(1-amount) + float32(b)*amount) }
	return color.NRGBA{R: blend(colBg.R, c.R), G: blend(colBg.G, c.G), B: blend(colBg.B, c.B), A: 0xff}
}

// diffPane draws the header and rows of the comparison.
func (u *UI) diffPane(gtx C) D {
	v := &u.git.view
	d := v.diff
	if d == nil {
		msg := "Select a file to see what changed"
		if v.loading {
			msg = "Comparing…"
		}
		return layout.Center.Layout(gtx, u.para(fsBody, msg, colMuted, font.Font{}))
	}
	if v.fieldsBtn.Clicked(gtx) {
		v.raw, v.list.Position = false, layout.Position{}
	}
	if v.textBtn.Clicked(gtx) {
		v.raw, v.list.Position = true, layout.Position{}
	}
	rows := d.text
	if d.fields != nil && !v.raw {
		rows = d.fields
	}
	all := append(append([]diffRow{}, d.notes...), rows...)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							gtx.Constraints.Max.X = max(gtx.Constraints.Max.X-gtx.Dp(90), 0)
							return u.diffHeading(&v.openBtn, d)(gtx)
						}),
						layout.Rigid(gap(10)),
						layout.Rigid(u.label(fsSmall, d.status, colMuted, font.Font{})),
					)
				}),
				layout.Rigid(func(gtx C) D {
					if d.fields == nil {
						return D{}
					}
					return layout.Flex{}.Layout(gtx,
						layout.Rigid(u.tabButton(&v.fieldsBtn, "Changes", !v.raw)),
						layout.Rigid(u.tabButton(&v.textBtn, "Text", v.raw)),
					)
				}),
			)
		}),
		layout.Rigid(func(gtx C) D {
			if d.name.Label() == "" {
				return D{}
			}
			l := material.Label(u.th, fsCaption, d.title)
			l.Color, l.MaxLines = colMuted, 1
			return l.Layout(gtx)
		}),
		layout.Rigid(vgap(4)),
		layout.Flexed(1, func(gtx C) D {
			return area(gtx, func(gtx C) D {
				gtx.Constraints.Min = gtx.Constraints.Max
				return material.List(u.th, &v.list).Layout(gtx, len(all), func(gtx C, i int) D {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return u.diffRowView(gtx, all[i])
				})
			})
		}),
	)
}

func (u *UI) diffRowView(gtx C, r diffRow) D {
	switch r.kind {
	case rowSection:
		return layout.Inset{Top: 12, Bottom: 2, Left: 4}.Layout(gtx, u.label(fsCaption, strings.ToUpper(r.text), colMuted, boldFont))
	case rowNote:
		col := colMuted
		if r.warn {
			col = colWarn
		}
		return layout.UniformInset(6).Layout(gtx, u.para(fsBody, r.text, col, font.Font{}))
	case rowField:
		word, col := "changed", colWarn
		switch r.change {
		case '+':
			word, col = "added", colPass
		case '-':
			word, col = "removed", colFail
		}
		return layout.Inset{Top: 8, Bottom: 3, Left: 4}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(fixedWidth(70, func(gtx C) D {
					gtx.Constraints.Min.X = 0
					return card(gtx, wash(col, 0.18), radSm, func(gtx C) D {
						return layout.Inset{Top: 1, Bottom: 2, Left: 6, Right: 6}.Layout(gtx, u.label(fsCaption, word, col, boldFont))
					})
				})),
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Max.X = gtx.Constraints.Max.X * 3 / 4
					return u.label(fsBody, r.text, colFg, boldFont)(gtx)
				}),
				layout.Rigid(gap(10)),
				layout.Rigid(u.label(fsCaption, r.note, colMuted, font.Font{})),
			)
		})
	}
	l := r.line
	if l.Op == '@' {
		return layout.Inset{Left: 8, Top: 1, Bottom: 1}.Layout(gtx, u.monoLabel("···", colMuted))
	}
	bg, fg, sign := color.NRGBA{}, colFg, " "
	switch l.Op {
	case '+':
		bg, sign = wash(colPass, 0.17), "+"
	case '-':
		bg, sign = wash(colFail, 0.17), "-"
	default:
		fg = colMuted
	}
	text := l.Text
	if runes := []rune(text); len(runes) > 1500 {
		text = string(runes[:1500]) + " …"
	}
	number := func(n int) layout.FlexChild {
		return layout.Rigid(fixedWidth(34, func(gtx C) D {
			if n == 0 {
				return D{}
			}
			return u.monoLabel(strconv.Itoa(n), tint(colMuted, 0xb0))(gtx)
		}))
	}
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 6, Right: 6, Top: 1, Bottom: 1}.Layout(gtx, func(gtx C) D {
		var items []layout.FlexChild
		if r.numbered {
			items = append(items, number(l.Old), number(l.New))
		} else {
			items = append(items, layout.Rigid(gap(8)))
		}
		items = append(items,
			layout.Rigid(fixedWidth(16, u.monoLabel(sign, fg))),
			layout.Flexed(1, u.monoLabel(text, fg)))
		return layout.Flex{}.Layout(gtx, items...)
	})
	call := m.Stop()
	dims.Size.X = gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, bg, clip.Rect{Max: image.Pt(dims.Size.X, dims.Size.Y)}.Op())
	call.Add(gtx.Ops)
	return dims
}

// statusWord is a change in words, and the letter and colour of its mark.
func statusWord(code byte) (string, string, color.NRGBA) {
	switch code {
	case 'A':
		return "Added", "A", colPass
	case 'D':
		return "Deleted", "D", colFail
	case 'R':
		return "Renamed", "R", colCyan
	case 'C':
		return "Copied", "C", colCyan
	case 'T':
		return "Type changed", "T", colWarn
	case '?':
		return "Untracked", "U", colPass
	case 'U':
		return "Conflict", "!", colFail
	}
	return "Modified", "M", colWarn
}

// gitTitle is the heading of a file's diff.
func (u *UI) gitTitle(p, orig string) string {
	title := u.gitRel(p)
	if orig != "" && orig != p {
		if path.Dir(orig) == path.Dir(p) {
			return path.Base(orig) + " → " + title
		}
		return u.gitRel(orig) + " → " + title
	}
	return title
}

// gitAuth names authentication for the field view as the editor does.
func gitAuth(mode, key string) (string, bool, bool) {
	for _, a := range authFields[mode] {
		if a.key == key {
			return a.label, a.secret, true
		}
	}
	return "", false, false
}
