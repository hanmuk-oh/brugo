package ui

import (
	"image"
	"os"
	"path/filepath"
	"slices"
	"time"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/collection"
	"github.com/hanmuk-oh/brugo/internal/runner"
)

// Several collections are listed at the top of the sidebar: those of the active workspace, or
// brugo's own list when there is none. One is shown at a time; the others keep their state.

type manager struct {
	states  map[string]*colState // collections that were shown and left, by root
	rows    map[string]*collRow
	entries []*collRow
	read    time.Time // when entries were read from disk
	list    widget.List

	workspaceBtn, addBtn         widget.Clickable
	importBtn, cloneBtn, moreBtn widget.Clickable // welcome screen
	form                         *form            // the last one opened
	clone                        *cloneJob
	jobs                         int // conversions and clones in flight
}

// colState is what a collection looks like when you come back to it. Runtime variables are not
// part of it: the engine starts each collection with none.
type colState struct {
	collapsed    map[string]bool
	selected     string
	filter       string
	picked       collection.Filter
	tree         widget.List
	pages        []*page
	restore      map[string]sessionPage
	results      map[string]*runner.Result
	summary, log string
	tab          Tab
}

type collRow struct {
	root, name      string
	listed, missing bool
	click, more     widget.Clickable
}

// leave runs before another collection replaces the current one.
func (u *UI) leave(next string) {
	if u.col == nil || u.col.Root == next {
		return
	}
	u.stash()
}

// stash puts the current collection's state aside.
func (u *UI) stash() {
	// Writes still queued must reach this collection, not the next one.
	u.waitOps()
	if u.mgr.states == nil {
		u.mgr.states = map[string]*colState{}
	}
	u.mgr.states[u.col.Root] = &colState{
		collapsed: u.collapsed, selected: u.selected, filter: u.filter.Text(), picked: u.picked, tree: u.tree,
		pages: u.pages, restore: u.restore, results: u.results, summary: u.summary, log: u.log, tab: u.tab,
	}
}

// arrive runs once a collection is open: it brings back its state and lists it.
func (u *UI) arrive() {
	root := u.col.Root
	u.tree = widget.List{List: layout.List{Axis: layout.Vertical}}
	if s := u.mgr.states[root]; s != nil {
		delete(u.mgr.states, root)
		u.collapsed, u.selected, u.tree, u.pages = s.collapsed, s.selected, s.tree, s.pages
		u.results, u.summary, u.log, u.tab, u.restore = s.results, s.summary, s.log, s.tab, s.restore
		u.filter.SetText(s.filter)
		u.picked = s.picked
		u.refresh("")
		u.prunePages()
		u.checkDisk()
	} else {
		u.restoreSession() // first visit since brugo started
	}
	if u.workspaceDir() == "" && !slices.Contains(u.cfg.Collections, root) {
		u.cfg.Collections = append(u.cfg.Collections, root)
	}
	u.relist()
}

// showNone closes the view without opening another collection.
func (u *UI) showNone() {
	if u.col == nil {
		return
	}
	u.stash()
	u.closeView()
}

// closeView drops the current collection from the window.
func (u *UI) closeView() {
	if u.run != nil {
		u.run.Cancel()
		u.run = nil
	}
	u.gen++
	u.col, u.pages, u.selected, u.results, u.vars = nil, nil, "", map[string]*runner.Result{}, nil
	u.summary, u.log, u.openError = "", "", ""
	u.pending, u.popup, u.drag = 0, nil, nil
	clear(u.spans)
	u.filter.SetText("")
	u.picked.Clear()
	u.relist()
}

// workspaceDir is the active workspace, "" when brugo's own list is shown.
func (u *UI) workspaceDir() string {
	if u.cfg.Workspace != "" && collection.IsWorkspace(u.cfg.Workspace) {
		return u.cfg.Workspace
	}
	return ""
}

// join lists a collection the user opened in the active workspace.
func (u *UI) join(root string) {
	ws := u.workspaceDir()
	if ws == "" {
		if !slices.Contains(u.cfg.Collections, root) {
			u.cfg.Collections = append(u.cfg.Collections, root)
			u.saveConfig()
		}
	} else if name, ok := collection.NameOf(root); ok {
		if err := collection.AddMember(ws, root, name); err != nil {
			u.summary = "Couldn't add it to the workspace: " + err.Error()
		}
	}
	u.relist()
}

// relist makes the next frame re-read the list.
func (u *UI) relist() { u.mgr.read = time.Time{} }

