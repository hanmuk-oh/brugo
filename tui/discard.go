package tui

// Going back to what is saved on disk.

import tea "charm.land/bubbletea/v2"

// discardable reports whether there is something unsaved where the cursor is.
func (m *Model) discardable() bool {
	if m.pane != nil {
		return m.pane.dirty()
	}
	d := m.doc()
	return d != nil && d.dirty()
}

// askDiscard drops the unsaved changes of the request or settings on screen, after a yes.
func (m *Model) askDiscard() {
	if m.pane == nil {
		m.commit()
	}
	if !m.discardable() {
		m.status = "Nothing to discard"
		return
	}
	if s := m.pane; s != nil {
		rel := s.rel
		m.confirm("Discard the changes to these settings?", func() tea.Cmd {
			delete(m.settings, rel)
			m.pane = nil
			m.showSettings(rel)
			return nil
		})
		return
	}
	rel := m.cur
	m.confirm("Discard the changes to this request?", func() tea.Cmd {
		delete(m.docs, rel)
		delete(m.drafts, rel)
		m.open(rel)
		return nil
	})
}

func init() {
	register(func(m *Model) []command {
		if !m.discardable() {
			return nil
		}
		return []command{{title: "Discard Changes", do: func() tea.Cmd { m.askDiscard(); return nil }}}
	})
}
