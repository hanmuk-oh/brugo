package ui

import (
	"github.com/hanmuk-oh/brugo/internal/runner"
	"image"
	"path"
	"strings"

	"gioui.org/font"
	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/collection"
)

type treeRow struct {
	click  widget.Clickable
	arrow  widget.Clickable // opens and closes a folder
	drag   gesture.Drag
	height int // as last drawn
}

// dragState is a sidebar row being dragged.
type dragState struct {
	rel    string
	startY int // window Y at press
	active bool
	target string // row the pointer is over
	where  int    // -1 before, 0 into (folders), +1 after
}

func parentDir(rel string) string {
	if d := path.Dir(rel); d != "." && d != "/" {
		return d
	}
	return ""
}

// dropTarget maps a vertical offset from the top of row `from` onto the rows: which one the
// pointer is over and where on it. heights are the rows' pixel heights.
func dropTarget(heights []int, isDir []bool, from, offset int) (index, where int) {
	y := offset
	for i := 0; i < from; i++ {
		y += heights[i]
	}
	for i, h := range heights {
		if y < h || i == len(heights)-1 {
			switch {
			case isDir[i] && y > h/4 && y < h*3/4:
				return i, 0
			case y < h/2:
				return i, -1
			}
			return i, 1
		}
		y -= h
	}
	return 0, -1
}

// moveArgs turns a drop into the engine's move operation.
func (u *UI) moveArgs(rel, target string, where int) (dir, before string, ok bool) {
	t := u.node(target)
	if t == nil || u.node(rel) == nil || rel == target || strings.HasPrefix(target, rel+"/") {
		return "", "", false
	}
	switch {
	case where == 0 && t.IsDir:
		return target, "", true
	case where < 0:
		return parentDir(target), target, true
	}
	// after target: before its next sibling
	dir = parentDir(target)
	seen := false
	for _, n := range u.col.Nodes {
		if parentDir(n.Rel) != dir {
			continue
		}
		if seen && n.Rel != rel {
			return dir, n.Rel, true
		}
		seen = seen || n.Rel == target
	}
	return dir, "", true
}

// saveUnder writes unsaved tabs of rel and its children before the files move.
func (u *UI) saveUnder(rel string) {
	for _, p := range u.pages {
		if p.key == rel || strings.HasPrefix(p.key, rel+"/") {
			u.save(p)
		}
	}
}

func (u *UI) move(rel, target string, where int) {
	dir, before, ok := u.moveArgs(rel, target, where)
	if !ok {
		return
	}
	u.saveUnder(rel)
	u.call("move", map[string]any{"path": rel, "dir": dir, "before": before}, func(out map[string]any) {
		u.results = renamed(u.results, rel, pathOf(out))
		u.refresh("")
		u.renamePages(rel, pathOf(out))
		u.refresh(pathOf(out))
	})
}

// renamed carries run results over to a moved or renamed item.
func renamed[V any](m map[string]V, from, to string) map[string]V {
	out := make(map[string]V, len(m))
	for k, v := range m {
		if k == from {
			k = to
		} else if rest, ok := strings.CutPrefix(k, from+"/"); ok {
			k = to + "/" + rest
		}
		out[k] = v
	}
	return out
}

func (u *UI) newRequest(dir string) {
	c := &u.create
	c.typ, c.method, c.picked = "http-request", "GET", false
	u.prompt("New Request", "", "Create", func(name string) {
		u.call("newRequest", map[string]any{"dir": dir, "name": name, "method": c.method, "type": c.typ, "typeChosen": c.picked}, func(out map[string]any) {
			u.forgetItem(pathOf(out))
			u.refresh(pathOf(out))
		})
	})
	u.modal.hint, u.modal.width = "Request name", 480 // the methods fit on one line
	u.modal.body = u.requestKind
	u.presetKind()
}

// newKind is what the New Request dialog has selected.
type newKind struct {
	typ, method string
	picked      bool // the type was clicked, so the collection preset doesn't apply
	types       [4]widget.Clickable
	methods     [7]widget.Clickable
}

func (u *UI) requestKind(gtx C) D {
	c := &u.create
	chips := func(btns []widget.Clickable, values, labels []string, current string, set func(string)) layout.Widget {
		return func(gtx C) D {
			var w []layout.Widget
			for i := range btns {
				if btns[i].Clicked(gtx) && !runner.Lacks(values[i]) {
					set(values[i])
					current = values[i]
				}
				chip := u.tabButton(&btns[i], labels[i], current == values[i])
				if runner.Lacks(values[i]) {
					chip = greyed(chip)
				}
				w = append(w, chip)
			}
			return u.tabRow(gtx, w)
		}
	}
	items := []layout.FlexChild{
		layout.Rigid(u.label(fsSmall, "TYPE", colMuted, boldFont)),
		layout.Rigid(chips(c.types[:], createTypes, createTypeLabels, c.typ, func(v string) {
			c.typ, c.method, c.picked = v, "GET", true
			if v == "graphql-request" {
				c.method = "POST"
			}
		})),
	}
	if c.typ == "http-request" {
		items = append(items,
			layout.Rigid(vgap(8)),
			layout.Rigid(u.label(fsSmall, "METHOD", colMuted, boldFont)),
			layout.Rigid(chips(c.methods[:], methods[:7], methods[:7], c.method, func(v string) { c.method = v })),
		)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, items...)
}

