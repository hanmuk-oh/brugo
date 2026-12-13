package ui

import (
	"fmt"
	"image"
	"image/color"
	"path"
	"strings"

	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
)

// The Runner's request list grouped by folder: a header per folder ticks everything under it and
// says whether its members run in order or in parallel. A header for the folder being run (or the
// collection) comes first.

type pickFolderState struct {
	box    widget.Bool
	fold   widget.Clickable
	mode   widget.Clickable
	closed bool
}

type pickRow struct {
	pick   *runPick // nil for a folder header
	folder string   // below the screen's folder
	depth  int
	top    bool // the header of the screen's own folder
}

// folderOf is the folder of a request, relative to the one being run.
func (s *runnerScreen) folderOf(p *runPick) string {
	return strings.Trim(strings.TrimPrefix(parentDir(p.rel), s.dir), "/")
}

// under are the listed requests in a folder or its subfolders.
func (s *runnerScreen) under(listed []*runPick, folder string) []*runPick {
	var out []*runPick
	for _, p := range listed {
		if f := s.folderOf(p); f == folder || strings.HasPrefix(f, folder+"/") {
			out = append(out, p)
		}
	}
	return out
}

func (s *runnerScreen) folder(name string) *pickFolderState {
	if s.folders == nil {
		s.folders = map[string]*pickFolderState{}
	}
	f := s.folders[name]
	if f == nil {
		f = &pickFolderState{}
		s.folders[name] = f
	}
	return f
}

// rows lays the list out as a tree, keeping the run order: a folder that the order visits twice
// gets a header each time. Rows inside a closed folder are left out.
func (s *runnerScreen) treeRows(listed []*runPick) []pickRow {
	var out []pickRow
	var prev []string
	for _, p := range listed {
		var parts []string
		if f := s.folderOf(p); f != "" {
			parts = strings.Split(f, "/")
		}
		same := 0
		for same < len(parts) && same < len(prev) && parts[same] == prev[same] {
			same++
		}
		hidden := false
		for i := range parts {
			name := strings.Join(parts[:i+1], "/")
			if i >= same && !hidden {
				out = append(out, pickRow{folder: name, depth: i})
			}
			hidden = hidden || s.folder(name).closed
		}
		if !hidden {
			out = append(out, pickRow{pick: p, depth: len(parts)})
		}
		prev = parts
	}
	return out
}

// dirOf is a folder below the screen's as the collection names it.
func (s *runnerScreen) dirOf(folder string) string { return path.Join(s.dir, folder) }

// modeEvents applies clicks on the mode icons, before anything orders the list.
func (u *UI) modeEvents(gtx C) {
	for name, f := range u.runs.folders {
		if f.mode.Clicked(gtx) && u.canParallel() {
			u.toggleParallel(u.runs.dirOf(name))
		}
	}
}

// modeIcon draws how a folder runs, as bars on a time line: one after another, or all at once.
func modeIcon(parallel bool, c color.NRGBA) func(C, int) {
	return func(gtx C, px int) {
		h := max(px/6, 2)
		for i := range 3 {
			x, w := i*px/3, px/3
			if parallel {
				x, w = px/8, px-px/4
			}
			y := px/8 + i*(px-px/4-h)/2
			paint.FillShape(gtx.Ops, c, clip.UniformRRect(image.Rect(x, y, x+w, y+h), h/2).Op(gtx.Ops))
		}
	}
}

// modeToggle is the clickable mode icon with its tooltip.
func (u *UI) modeToggle(gtx C, f *pickFolderState, parallel bool) D {
	can := u.canParallel()
	tip, label, col := "Runs in order, one at a time. Click to run in parallel.", "Run in order", colMuted
	if parallel {
		tip, label, col = "Runs in parallel: everything directly in it starts together. Click to run in order.", "Run in parallel", colAccent
	}
	if !can {
		tip, col = "Parallel runs need the resident engine; bru runs everything in order.", colFaint
	}
	gtx.Constraints.Min = image.Point{}
	dims := f.mode.Layout(gtx, func(gtx C) D {
		semantic.DescriptionOp(label).Add(gtx.Ops)
		return layout.UniformInset(3).Layout(gtx, func(gtx C) D {
			bg := color.NRGBA{}
			switch {
			case parallel && can:
				bg = tint(colAccent, 0x30)
			case f.mode.Hovered():
				bg = colRow
			}
			return card(gtx, bg, radSm, func(gtx C) D {
				return layout.UniformInset(3).Layout(gtx, icon(14, modeIcon(parallel, col)))
			})
		})
	})
	if f.mode.Hovered() {
		u.tooltip(gtx, image.Pt(0, dims.Size.Y-gtx.Dp(2)), false, tip)
	}
	return dims
}

