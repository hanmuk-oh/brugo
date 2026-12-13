package tui

// Moving and reordering requests and folders, with the engine operation the desktop app uses.

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/hanmuk-oh/brugo/internal/collection"
)

func parentDir(rel string) string {
	if i := strings.LastIndexByte(rel, '/'); i >= 0 {
		return rel[:i]
	}
	return ""
}

// movedPath is rel after from became to.
func movedPath(rel, from, to string) string {
	if under(rel, from) {
		return to + strings.TrimPrefix(rel, from)
	}
	return rel
}

func movedKeys[V any](m map[string]V, from, to string) map[string]V {
	out := make(map[string]V, len(m))
	for k, v := range m {
		out[movedPath(k, from, to)] = v
	}
	return out
}

// moveItem puts rel into dir before `before` ("" = at the end). Unsaved edits, results and
// connections go with it.
func (m *Model) moveItem(rel, dir, before string) {
	switch {
	case m.node(rel) == nil || under(dir, rel) || before == rel:
		return
	case m.running != "" && under(m.running, rel):
		m.status = "Still sending; wait or cancel (Esc) before moving it"
		return
	case m.runState.running():
		m.status = "A run is in progress"
		return
	}
	m.commit()
	out, err := m.eng.Call("move", map[string]any{"path": rel, "dir": dir, "before": before})
	if err != nil {
		m.status = err.Error()
		return
	}
	to := str(out["path"])
	m.relocate(rel, to)
	m.reload()
	m.reread()
	for d := parentDir(to); d != ""; d = parentDir(d) {
		delete(m.collapsed, d)
	}
	m.sel = to
	m.showDoc()
	if m.pane != nil {
		m.showSettings(to)
		if n := m.node(to); n != nil && !n.IsDir {
			m.pane = nil
		}
	}
	m.status = "Moved"
}

// relocate renames everything that is kept by path.
func (m *Model) relocate(from, to string) {
	if from == to {
		return
	}
	m.moveHistory(from, to)
	m.renamePages(from, to)
	m.docs = movedKeys(m.docs, from, to)
	m.results = movedKeys(m.results, from, to)
	m.logs = movedKeys(m.logs, from, to)
	m.collapsed = movedKeys(m.collapsed, from, to)
	m.live = movedKeys(m.live, from, to)
	for rel, l := range m.live {
		l.rel = rel
	}
	m.settings = movedKeys(m.settings, from, to)
	for rel, s := range m.settings {
		s.rel = rel
	}
	undos := map[string]*edits{}
	for k, h := range m.undos { // keyed "path|editor"
		rel, rest, _ := strings.Cut(k, "|")
		undos[movedPath(rel, from, to)+"|"+rest] = h
	}
	m.undos = undos
	m.cur, m.sel = movedPath(m.cur, from, to), movedPath(m.sel, from, to)
}

// reread takes the new numbering from disk, so that saving later doesn't write the old one.
func (m *Model) reread() {
	for rel, d := range m.docs {
		disk, err := m.read(rel)
		switch {
		case err != nil:
		case !d.dirty():
			disk.bodies, disk.auths = d.bodies, d.auths
			m.docs[rel] = disk
		default:
			d.disk = disk.f // the move rewrote the file; that is no outside change
			if disk.item["seq"] != nil {
				d.item["seq"] = disk.item["seq"]
			}
		}
	}
}

// siblings are the items next to rel that are numbered with it: folders, or requests.
func (m *Model) siblings(rel string) (list []string, at int) {
	n := m.node(rel)
	if n == nil {
		return nil, -1
	}
	for _, x := range m.col.Nodes {
		if x.IsDir == n.IsDir && parentDir(x.Rel) == parentDir(rel) {
			list = append(list, x.Rel)
		}
	}
	return list, slices.Index(list, rel)
}

// moveStep swaps rel with the sibling above (-1) or below (1).
func (m *Model) moveStep(rel string, by int) {
	list, at := m.siblings(rel)
	to := at + by
	if at < 0 || to < 0 || to >= len(list) {
		return
	}
	before := ""
	if by < 0 {
		before = list[to]
	} else if to+1 < len(list) {
		before = list[to+1]
	}
	m.moveItem(rel, parentDir(rel), before)
}

// moveIn puts rel at the end of the folder just above it.
func (m *Model) moveIn(rel string) {
	into := ""
	for _, n := range m.col.Nodes {
		if n.Rel == rel {
			break
		}
		if n.IsDir && parentDir(n.Rel) == parentDir(rel) {
			into = n.Rel
		}
	}
	if m.node(rel).IsDir {
		if list, at := m.siblings(rel); at > 0 {
			into = list[at-1]
		} else {
			into = ""
		}
	}
	if into == "" {
		m.status = "No folder above to move into"
		return
	}
	m.moveItem(rel, into, "")
}