// listed returns the sidebar's collections, re-read from disk now and then.
func (u *UI) listed() []*collRow {
	if time.Since(u.mgr.read) < 2*time.Second {
		return u.mgr.entries
	}
	u.mgr.read = time.Now()
	var roots []string
	if ws := u.workspaceDir(); ws != "" {
		members, err := collection.Members(ws)
		if err != nil {
			u.summary = "Couldn't read the workspace: " + err.Error()
		}
		for _, m := range members {
			roots = append(roots, m.Dir)
		}
	} else {
		roots = u.cfg.Collections
	}
	if u.mgr.rows == nil {
		u.mgr.rows = map[string]*collRow{}
	}
	var out []*collRow
	add := func(root string, listed bool) {
		r := u.mgr.rows[root]
		if r == nil {
			r = &collRow{root: root}
			u.mgr.rows[root] = r
		}
		name, ok := collection.NameOf(root)
		if !ok {
			name = filepath.Base(root)
		}
		r.name, r.missing, r.listed = name, !ok, listed
		out = append(out, r)
	}
	for _, root := range roots {
		add(root, true)
	}
	if u.col != nil && !slices.ContainsFunc(out, func(r *collRow) bool { return r.root == u.col.Root }) {
		add(u.col.Root, false)
	}
	u.mgr.entries = out
	return out
}

// switchTo shows a listed collection.
func (u *UI) switchTo(root string) {
	if u.col != nil && u.col.Root == root {
		return
	}
	if _, ok := collection.NameOf(root); !ok {
		u.summary = "No collection at " + root + " any more"
		u.openError = u.summary
		return
	}
	u.Open(root)
}

// unsavedIn counts the unsaved tabs of a collection, shown or not.
func (u *UI) unsavedIn(root string) int {
	if u.col != nil && u.col.Root == root {
		return u.unsaved()
	}
	n := 0
	if s := u.mgr.states[root]; s != nil {
		for _, p := range s.pages {
			if p.draft != nil {
				p.draft.refreshDirty()
				if p.draft.dirty {
					n++
				}
			}
		}
	}
	return n
}

// forget takes root off the list being shown and closes it if it is open. A deleted one also
// leaves brugo's own list and settings.
func (u *UI) forget(root string, deleted bool) {
	ws := u.workspaceDir()
	if ws != "" {
		if err := collection.RemoveMember(ws, root); err != nil {
			u.summary = "Couldn't remove it from the workspace: " + err.Error()
			return
		}
	}
	if ws == "" || deleted {
		u.cfg.Collections = slices.DeleteFunc(u.cfg.Collections, func(r string) bool { return r == root })
	}
	if deleted {
		delete(u.cfg.Envs, root)
		u.eraseHistory(root, "")
	}
	if u.cfg.Last == root {
		u.cfg.Last = ""
	}
	current := u.col != nil && u.col.Root == root
	if current {
		u.waitOps()
		u.closeView()
	}
	delete(u.mgr.states, root)
	delete(u.mgr.rows, root)
	u.relist()
	if current {
		u.openFirst()
	}
	u.saveConfig()
}

// openFirst shows the first listed collection that exists, else nothing.
func (u *UI) openFirst() {
	for _, r := range u.listed() {
		if !r.missing {
			u.switchTo(r.root)
			return
		}
	}
}

// manage runs every frame: jobs whose dialog was dismissed are stopped.
func (u *UI) manage() {
	if j := u.mgr.clone; j != nil && u.modal != j.modal {
		j.cancel()
		u.mgr.clone = nil
		u.summary = "Clone cancelled"
	}
}

// ---------------------------------------------------------------- drawing

func (u *UI) collectionMenu(r *collRow) {
	var items []*menuItem
	if !r.missing {
		items = append(items,
			item("Rename…", func() { u.renameCollection(r.root) }),
			item("Clone…", func() { u.cloneCollection(r.root) }),
			item("Export / Share…", func() { u.exportCollection(r.root) }),
			item(revealLabel(), func() { u.reveal(r.root) }),
		)
		if u.col != nil && u.col.Root == r.root {
			items = append([]*menuItem{item("Settings", func() { u.selected = collectionSel })}, items...)
		}
	}
	if !r.listed {
		add := item("Add to Workspace", func() { u.join(r.root) })
		add.sep = len(items) > 0
		items = append(items, add)
	}
	label := "Remove from List"
	if u.workspaceDir() != "" {
		label = "Remove from Workspace"
	}
	remove := item(label, func() { u.removeCollection(r.root) })
	remove.sep = len(items) > 0
	items = append(items, remove)
	if !r.missing {
		del := item("Delete…", func() { u.deleteCollection(r.root) })
		del.danger = true
		items = append(items, del)
	}
	u.popupAtMouse(items...)
}

func (u *UI) addMenu() {
	clone := item("Clone Git Repository…", u.gitClone)
	clone.sep = true
	u.popupAtMouse(
		item("Open Collection…", func() { u.browse(pickOpen) }),
		item("New Collection…", func() { u.browse(pickNew) }),
		item("Import Collection…", u.importCollection),
		clone,
	)
}