// modeWord says the mode beside a folder's name.
func (u *UI) modeWord(parallel bool) layout.Widget {
	if parallel && u.canParallel() {
		return oneLine(u.th, fsSmall, "parallel", colAccent)
	}
	return oneLine(u.th, fsSmall, "in order", colMuted)
}

// railed marks a row whose folder runs in parallel with a line down its left.
func (u *UI) railed(gtx C, indent unit.Dp, parallel bool, w layout.Widget) D {
	dims := layout.Inset{Left: indent + 8}.Layout(gtx, w)
	if parallel && u.canParallel() {
		x := gtx.Dp(indent)
		paint.FillShape(gtx.Ops, colAccent, clip.Rect(image.Rect(x, 0, x+gtx.Dp(2), dims.Size.Y)).Op())
	}
	return dims
}

func (u *UI) runnerTop(gtx C) D {
	s := u.runs
	parallel := s.parallel[s.dir]
	return layout.Inset{Bottom: 2, Right: 8}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return u.modeToggle(gtx, s.folder(""), parallel) }),
			layout.Rigid(gap(6)),
			layout.Rigid(func(gtx C) D {
				return textRow(gtx,
					layout.Rigid(oneLine(u.th, fsBody, u.runnerTitle(), colFg)),
					layout.Rigid(gap(10)),
					layout.Rigid(u.modeWord(parallel)),
				)
			}),
		)
	})
}

// folderEvents applies clicks on the headers, before anything counts the selection.
func (s *runnerScreen) folderEvents(gtx C, listed []*runPick) {
	for name, f := range s.folders {
		if f.fold.Clicked(gtx) {
			f.closed = !f.closed
		}
		if f.box.Update(gtx) {
			all := true
			members := s.under(listed, name)
			for _, p := range members {
				all = all && p.on.Value
			}
			for _, p := range members {
				p.on.Value = !all
			}
		}
	}
}

func (u *UI) runnerFolder(gtx C, listed []*runPick, row pickRow) D {
	s := u.runs
	f := s.folder(row.folder)
	members := s.under(listed, row.folder)
	on := 0
	for _, p := range members {
		if p.on.Value {
			on++
		}
	}
	f.box.Value = on == len(members)
	parallel := s.parallel[s.dirOf(row.folder)]
	mark := chevronDown
	if f.closed {
		mark = chevronRight
	}
	name := row.folder[strings.LastIndex(row.folder, "/")+1:]
	return layout.Inset{Top: 4, Bottom: 1, Right: 8}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Min = image.Point{}
				state := checkOff
				switch {
				case on > 0 && on < len(members): // a dash: some of them
					state = checkSome
				case f.box.Value:
					state = checkOn
				}
				hovered := f.box.Hovered()
				return f.box.Layout(gtx, func(gtx C) D {
					semantic.CheckBox.Add(gtx.Ops)
					return checkGlyph(gtx, state, false, true, hovered)
				})
			}),
			layout.Rigid(gap(2)),
			layout.Rigid(func(gtx C) D { return u.modeToggle(gtx, f, parallel) }),
			layout.Rigid(gap(4)),
			layout.Flexed(1, func(gtx C) D {
				return f.fold.Layout(gtx, func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return textRow(gtx,
						layout.Rigid(fixedWidth(18, icon(10, mark(colMuted)))),
						layout.Rigid(oneLine(u.th, fsBody, name, colFg)),
						layout.Rigid(gap(10)),
						layout.Rigid(oneLine(u.th, fsSmall, fmt.Sprintf("%d/%d", on, len(members)), colMuted)),
						layout.Rigid(gap(10)),
						layout.Rigid(u.modeWord(parallel)),
					)
				})
			}),
		)
	})
}
