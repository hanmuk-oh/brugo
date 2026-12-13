package ui

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
)

// Gio can't ask before a window closes, so open tabs and unsaved edits are written to brugo's
// config folder on exit and brought back the next time the collection is opened.

type session struct {
	Selected string        `json:"selected,omitempty"`
	Tabs     []sessionPage `json:"tabs,omitempty"`
}

type sessionPage struct {
	Key   string         `json:"key"`
	Draft map[string]any `json:"draft,omitempty"` // only when there were unsaved edits
	Hash  string         `json:"hash,omitempty"`  // of the file the edits started from
}

const sessionFile = "session.json"

func (u *UI) readSessions() map[string]session {
	all := map[string]session{}
	if path := u.cfg.File(sessionFile); path != "" {
		if b, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(b, &all)
		}
	}
	return all
}

// SaveSession records the tabs of every collection shown; call it before the window goes away.
func (u *UI) SaveSession() {
	u.flushHistory()
	if u.cfg.File(sessionFile) == "" {
		return
	}
	all := u.readSessions()
	for root, s := range u.mgr.states {
		all[root] = sessionOf(s.selected, s.pages, s.restore)
	}
	if u.col != nil {
		all[u.col.Root] = sessionOf(u.selected, u.pages, u.restore)
	}
	b, err := json.Marshal(all)
	if err == nil {
		err = u.cfg.WriteFile(sessionFile, b)
	}
	if err != nil {
		log.Println("save tabs:", err)
	}
}

func sessionOf(selected string, pages []*page, restore map[string]sessionPage) session {
	s := session{Selected: selected}
	for _, p := range pages {
		sp := sessionPage{Key: p.key}
		if p.draft != nil {
			if p.draft.refreshDirty(); p.draft.dirty {
				sp.Draft, sp.Hash = p.draft.applyCopy(), p.draft.diskHash
			}
		} else if old, ok := restore[p.key]; ok {
			sp = old // never got as far as being loaded again
		}
		s.Tabs = append(s.Tabs, sp)
	}
	return s
}

// restoreSession reopens the tabs recorded for the collection just opened.
func (u *UI) restoreSession() {
	u.restore = map[string]sessionPage{}
	s := u.readSessions()[u.col.Root]
	unsaved := 0
	for _, sp := range s.Tabs {
		if sp.Key != collectionSel && u.node(sp.Key) == nil {
			continue
		}
		p := &page{key: sp.Key}
		p.list.Axis = 1 // vertical
		u.pages = append(u.pages, p)
		if sp.Draft != nil {
			u.restore[sp.Key] = sp
			unsaved++
		}
	}
	if s.Selected == collectionSel || u.node(s.Selected) != nil {
		u.selected = s.Selected
	}
	for _, p := range u.pages {
		u.load(p)
	}
	if unsaved > 0 {
		u.summary = fmt.Sprintf("Restored unsaved changes in %d tab(s)", unsaved)
	}
}

// restoreDraft puts recorded edits on top of the freshly loaded file.
func (u *UI) restoreDraft(p *page, config map[string]any) {
	sp, ok := u.restore[p.key]
	if !ok {
		return
	}
	delete(u.restore, p.key)
	onDisk := p.draft
	d := newDraft(onDisk.kind, p.key, sp.Draft, config)
	d.saved, d.diskHash = onDisk.saved, onDisk.diskHash
	d.diskChanged = sp.Hash != "" && sp.Hash != onDisk.diskHash
	d.refreshDirty()
	p.draft = d
}
