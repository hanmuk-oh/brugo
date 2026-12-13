package ui

import (
	"errors"
	"slices"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/collection"
)

// Workspaces are Bruno's: a folder with workspace.yml listing collections, and global
// environments beside it.

// defaultWorkspaces finds the Bruno app's own ones; tests replace it.
var defaultWorkspaces = collection.DefaultWorkspaces

// workspaces lists the ones brugo knows.
func (u *UI) workspaces() []string {
	var out []string
	for _, dir := range append(slices.Clone(u.cfg.Workspaces), defaultWorkspaces()...) {
		if collection.IsWorkspace(dir) && !slices.Contains(out, dir) {
			out = append(out, dir)
		}
	}
	return out
}

// useWorkspace makes dir the active workspace; "" returns to brugo's own list.
func (u *UI) useWorkspace(dir string) {
	if dir != "" && !slices.Contains(u.cfg.Workspaces, dir) {
		u.cfg.Workspaces = append(u.cfg.Workspaces, dir)
	}
	u.cfg.Workspace = dir
	u.openError, u.summary = "", ""
	u.relist()
	switch {
	case u.col == nil:
		u.openFirst()
	case slices.ContainsFunc(u.listed(), func(r *collRow) bool { return r.listed && r.root == u.col.Root }):
		u.loadGlobalEnvs()
	default:
		u.showNone()
		u.openFirst()
		if u.col == nil {
			u.relist()
		}
	}
	u.saveConfig()
}

func (u *UI) workspaceMenu() {
	mark := func(label, dir string) *menuItem {
		it := item(label, func() { u.useWorkspace(dir) })
		it.checked = dir == u.workspaceDir()
		return it
	}
	items := []*menuItem{mark("My Collections", "")}
	for _, dir := range u.workspaces() {
		items = append(items, mark(collection.WorkspaceName(dir), dir))
	}
	create := item("New Workspace…", u.newWorkspace)
	create.sep = true
	u.popupAtMouse(append(items, create,
		item("Open Workspace…", u.openWorkspace),
		item("All Workspaces…", u.showWorkspaces))...)
}

func (u *UI) newWorkspace() {
	name := newField("Name", "Workspace name", "")
	where := folderField("Create in", homeDir())
	f := &form{fields: []*formField{name, where}}
	f.note = func() string {
		if folder := collection.FolderName(name.value()); folder != "" {
			return "Creates a folder " + folder + " with workspace.yml and environments."
		}
		return ""
	}
	u.form("New Workspace", "", "Create", false, f, func() error {
		parent, err := existingDir(where.value())
		if err != nil {
			return err
		}
		dir, err := collection.CreateWorkspace(parent, name.value())
		if err != nil {
			return err
		}
		u.useWorkspace(dir)
		u.summary = "Created workspace " + dir
		return nil
	})
}

func (u *UI) openWorkspace() {
	where := folderField("Workspace folder", "")
	where.hint = "Folder with workspace.yml"
	f := &form{fields: []*formField{where}}
	u.form("Open Workspace", "", "Open", false, f, func() error {
		dir, err := existingDir(where.value())
		if err != nil {
			return err
		}
		if !collection.IsWorkspace(dir) {
			return errNotWorkspace
		}
		u.useWorkspace(dir)
		return nil
	})
}

var errNotWorkspace = errors.New("that folder has no workspace.yml")

type workspaceRow struct {
	dir, name    string
	open, forget widget.Clickable
}

// showWorkspaces is the home list of workspaces.
func (u *UI) showWorkspaces() {
	var rows []*workspaceRow
	for _, dir := range append([]string{""}, u.workspaces()...) {
		r := &workspaceRow{dir: dir, name: "My Collections"}
		if dir != "" {
			r.name = collection.WorkspaceName(dir)
		}
		rows = append(rows, r)
	}
	var create, open widget.Clickable
	list := widget.List{List: layout.List{Axis: layout.Vertical}}
	m := &modal{title: "Workspaces", width: 620}
	m.body = func(gtx C) D {
		if create.Clicked(gtx) {
			u.newWorkspace()
		}
		if open.Clicked(gtx) {
			u.openWorkspace()
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(300))
				gtx.Constraints.Min.Y = 0
				return material.List(u.th, &list).Layout(gtx, len(rows), func(gtx C, i int) D {
					if i >= len(rows) {
						return D{}
					}
					r := rows[i]
					if r.forget.Clicked(gtx) {
						u.cfg.Workspaces = slices.DeleteFunc(u.cfg.Workspaces, func(d string) bool { return d == r.dir })
						if u.cfg.Workspace == r.dir {
							u.useWorkspace("")
						}
						u.saveConfig()
						u.showWorkspaces()
					}
					if r.open.Clicked(gtx) {
						u.modal = nil
						u.useWorkspace(r.dir)
					}
					return u.workspaceLine(gtx, r)
				})
			}),
			layout.Rigid(vgap(12)),
			layout.Rigid(func(gtx C) D {
				return layout.Flex{}.Layout(gtx,
					layout.Rigid(u.button(&create, "New Workspace…", false, true)),
					layout.Rigid(gap(8)),
					layout.Rigid(u.button(&open, "Open Workspace…", false, true)),
				)
			}),
		)
	}
	u.modal = m
}

func (u *UI) workspaceLine(gtx C, r *workspaceRow) D {
	active := r.dir == u.workspaceDir()
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			return row(gtx, &r.open, active, 7, func(gtx C) D {
				sub := r.dir
				if sub == "" {
					sub = "The collections you opened in brugo"
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(u.label(fsBody, r.name, colFg, boldFont)),
					layout.Rigid(func(gtx C) D {
						l := material.Label(u.th, fsSmall, sub)
						l.Color, l.MaxLines = colMuted, 1
						return l.Layout(gtx)
					}),
				)
			})
		}),
		layout.Rigid(func(gtx C) D {
			// Only what brugo remembers can be forgotten; the files stay.
			if !slices.Contains(u.cfg.Workspaces, r.dir) {
				return D{}
			}
			return layout.Inset{Left: 8}.Layout(gtx, u.button(&r.forget, "Forget", false, true))
		}),
	)
}

// moreWays is the welcome screen's second row of choices.
func (u *UI) moreWays(gtx C) D {
	if u.mgr.importBtn.Clicked(gtx) {
		u.importCollection()
	}
	if u.mgr.cloneBtn.Clicked(gtx) {
		u.gitClone()
	}
	if u.mgr.moreBtn.Clicked(gtx) {
		u.showWorkspaces()
	}
	link := func(b *widget.Clickable, text string) layout.Widget {
		return func(gtx C) D {
			return b.Layout(gtx, func(gtx C) D {
				col := colMuted
				if b.Hovered() {
					col = colFg
				}
				return layout.UniformInset(6).Layout(gtx, u.label(fsBody, text, col, font.Font{}))
			})
		}
	}
	links := []layout.Widget{link(&u.mgr.importBtn, "Import…"), link(&u.mgr.cloneBtn, "Clone Git Repository…"), link(&u.mgr.moreBtn, "Workspaces…")}
	if narrow(gtx, 340) { // a link to a line
		var children []layout.FlexChild
		for _, l := range links {
			children = append(children, layout.Rigid(l))
		}
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx, children...)
	}
	return layout.Flex{}.Layout(gtx,
		layout.Rigid(links[0]), layout.Rigid(gap(10)), layout.Rigid(links[1]), layout.Rigid(gap(10)), layout.Rigid(links[2]))
}
