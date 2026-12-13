package tui

// The collection's files are looked at every few seconds, so what an editor, git or the
// desktop app changes shows up. Unsaved edits are never replaced; saving over a file that
// changed asks first.

import (
	"hash/fnv"
	"io"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

const (
	watchEvery = 2 * time.Second
	watchFiles = 5000 // a bigger tree is only reread with ^L
)

type filesMsg struct{ root, sig string }

// filesSignature changes when a file of the collection is added, removed or written.
func filesSignature(root string) string {
	h := fnv.New64a()
	n := 0
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if name := d.Name(); path != root && (name == "node_modules" || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if n++; n > watchFiles {
			return filepath.SkipAll
		}
		if st, err := d.Info(); err == nil {
			_, _ = io.WriteString(h, path+"|"+strconv.FormatInt(st.ModTime().UnixNano(), 10)+"|"+strconv.FormatInt(st.Size(), 10)+"\n")
		}
		return nil
	})
	return strconv.FormatUint(h.Sum64(), 16)
}

// watch looks at the files again in a while, off the UI goroutine.
func (m *Model) watch() tea.Cmd {
	root := m.col.Root
	return tea.Tick(watchEvery, func(time.Time) tea.Msg { return filesMsg{root, filesSignature(root)} })
}

func (m *Model) looked(msg filesMsg) {
	switch {
	case msg.root != m.col.Root: // another collection was opened meanwhile
		m.seen = ""
	case m.seen == "":
		m.seen = msg.sig
	case msg.sig != m.seen && m.modal == nil && m.pal == nil && m.drop == nil && m.filtering == nil && m.screen == nil && m.dragged == nil:
		m.seen = msg.sig
		m.diskChanged()
	}
}

// diskChanged takes in what was changed outside, without moving anything that wasn't.
func (m *Model) diskChanged() {
	m.commit()
	m.reload()
	for rel, d := range m.docs {
		if rel != m.cur && !d.dirty() {
			delete(m.docs, rel)
		}
	}
	if d := m.doc(); d != nil {
		now, err := m.read(m.cur)
		switch {
		case err != nil:
			m.status = clean(filepath.Base(m.cur)) + " changed on disk and can't be read: " + clean(err.Error())
		case now.f == d.disk:
		case d.dirty():
			m.status = clean(filepath.Base(m.cur)) + " changed on disk; saving asks first"
		default:
			m.docs[m.cur] = now
			m.showDoc()
			m.status = "Reloaded " + clean(filepath.Base(m.cur)) + ": changed on disk"
		}
	}
	if s := m.pane; s != nil && !s.dirty() && m.focus == focusTree {
		m.reshowSettings(s)
	}
}

// written records that rel now holds what d does.
func (m *Model) written(rel string, d *doc) {
	d.kept = false
	delete(m.drafts, rel)
	d.disk = d.f
	if again, err := m.read(rel); err == nil {
		d.disk = again.f
	}
}

// applyDraft puts the unsaved edits of the last session onto a freshly read request.
func (m *Model) applyDraft(rel string, d *doc) bool {
	t, ok := m.drafts[rel]
	if !ok || t.Draft == nil {
		return false
	}
	d.item, d.f = t.Draft, loadFields(t.Draft)
	d.synced = d.f
	// The draft may hold what isn't shown here, so it counts until saved or discarded.
	d.kept = true
	return true
}
