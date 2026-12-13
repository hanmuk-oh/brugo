package tui

// Other collections and workspaces. One collection is open at a time; the list is the active
// workspace's, or brugo's own.

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/hanmuk-oh/brugo/internal/collection"
)

// defaultWorkspaces finds the Bruno app's own ones; tests replace it.
var defaultWorkspaces = collection.DefaultWorkspaces

// activeWorkspace is the one whose collections are listed, "" for brugo's own list.
func (m *Model) activeWorkspace() string {
	if m.cfg.Workspace != "" && collection.IsWorkspace(m.cfg.Workspace) {
		return m.cfg.Workspace
	}
	return ""
}

// recordRecent keeps brugo's own list of collections.
func (m *Model) recordRecent(root string) {
	if m.activeWorkspace() == "" && !slices.Contains(m.cfg.Collections, root) {
		m.cfg.Collections = append(m.cfg.Collections, root)
	}
}

// join lists a collection the user opened in the active workspace.
func (m *Model) join(root string) {
	ws := m.activeWorkspace()
	if ws == "" {
		m.recordRecent(root)
	} else if name, ok := collection.NameOf(root); ok {
		if err := collection.AddMember(ws, root, name); err != nil {
			m.status = "Couldn't add it to the workspace: " + err.Error()
		}
	}
	m.saveConfig()
}

func (m *Model) newHome() string {
	if ws := m.activeWorkspace(); ws != "" {
		return ws
	}
	return filepath.Dir(m.col.Root)
}

// switchTo opens the collection at or above dir; this one keeps its tabs and unsaved edits.
func (m *Model) switchTo(dir string) {
	root, f, ok := collection.FindRoot(expandHome(dir))
	switch {
	case !ok:
		m.status = "No collection at " + dir
		return
	case root == m.col.Root:
		m.screen = nil
		return
	case m.running != "":
		m.status = "Still sending; cancel it (Esc on the request) before switching"
		return
	}
	m.stash()
	m.load(root, f)
	m.join(root)
}

// ---------------------------------------------------------------- the list

type listRow struct {
	title, path string
	missing, on bool
}

// listScreen is the list of collections, or of workspaces.
type listScreen struct {
	m          *Model
	workspaces bool
	rows       []listRow
	p          picker
}

func (m *Model) openCollections() {
	s := &listScreen{m: m, p: picker{id: "colrow"}}
	s.reload()
	s.p.at = max(slices.IndexFunc(s.rows, func(r listRow) bool { return r.on }), 0)
	m.enterScreen(s)
}

func (m *Model) openWorkspaces() {
	s := &listScreen{m: m, workspaces: true, p: picker{id: "wsrow"}}
	s.reload()
	s.p.at = max(slices.IndexFunc(s.rows, func(r listRow) bool { return r.on }), 0)
	m.enterScreen(s)
}

func (s *listScreen) reload() {
	m := s.m
	s.rows = nil
	active := m.activeWorkspace()
	if s.workspaces {
		s.rows = []listRow{{title: "My Collections", on: active == ""}}
		var seen []string
		for _, dir := range append(slices.Clone(m.cfg.Workspaces), defaultWorkspaces()...) {
			if collection.IsWorkspace(dir) && !slices.Contains(seen, dir) {
				seen = append(seen, dir)
				s.rows = append(s.rows, listRow{title: collection.WorkspaceName(dir), path: dir, on: dir == active})
			}
		}
		return
	}
	roots := m.cfg.Collections
	if active != "" {
		members, err := collection.Members(active)
		if err != nil {
			m.status = "Couldn't read the workspace: " + err.Error()
		}
		roots = nil
		for _, x := range members {
			roots = append(roots, x.Dir)
		}
	}
	if !slices.Contains(roots, m.col.Root) {
		roots = append(slices.Clone(roots), m.col.Root)
	}
	for _, root := range roots {
		name, ok := collection.NameOf(root)
		if !ok {
			name = filepath.Base(root)
		}
		s.rows = append(s.rows, listRow{title: name, path: root, missing: !ok, on: root == m.col.Root})
	}
}

