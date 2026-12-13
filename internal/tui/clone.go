package tui

// Cloning, and this part's palette entries.

import (
	tea "charm.land/bubbletea/v2"
)

// clone copies a request or a folder next to itself.
func (m *Model) clone(rel string) {
	if m.node(rel) == nil {
		return
	}
	m.commit()
	for r := range m.docs {
		if under(r, rel) && !m.save(r) {
			return
		}
	}
	out, err := m.eng.Call("clone", map[string]any{"path": rel})
	if err != nil {
		m.status = err.Error()
		return
	}
	m.reload()
	to := str(out["path"])
	delete(m.docs, to)
	m.pick(to)
	m.status = "Cloned"
}

func init() {
	register(func(m *Model) []command {
		var out []command
		add := func(title, keys string, do func() tea.Cmd) {
			out = append(out, command{title: title, detail: keys, do: do})
		}
		run := func(f func()) func() tea.Cmd { return func() tea.Cmd { f(); return nil } }
		if rel := m.sel; m.node(rel) != nil {
			add("Clone", "", run(func() { m.clone(rel) }))
		}
		if m.doc() == nil {
			return out
		}
		add("Generate Code…", "F10", m.showCode)
		add("Undo", "^Z", run(func() { m.undo(false) }))
		add("Redo", "Alt+Z", run(func() { m.undo(true) }))
		if _, _, ok := m.tableShape(); ok {
			add("Toggle Bulk Edit", "Alt+E", run(m.toggleBulk))
		}
		if m.fetchable() {
			for _, op := range [][2]string{{"Get", "oauthToken"}, {"Refresh", "oauthRefresh"}, {"Clear", "oauthClear"}, {"Cancel Sign-in for", "oauthCancel"}} {
				add("OAuth 2.0: "+op[0]+" Token", "", run(func() { m.token(op[1]) }))
			}
		}
		return out
	})
}