// collectionList is the top of the sidebar: the workspace switcher and its collections.
func (u *UI) collectionList(gtx C) D {
	if u.mgr.workspaceBtn.Clicked(gtx) {
		u.workspaceMenu()
	}
	if u.mgr.addBtn.Clicked(gtx) {
		u.addMenu()
	}
	rows := u.listed()
	for _, r := range rows {
		if r.more.Clicked(gtx) {
			u.collectionMenu(r)
		}
		if r.click.Clicked(gtx) {
			u.switchTo(r.root)
			gtx.Execute(op.InvalidateCmd{})
		}
		for {
			ev, ok := gtx.Event(pointer.Filter{Target: r, Kinds: pointer.Press})
			if !ok {
				break
			}
			if e, ok := ev.(pointer.Event); ok && e.Buttons.Contain(pointer.ButtonSecondary) {
				u.collectionMenu(r)
			}
		}
	}

	ws := "My Collections"
	if dir := u.workspaceDir(); dir != "" {
		ws = collection.WorkspaceName(dir)
	}
	dims := layout.Inset{Top: 8, Left: 8, Right: 8, Bottom: 6}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D {
						return row(gtx, &u.mgr.workspaceBtn, false, 5, func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, func(gtx C) D {
									l := material.Label(u.th, fsBody, ws)
									l.Color, l.Font, l.MaxLines = colFg, boldFont, 1
									return l.Layout(gtx)
								}),
								layout.Rigid(icon(10, chevronDown(colMuted))),
							)
						})
					}),
					layout.Rigid(gap(6)),
					layout.Rigid(u.iconButton(&u.mgr.addBtn, plusIcon)),
				)
			}),
			layout.Rigid(vgap(4)),
			layout.Rigid(func(gtx C) D {
				if len(rows) == 0 {
					return layout.UniformInset(8).Layout(gtx, u.para(fsBody, "No collections here yet", colMuted, font.Font{}))
				}
				// A handful of rows, then it scrolls so the tree keeps its room.
				gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(150))
				gtx.Constraints.Min.Y = 0
				u.mgr.list.Axis = layout.Vertical
				return material.List(u.th, &u.mgr.list).Layout(gtx, len(rows), func(gtx C, i int) D {
					return u.collectionRow(gtx, rows[i])
				})
			}),
		)
	})
	size := image.Pt(dims.Size.X, gtx.Dp(1))
	off := op.Offset(image.Pt(0, dims.Size.Y)).Push(gtx.Ops)
	hline(layout.Context{Ops: gtx.Ops, Metric: gtx.Metric, Constraints: layout.Exact(size)})
	off.Pop()
	dims.Size.Y += size.Y
	return dims
}

func (u *UI) collectionRow(gtx C, r *collRow) D {
	current := u.col != nil && u.col.Root == r.root
	m := op.Record(gtx.Ops)
	dims := row(gtx, &r.click, current, 5, func(gtx C) D {
		tint := colMuted
		if current {
			tint = colAccent
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(icon(15, folderIcon(tint))),
			layout.Rigid(gap(8)),
			layout.Flexed(1, func(gtx C) D {
				l := material.Label(u.th, fsBody, r.name)
				l.Color, l.MaxLines = colFg, 1
				if r.missing {
					l.Color, l.Text = colMuted, r.name+"  (missing)"
				} else if current {
					l.Font = boldFont
				}
				return l.Layout(gtx)
			}),
			layout.Rigid(func(gtx C) D {
				if u.unsavedIn(r.root) == 0 {
					return D{}
				}
				return layout.Inset{Left: 6}.Layout(gtx, u.dot(colAccent))
			}),
			layout.Rigid(gap(22)), // the ⋯ button sits here
		)
	})
	call := m.Stop()

	area := clip.Rect{Max: dims.Size}.Push(gtx.Ops)
	call.Add(gtx.Ops)
	pass := pointer.PassOp{}.Push(gtx.Ops)
	event.Op(gtx.Ops, r)
	pass.Pop()
	area.Pop()

	// Drawn after the row, so its clicks don't select the collection.
	w := gtx.Dp(28)
	off := op.Offset(image.Pt(dims.Size.X-w, 0)).Push(gtx.Ops)
	bg := gtx
	bg.Constraints = layout.Exact(image.Pt(w, dims.Size.Y))
	r.more.Layout(bg, func(gtx C) D {
		col := colMuted
		if r.more.Hovered() {
			col = colFg
		}
		if current || r.click.Hovered() || r.more.Hovered() {
			layout.Center.Layout(gtx, icon(iconSz, moreIcon(col)))
		}
		return D{Size: gtx.Constraints.Min}
	})
	off.Pop()
	return dims
}

// welcome is the screen with no collection open; listed ones stay reachable beside it.
func (u *UI) welcome(gtx C) D {
	if len(u.listed()) == 0 && u.workspaceDir() == "" {
		return u.openScreen(gtx)
	}
	return u.side.layout(gtx, false, func(gtx C) D {
		size := gtx.Constraints.Max
		fill(gtx, colPanel)
		gtx.Constraints.Min.Y = 0
		u.collectionList(gtx)
		return D{Size: size}
	}, u.openScreen)
}

// homeDir is where new things go when there's nowhere better.
func homeDir() string {
	h, _ := os.UserHomeDir()
	return h
}