func (s *listScreen) choose(i int) tea.Cmd {
	if i < 0 || i >= len(s.rows) {
		return nil
	}
	r := s.rows[i]
	switch {
	case s.workspaces:
		s.m.useWorkspace(r.path)
	case r.missing:
		s.m.status = "No collection at " + r.path + " any more"
	default:
		s.m.switchTo(r.path)
	}
	return nil
}

// forget takes the row off the list; the files stay.
func (s *listScreen) forget() {
	m := s.m
	if s.p.at >= len(s.rows) {
		return
	}
	r := s.rows[s.p.at]
	if s.workspaces {
		if !slices.Contains(m.cfg.Workspaces, r.path) {
			m.status = "That one can't be removed"
			return
		}
		m.cfg.Workspaces = slices.DeleteFunc(m.cfg.Workspaces, func(d string) bool { return d == r.path })
		if m.cfg.Workspace == r.path {
			m.cfg.Workspace = ""
			m.loadGlobals()
		}
		m.saveConfig()
		s.reload()
		return
	}
	if r.on {
		m.status = "That is the collection that is open"
		return
	}
	m.confirm(clean("Remove \""+r.title+"\" from the list? Its files stay."), func() tea.Cmd {
		if ws := m.activeWorkspace(); ws != "" {
			if err := collection.RemoveMember(ws, r.path); err != nil {
				m.status = err.Error()
				return nil
			}
		} else {
			m.cfg.Collections = slices.DeleteFunc(m.cfg.Collections, func(d string) bool { return d == r.path })
		}
		m.saveConfig()
		s.reload()
		return nil
	})
}

func (m *Model) useWorkspace(dir string) {
	if dir != "" && !slices.Contains(m.cfg.Workspaces, dir) {
		m.cfg.Workspaces = append(m.cfg.Workspaces, dir)
	}
	m.cfg.Workspace = dir
	m.saveConfig()
	m.loadGlobals()
	m.screen = nil
	m.openCollections()
}

// openBrowser looks for a collection to open.
func (m *Model) openBrowser() {
	b := m.browse("Open a collection (● marks them)", filepath.Dir(m.col.Root), pickFolder, m.screen, m.switchTo)
	b.opening = true
}

func (m *Model) newCollection() {
	name := newColField("Name", "", "Collection name", pickNothing)
	where := newColField("Create in", m.newHome(), "Folder", pickFolder)
	f := &colForm{title: "New collection", fields: []*colField{name, where}}
	f.ok = func() error {
		parent, err := existingDir(where.value())
		if err != nil {
			return err
		}
		if name.value() == "" {
			return errors.New("enter a name")
		}
		out, err := m.eng.Call("newCollection", map[string]any{"parent": parent, "name": name.value()})
		if err != nil {
			return err
		}
		root := str(out["root"])
		if root == "" {
			return errors.New("the engine did not return the new collection's folder")
		}
		m.screen = nil
		m.switchTo(root)
		return nil
	}
	m.openForm(f)
}

func (m *Model) newWorkspace() {
	name := newColField("Name", "", "Workspace name", pickNothing)
	where := newColField("Create in", homeDir(), "Folder", pickFolder)
	f := &colForm{title: "New workspace", fields: []*colField{name, where}}
	f.ok = func() error {
		parent, err := existingDir(where.value())
		if err != nil {
			return err
		}
		dir, err := collection.CreateWorkspace(parent, name.value())
		if err != nil {
			return err
		}
		m.useWorkspace(dir)
		m.status = "Created workspace " + dir
		return nil
	}
	m.openForm(f)
}

func (m *Model) openWorkspaceFolder() {
	var b *dirBrowser
	b = m.browse("Open a workspace (a folder with workspace.yml)", homeDir(), pickFolder, m.screen, func(dir string) {
		if !collection.IsWorkspace(dir) {
			b.problem = "That folder has no workspace.yml"
			return
		}
		m.useWorkspace(dir)
	})
}