func (u *UI) newFolder(dir string) {
	u.prompt("New Folder", "", "Create", func(name string) {
		u.call("newFolder", map[string]any{"dir": dir, "name": name}, func(out map[string]any) {
			u.refresh(pathOf(out))
		})
	})
}

func (u *UI) renameItem(rel string) {
	n := u.node(rel)
	if n == nil {
		return
	}
	u.prompt("Rename", n.Name, "Rename", func(name string) {
		u.saveUnder(rel)
		u.call("rename", map[string]any{"path": rel, "name": name}, func(out map[string]any) {
			u.results = renamed(u.results, rel, pathOf(out))
			u.collapsed = renamed(u.collapsed, rel, pathOf(out))
			u.refresh("")
			u.renamePages(rel, pathOf(out))
			u.refresh(pathOf(out))
		})
	})
}

func (u *UI) cloneItem(rel string) {
	u.saveUnder(rel)
	u.call("clone", map[string]any{"path": rel}, func(out map[string]any) {
		u.forgetItem(pathOf(out))
		u.refresh(pathOf(out))
	})
}

func (u *UI) deleteItem(rel string) {
	n := u.node(rel)
	if n == nil {
		return
	}
	what := "Delete request \"" + n.Name + "\"? The file is removed from disk."
	if n.IsDir {
		what = "Delete folder \"" + n.Name + "\" and everything in it? The files are removed from disk."
	}
	u.confirm("Delete", what, "Delete", true, func() {
		u.call("delete", map[string]any{"path": rel}, func(map[string]any) {
			u.forgetItem(rel)
			u.refresh("")
			u.prunePages()
		})
	})
}

// itemMenu is the right-click menu of a row ("" = the empty area).
func (u *UI) itemMenu(rel string) {
	n := u.node(rel)
	if n == nil {
		u.popupAtMouse(
			item("New Request", func() { u.newRequest("") }),
			item("New Folder", func() { u.newFolder("") }),
			u.revealItem(""),
		)
		return
	}
	var items []*menuItem
	if n.IsDir {
		items = append(items,
			item("New Request", func() { u.newRequest(rel) }),
			item("New Folder", func() { u.newFolder(rel) }),
			item("Run Folder", func() { u.Run(rel, true) }),
			item("Load Test Folder…", func() { u.openLoad(rel) }),
		)
		items[2].sep = true
	} else {
		items = append(items, item("Run", func() { u.Run(rel, false) }))
		if !streamMethod(n.Method) {
			items = append(items, item("Load Test…", func() { u.openLoad(rel) }))
			items = append(items, item("Generate Code", func() { u.generateCode(rel) }))
		}
	}
	rename := item("Rename", func() { u.renameItem(rel) })
	rename.sep = true
	del := item("Delete", func() { u.deleteItem(rel) })
	del.sep, del.danger = true, true
	u.popupAtMouse(append(items, rename, item("Clone", func() { u.cloneItem(rel) }), u.revealItem(rel), del)...)
}

