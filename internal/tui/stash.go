package tui

// What a collection keeps while another one is open: its tabs, unsaved edits and results.

import (
	"strings"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

type colState struct {
	docs       map[string]*doc
	pages      []string
	drafts     map[string]savedTab
	otherTabs  []savedTab
	collapsed  map[string]bool
	cur, sel   string
	treeTop    int
	results    map[string]*runner.Result
	logs       map[string]string
	settings   map[string]*settingsPane
	pane       *settingsPane
	live       map[string]*liveStream
	sessionWas string
	undos      map[string]*edits
}

// stash puts the open collection's state aside. Connections end; their logs stay.
func (m *Model) stash() {
	m.commit()
	m.saveSession()
	for _, l := range m.live {
		m.disconnect(l)
		l.conn, l.state = "", streamIdle
	}
	for _, r := range m.results {
		if len(r.Body) > 64<<10 {
			r.Body = strings.Clone(r.Body[:64<<10]) + "\n… (send again for the whole body)"
		}
	}
	if m.stashed == nil {
		m.stashed = map[string]*colState{}
	}
	m.stashed[m.col.Root] = &colState{
		docs: m.docs, pages: m.pages, drafts: m.drafts, otherTabs: m.otherTabs, collapsed: m.collapsed,
		cur: m.cur, sel: m.sel, treeTop: m.treeTop, results: m.results, logs: m.logs,
		settings: m.settings, pane: m.pane, live: m.live, sessionWas: m.sessionWas, undos: m.undos,
	}
}

// arrive runs once a collection is loaded: it brings back what was open in it.
func (m *Model) arrive() {
	m.pages, m.drafts, m.otherTabs, m.sessionWas, m.dragged = nil, map[string]savedTab{}, nil, "", nil
	m.ed.tableKey, m.comp = "", nil
	s := m.stashed[m.col.Root]
	if s == nil {
		m.undos = nil
		m.restoreSession() // first visit since brugo started
		return
	}
	delete(m.stashed, m.col.Root)
	m.cur = "" // the boxes hold what load() opened, not anything kept
	m.docs, m.pages, m.drafts, m.otherTabs, m.sessionWas = s.docs, s.pages, s.drafts, s.otherTabs, s.sessionWas
	m.collapsed, m.results, m.logs, m.live = s.collapsed, s.results, s.logs, s.live
	m.settings, m.pane, m.undos = s.settings, nil, s.undos
	// Files may have changed since: what has no edits is read again, what is gone is dropped.
	for rel, d := range m.docs {
		if m.node(rel) == nil {
			delete(m.docs, rel)
		} else if !d.dirty() {
			if disk, err := m.read(rel); err == nil {
				m.docs[rel] = disk
			}
		}
	}
	for rel := range m.settings {
		if !m.settingsDirty(rel) {
			delete(m.settings, rel)
		}
	}
	if m.node(s.cur) != nil {
		m.open(s.cur)
	} else {
		m.showDoc()
		m.showResult()
	}
	m.sel, m.treeTop = s.sel, s.treeTop
	if p := s.pane; p != nil && (p.rel == "" || m.node(p.rel) != nil) {
		m.showSettings(p.rel)
	}
}

func (m *Model) stashedDirty() int {
	n := 0
	for _, s := range m.stashed {
		for _, d := range s.docs {
			if d.dirty() {
				n++
			}
		}
		for _, l := range s.live {
			if l.dirty() {
				n++
			}
		}
		for _, p := range s.settings {
			if p.dirty() {
				n++
			}
		}
	}
	return n
}