func (s *listScreen) buttons() [][]zbutton {
	m := s.m
	do := func(f func()) func() tea.Cmd { return func() tea.Cmd { f(); return nil } }
	closing := zbutton{"listclose", "Close Esc", do(m.closeScreen)}
	if s.workspaces {
		return [][]zbutton{{
			{"wsnew", "New (n)", do(m.newWorkspace)},
			{"wsopen", "Open folder (o)", do(m.openWorkspaceFolder)},
			{"listforget", "Forget Del", do(s.forget)},
			closing,
		}}
	}
	return [][]zbutton{{
		{"colopen", "Open (o)", do(m.openBrowser)},
		{"colnew", "New (n)", do(m.newCollection)},
		{"colimport", "Import (i)", do(m.importCollection)},
		{"colexport", "Export (e)", do(m.exportCollection)},
	}, {
		{"colws", "Workspaces (w)", do(m.openWorkspaces)},
		{"listforget", "Remove from list Del", do(s.forget)},
		closing,
	}, s.manageButtons()}
}

func (s *listScreen) view(w, h int) string {
	m := s.m
	title := " Workspaces"
	if !s.workspaces {
		title = " Collections · My Collections"
		if ws := m.activeWorkspace(); ws != "" {
			title = " Collections · " + clean(collection.WorkspaceName(ws))
		}
	}
	out := []string{accent.Render(cut(title, w-2))}
	for _, row := range s.buttons() {
		out = append(out, m.zoneButtons(row))
	}
	out = append(out, "")
	out = append(out, s.p.view(m, len(s.rows), w-2, max(h-2-len(out), 1), func(i int) string {
		r := s.rows[i]
		mark := "  "
		if r.on {
			mark = "✓ "
		}
		name := clean(r.title)
		if r.missing {
			name += " (missing)"
		}
		path := clean(r.path)
		if room := w - 36; len([]rune(path)) > room && room > 1 {
			path = "…" + string([]rune(path)[len([]rune(path))-room+1:])
		}
		return " " + mark + pad(name, 28) + " " + muted.Render(path)
	})...)
	return box(out, w, h, true)
}

func (s *listScreen) key(msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	ids := map[string]string{"o": "colopen", "n": "colnew", "i": "colimport", "e": "colexport", "w": "colws", "delete": "listforget",
		"r": "colrename", "c": "colclone", "D": "coldelete", "g": "colgit", "f": "colreveal"}
	if s.workspaces {
		ids = map[string]string{"o": "wsopen", "n": "wsnew", "delete": "listforget"}
	}
	switch {
	case k == "esc" || k == "q":
		s.m.closeScreen()
	case k == "enter":
		return s.choose(s.p.at)
	case ids[k] != "":
		for _, row := range s.buttons() {
			if i := slices.IndexFunc(row, func(b zbutton) bool { return b.id == ids[k] }); i >= 0 {
				return row[i].do()
			}
		}
	default:
		s.p.key(k, len(s.rows))
	}
	return nil
}

func (s *listScreen) click(msg tea.MouseClickMsg) tea.Cmd {
	for _, row := range s.buttons() {
		if cmd, ok := s.m.zoneClick(row, msg); ok {
			return cmd
		}
	}
	if i, ok := s.p.click(s.m, msg, len(s.rows)); ok {
		return s.choose(i)
	}
	return nil
}

func (s *listScreen) wheel(delta int)        { s.p.wheel(delta, len(s.rows)) }
func (s *listScreen) update(tea.Msg) tea.Cmd { return nil }

func init() {
	register(func(m *Model) []command {
		do := func(title, detail string, f func()) command {
			return command{title: title, detail: strings.TrimSpace(detail), do: func() tea.Cmd { f(); return nil }}
		}
		return []command{
			do("Collections…", "switch, open, create", m.openCollections),
			do("Open Collection…", "browse folders", m.openBrowser),
			do("New Collection…", "", m.newCollection),
			do("Workspaces…", "", m.openWorkspaces),
		}
	})
}