func (u *UI) sidebar(gtx C) D {
	fill(gtx, colPanel)
	u.syncTags()
	vis := u.visible()
	filtering := u.filtering()
	if u.filterBtn.Clicked(gtx) {
		u.filterOpen = !u.filterOpen
		u.tagSearch.SetText("")
		gtx.Execute(op.InvalidateCmd{})
	}
	if u.addItemBtn.Clicked(gtx) {
		u.newItemMenu()
	}
	blank := false // right-click that may have landed below the last row
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &u.blankTag, Kinds: pointer.Press})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok && e.Buttons.Contain(pointer.ButtonSecondary) {
			blank = true
		}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(u.collectionList),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 8, Left: 8, Right: 8, Bottom: 6}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D {
						return u.searchInput(gtx, &u.filter, "Filter requests…  (Ctrl+F)")
					}),
					layout.Rigid(gap(6)),
					layout.Rigid(func(gtx C) D {
						if !u.picked.Active() {
							return u.iconButton(&u.filterBtn, filterIcon)(gtx)
						}
						gtx.Constraints.Min = image.Point{}
						return u.push(&u.filterBtn, "", btnStyle{kind: btnPrimary, lead: filterIcon}, true)(gtx)
					}),
					layout.Rigid(gap(6)),
					layout.Rigid(u.iconButton(&u.addItemBtn, plusIcon)),
				)
			})
		}),
		layout.Rigid(u.filterArea),
		layout.Flexed(1, func(gtx C) D {
			size := gtx.Constraints.Max
			defer func() {
				// On top of the list but transparent, so rows still get their clicks.
				pass := pointer.PassOp{}.Push(gtx.Ops)
				area := clip.Rect{Max: size}.Push(gtx.Ops)
				event.Op(gtx.Ops, &u.blankTag)
				area.Pop()
				pass.Pop()
				if blank && u.popup == nil { // no row claimed it
					u.itemMenu("")
					gtx.Execute(op.InvalidateCmd{})
				}
			}()
			if len(vis) == 0 {
				return layout.UniformInset(12).Layout(gtx, u.para(fsBody, "No requests — right-click to add one", colMuted, font.Font{}))
			}
			return material.List(u.th, &u.tree).Layout(gtx, len(vis), func(gtx C, i int) D {
				if i >= len(vis) || vis[i] >= len(u.col.Nodes) { // the tree changed this frame
					return D{}
				}
				return u.treeRow(gtx, vis, i, filtering)
			})
		}),
	)
}

// newItemMenu is what the sidebar's + offers.
func (u *UI) newItemMenu() {
	dir := u.currentDir()
	u.popupAtMouse(
		item("New Request", func() { u.newRequest(dir) }),
		item("New Folder", func() { u.newFolder(dir) }),
	)
}

// searchInput is u.input with a magnifier inside the box.
func (u *UI) searchInput(gtx C, ed *widget.Editor, hint string) D {
	return u.box(gtx, ed, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(icon(13, searchIcon(colMuted))),
			layout.Rigid(gap(7)),
			layout.Flexed(1, func(gtx C) D {
				e := material.Editor(u.th, ed, hint)
				e.TextSize, e.Color, e.HintColor = fsBody, colFg, colMuted
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				dims := e.Layout(gtx)
				u.completion(gtx, ed, langNone)
				return dims
			}),
		)
	})
}

// currentDir is where "+" creates things: the selected folder, or the selected request's folder.
func (u *UI) currentDir() string {
	n := u.node(u.selected)
	switch {
	case n == nil:
		return ""
	case n.IsDir:
		return n.Rel
	}
	return parentDir(n.Rel)
}

func (u *UI) rowState(rel string) *treeRow {
	r := u.rows[rel]
	if r == nil {
		r = &treeRow{}
		u.rows[rel] = r
	}
	return r
}

// handleDrag follows one row's drag gesture and performs the drop.
func (u *UI) handleDrag(gtx C, row *treeRow, vis []int, i int) {
	rel := u.col.Nodes[vis[i]].Rel
	for {
		e, ok := row.drag.Update(gtx.Metric, gtx.Source, gesture.Both)
		if !ok {
			break
		}
		switch e.Kind {
		case pointer.Press:
			u.drag = &dragState{rel: rel, startY: int(e.Position.Y)}
		case pointer.Drag:
			d := u.drag
			if d == nil || d.rel != rel {
				continue
			}
			dy := int(e.Position.Y) - d.startY
			if !d.active && (dy > gtx.Dp(8) || dy < -gtx.Dp(8)) {
				d.active = true
			}
			if d.active {
				heights, dirs := make([]int, len(vis)), make([]bool, len(vis))
				for j, idx := range vis {
					n := u.col.Nodes[idx]
					heights[j], dirs[j] = max(u.rowState(n.Rel).height, row.height), n.IsDir
				}
				t, where := dropTarget(heights, dirs, i, int(e.Position.Y))
				d.target, d.where = u.col.Nodes[vis[t]].Rel, where
			}
		case pointer.Release:
			if d := u.drag; d != nil && d.active && d.rel == rel {
				u.move(d.rel, d.target, d.where)
			}
			u.drag = nil
		case pointer.Cancel:
			u.drag = nil
		}
	}
}