// moveOut puts rel right after the folder it is in.
func (m *Model) moveOut(rel string) {
	if dir, before, ok := m.moveArgs(rel, parentDir(rel), 1); ok {
		m.moveItem(rel, dir, before)
	}
}

// moveArgs turns a drop into the engine's move operation, as the desktop app does. where is
// -1 before target, 0 into it (folders), 1 after it; target "" is the collection.
func (m *Model) moveArgs(rel, target string, where int) (dir, before string, ok bool) {
	if target == "" {
		return "", "", where == 0 && m.node(rel) != nil
	}
	t := m.node(target)
	if t == nil || m.node(rel) == nil || rel == target || under(target, rel) {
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
	for _, n := range m.col.Nodes {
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

func (m *Model) moveKey(k string) bool {
	rel := m.sel
	if m.node(rel) == nil || m.filter.Active() { // a filtered list shows no order to change
		return false
	}
	switch k {
	case "shift+up", "K":
		m.moveStep(rel, -1)
	case "shift+down", "J":
		m.moveStep(rel, 1)
	case "shift+right", "L":
		m.moveIn(rel)
	case "shift+left", "H":
		m.moveOut(rel)
	default:
		return false
	}
	return true
}

// moveDrop picks any folder to move rel into.
func (m *Model) moveDrop(rel string) {
	dirs, names := []string{""}, []string{"(collection root)"}
	for _, n := range m.col.Nodes {
		if n.IsDir && !under(n.Rel, rel) {
			dirs, names = append(dirs, n.Rel), append(names, clean(n.Rel))
		}
	}
	m.openDrop("colname", names, slices.Index(dirs, parentDir(rel)), func(i int) {
		if dirs[i] != parentDir(rel) {
			m.moveItem(rel, dirs[i], "")
		}
	})
}

func (m *Model) moveItems(rel string) []menuItem {
	if rel == "" {
		return nil
	}
	return []menuItem{{"Move to folder…", func() tea.Cmd { m.moveDrop(rel); return nil }}}
}

// ---------------------------------------------------------------- dragging

// The tree's first row on screen: under the header, the border and the collection's name.
const treeFirstRow = 3 // without the line of filters

type treeDrag struct {
	rel    string
	y      int // where it was pressed
	active bool
	ok     bool // target is somewhere it can be dropped
	target string
	where  int
}

func (m *Model) dragTree(msg tea.Mouse) {
	d := m.dragged
	if !d.active && msg.Y == d.y {
		return
	}
	d.active = true
	l, rows := m.layout(), m.treeRows()
	first := treeFirstRow + m.filterLines()
	vis := m.visible()
	// At either end the tree scrolls along.
	if msg.Y <= first && m.treeTop > 0 {
		m.treeTop--
	} else if msg.Y >= first+rows-1 && m.treeTop+rows < len(vis) {
		m.treeTop++
	}
	d.ok = false
	if msg.X >= l.treeW || msg.Y < first-1 || msg.Y >= first+rows {
		return
	}
	d.target, d.where = "", 0
	if i := m.treeTop + msg.Y - first; msg.Y >= first && i < len(vis) {
		n := vis[i]
		d.target, d.where = n.Rel, dropSide(n, msg.X, msg.Y > d.y)
	}
	_, _, d.ok = m.moveArgs(d.rel, d.target, d.where)
}

// dropSide is where on a row a drop lands. A row is one line high, so a folder's name takes
// things in, and its arrow, like any request, takes them beside it: after when dragging down.
func dropSide(n collection.Node, x int, down bool) int {
	switch {
	case n.IsDir && x > 2*n.Depth+2:
		return 0
	case down:
		return 1
	}
	return -1
}

func (m *Model) dropTree(msg tea.Mouse) {
	d := m.dragged
	if d.active {
		m.dragTree(msg)
	}
	m.dragged = nil
	if !d.active || !d.ok {
		return
	}
	if dir, before, ok := m.moveArgs(d.rel, d.target, d.where); ok {
		m.moveItem(d.rel, dir, before)
	}
}

// dropMark is the drop indicator of a row ("" = the collection's name).
func (m *Model) dropMark(rel string) string {
	d := m.dragged
	if d == nil || !d.active || !d.ok || d.target != rel {
		return ""
	}
	s := " → into"
	switch d.where {
	case -1:
		s = " ▲"
	case 1:
		s = " ▼"
	}
	return accent.Render(s)
}