func (u *UI) treeRow(gtx C, vis []int, i int, filtering bool) D {
	n := &u.col.Nodes[vis[i]]
	row := u.rowState(n.Rel)
	if !filtering {
		u.handleDrag(gtx, row, vis, i)
	}
	// The arrow is inside the row, so a click on it reaches both.
	toggled := false
	for row.arrow.Clicked(gtx) {
		u.collapsed[n.Rel] = !u.collapsed[n.Rel]
		toggled = true
		gtx.Execute(op.InvalidateCmd{})
	}
	for {
		c, ok := row.click.Update(gtx)
		if !ok {
			break
		}
		u.selected = n.Rel
		gtx.Execute(key.FocusCmd{Tag: &u.treeTag})
		if n.IsDir {
			if !toggled {
				u.collapsed[n.Rel] = false
			}
		} else if c.NumClicks >= 2 {
			u.Run(n.Rel, false)
		}
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: row, Kinds: pointer.Press})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok && e.Buttons.Contain(pointer.ButtonSecondary) {
			u.selected = n.Rel
			u.itemMenu(n.Rel)
		}
	}

	selected := u.selected == n.Rel
	m := op.Record(gtx.Ops)
	dims := row.click.Layout(gtx, func(gtx C) D {
		return layout.Stack{}.Layout(gtx,
			layout.Expanded(func(gtx C) D {
				switch {
				case selected:
					fill(gtx, colRow)
				case row.click.Hovered():
					fill(gtx, colHover)
				}
				return D{Size: gtx.Constraints.Min}
			}),
			layout.Stacked(func(gtx C) D { return u.rowLabel(gtx, row, n, filtering) }),
		)
	})
	call := m.Stop()
	row.height = dims.Size.Y

	area := clip.Rect{Max: dims.Size}.Push(gtx.Ops)
	call.Add(gtx.Ops)
	pass := pointer.PassOp{}.Push(gtx.Ops)
	row.drag.Add(gtx.Ops)
	event.Op(gtx.Ops, row)
	pass.Pop()
	area.Pop()

	if d := u.drag; d != nil && d.active && d.target == n.Rel && d.rel != n.Rel {
		line := image.Rect(0, 0, dims.Size.X, gtx.Dp(2))
		switch d.where {
		case 0:
			c := colAccent
			c.A = 0x40
			paint.FillShape(gtx.Ops, c, clip.Rect{Max: dims.Size}.Op())
		case 1:
			line = line.Add(image.Pt(0, dims.Size.Y-gtx.Dp(2)))
			paint.FillShape(gtx.Ops, colAccent, clip.Rect(line).Op())
		default:
			paint.FillShape(gtx.Ops, colAccent, clip.Rect(line).Op())
		}
	}
	return dims
}

func (u *UI) rowLabel(gtx C, row *treeRow, n *collection.Node, filtering bool) D {
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	indent := sp3
	if !filtering {
		indent += unit.Dp(14 * n.Depth)
	}
	line := func(w layout.Widget) D {
		gtx.Constraints.Min.Y = 0
		content, dims := record(gtx, func(gtx C) D {
			return layout.Inset{Left: indent, Right: sp2}.Layout(gtx, w)
		})
		size := image.Pt(gtx.Constraints.Max.X, max(gtx.Dp(28), dims.Size.Y+gtx.Dp(sp2)))
		at(gtx, image.Pt(0, (size.Y-dims.Size.Y)/2), content)
		return D{Size: size}
	}
	if n.IsDir {
		mark := chevronDown
		if u.collapsed[n.Rel] {
			mark = chevronRight
		}
		return line(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return row.arrow.Layout(gtx, fixedWidth(16, func(gtx C) D {
						col := colMuted
						if row.arrow.Hovered() {
							col = colFg
						}
						return icon(10, mark(col))(gtx)
					}))
				}),
				layout.Rigid(u.label(fsBody, n.Name, colFg, boldFont)),
			)
		})
	}
	mark, markCol := smallDot, colMuted
	if r := u.results[n.Rel]; r != nil {
		mark, markCol = checkIcon, colPass
		if !r.Passed {
			mark, markCol = closeIcon, colFail
		}
	}
	name := n.Name
	if filtering {
		if d := parentDir(n.Rel); d != "" {
			name = d + "/" + n.Name
		}
	}
	return line(func(gtx C) D {
		return textRow(gtx,
			layout.Rigid(fixedWidth(16, icon(9, mark(markCol)))),
			layout.Rigid(fixedWidth(50, u.label(fsCaption, n.Method, methodColor(n.Method), font.Font{Typeface: codeFaces, Weight: font.Bold}))),
			layout.Flexed(1, func(gtx C) D {
				l := material.Label(u.th, fsBody, name)
				l.Color, l.MaxLines = colFg, 1
				return l.Layout(gtx)
			}),
			layout.Rigid(func(gtx C) D {
				note := u.tagNote(n.Rel)
				if note == "" {
					return D{}
				}
				gtx.Constraints.Min.X = 0
				gtx.Constraints.Max.X = gtx.Constraints.Max.X * 2 / 5 // the name keeps the rest
				return layout.Inset{Left: 6}.Layout(gtx, oneLine(u.th, fsSmall, note, colMuted))
			}),
		)
	})
}
