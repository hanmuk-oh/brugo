package tui

// The tabs of the opened requests, and the session file they share with the desktop app.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

func (m *Model) isRequest(rel string) bool {
	n := m.node(rel)
	return n != nil && !n.IsDir
}

// shownPages are the kept tabs, and the request being looked at. That one stays only if it
// is kept: walking through the tree leaves no trail of tabs.
func (m *Model) shownPages() []string {
	out := slices.DeleteFunc(slices.Clone(m.pages), func(r string) bool { return !m.isRequest(r) })
	if m.isRequest(m.cur) && !slices.Contains(out, m.cur) {
		out = append(out, m.cur)
	}
	return out
}

func (m *Model) pin(rel string) {
	if m.isRequest(rel) && !slices.Contains(m.pages, rel) {
		m.pages = append(m.pages, rel)
	}
}

// keepPage holds on to the request being left if there is something in it.
func (m *Model) keepPage() {
	if d := m.doc(); d != nil && (d.dirty() || m.results[m.cur] != nil) {
		m.pin(m.cur)
	}
}

func (m *Model) selectPage(rel string) {
	m.open(rel)
	m.pin(rel)
	for d := parentDir(rel); d != ""; d = parentDir(d) {
		delete(m.collapsed, d)
	}
}

func (m *Model) stepPage(by int) {
	list := m.shownPages()
	if n := len(list); n > 0 {
		i := max(slices.Index(list, m.cur), 0)
		m.selectPage(list[(i+by+n)%n])
	}
}

func (m *Model) unsavedPage(rel string) bool {
	m.commit()
	d, l := m.docs[rel], m.live[rel]
	return (d != nil && d.dirty()) || (l != nil && l.dirty())
}

// closePage closes a tab, asking first if work would be lost.
func (m *Model) closePage(rel string) {
	if !slices.Contains(m.shownPages(), rel) {
		return
	}
	if m.unsavedPage(rel) {
		m.confirm(clean("Close \""+m.node(rel).Name+"\" without saving?"), func() tea.Cmd { m.dropPage(rel); return nil })
		return
	}
	m.dropPage(rel)
}

func (m *Model) dropPage(rel string) {
	at := slices.Index(m.shownPages(), rel)
	m.pages = slices.DeleteFunc(m.pages, func(r string) bool { return r == rel })
	delete(m.drafts, rel)
	m.dropStreams(rel)
	current := m.cur == rel
	if current {
		m.cur = ""
	}
	delete(m.docs, rel)
	if !current {
		return
	}
	if list := m.shownPages(); len(list) > 0 {
		m.selectPage(list[min(at, len(list)-1)])
		return
	}
	m.sel = ""
	m.showDoc()
	m.showResult()
}

func (m *Model) closeOtherPages() {
	m.closePages(slices.DeleteFunc(m.shownPages(), func(r string) bool { return r == m.cur }))
}

// closePages closes several tabs, asking once if work would be lost.
func (m *Model) closePages(others []string) {
	do := func() tea.Cmd {
		for _, r := range others {
			m.dropPage(r)
		}
		return nil
	}
	n := 0
	for _, r := range others {
		if m.unsavedPage(r) {
			n++
		}
	}
	if n > 0 {
		m.confirm("Close "+strconv.Itoa(n)+" tab(s) with unsaved changes without saving?", do)
		return
	}
	do()
}

func (m *Model) renamePages(from, to string) {
	for i, r := range m.pages {
		m.pages[i] = movedPath(r, from, to)
	}
	drafts := movedKeys(m.drafts, from, to)
	for k, t := range drafts {
		t.Key = k
		drafts[k] = t
	}
	m.drafts = drafts
}

func (m *Model) dropPages(rel string) {
	m.pages = slices.DeleteFunc(m.pages, func(r string) bool { return under(r, rel) })
	for r := range m.drafts {
		if under(r, rel) {
			delete(m.drafts, r)
		}
	}
}

// ---------------------------------------------------------------- the bar

// pageMenu is what a right click on a tab offers.
func (m *Model) pageMenu(rel string, x, y int) {
	list := m.shownPages()
	at := slices.Index(list, rel)
	do := func(f func()) func() tea.Cmd { return func() tea.Cmd { f(); return nil } }
	items := []menuItem{{"Close", do(func() { m.closePage(rel) })}}
	if len(list) > 1 {
		items = append(items, menuItem{"Close others", do(func() {
			m.selectPage(rel)
			m.closeOtherPages()
		})})
	}
	if at < len(list)-1 {
		items = append(items, menuItem{"Close to the right", do(func() { m.closePages(list[at+1:]) })})
	}
	items = append(items,
		menuItem{"Close all", do(func() { m.closePages(list) })},
		menuItem{"Show in tree", do(func() { m.selectPage(rel); m.reveal(rel) })})
	m.openMenu(x, y, items)
}

func (m *Model) pageLabel(rel string) string {
	n := m.node(rel)
	method := strings.ToUpper(n.Method)
	if len(method) > 4 {
		method = method[:3]
	}
	name := cut(clean(n.Name), 16)
	dirty := ""
	if d, l := m.docs[rel], m.live[rel]; (d != nil && d.dirty()) || (l != nil && l.dirty()) {
		dirty = " ●"
	}
	switch {
	case rel == m.cur:
		return chosen.Render(" " + method + " " + name + dirty + " ")
	case !slices.Contains(m.pages, rel):
		return " " + methodStyle(n.Method).Render(method) + muted.Italic(true).Render(" "+name) + accent.Render(dirty) + " "
	}
	return " " + methodStyle(n.Method).Render(method) + muted.Render(" "+name) + accent.Render(dirty) + " "
}

// pageBar is one line of w columns. What doesn't fit is counted at either end, and the
// current tab is always in sight.
func (m *Model) pageBar(w int) string {
	list := m.shownPages()
	m.bar = [2]int{}
	if len(list) == 0 {
		return pad(muted.Render(" no open requests"), w)
	}
	labels := make([]string, len(list))
	total := 0
	for i, r := range list {
		labels[i] = m.pageLabel(r)
		total += lipgloss.Width(labels[i]) + 2 // the × and the gap
	}
	from, to := 0, len(list)
	if total > w {
		room := w - 11 // the counts and the list button
		cur := max(slices.Index(list, m.cur), 0)
		from, to = cur, cur+1
		used := lipgloss.Width(labels[cur]) + 2
		for from > 0 && used+lipgloss.Width(labels[from-1])+2 <= room {
			from--
			used += lipgloss.Width(labels[from]) + 2
		}
		for to < len(list) && used+lipgloss.Width(labels[to])+2 <= room {
			used += lipgloss.Width(labels[to]) + 2
			to++
		}
	}
	m.bar = [2]int{from, to}
	s := ""
	if from > 0 {
		s = m.z.Mark("pageprev", accent.Render("‹"+strconv.Itoa(from)))
	}
	for i := from; i < to; i++ {
		s += m.z.Mark("page:"+strconv.Itoa(i), labels[i]) + m.z.Mark("pageclose:"+strconv.Itoa(i), muted.Render("×")) + " "
	}
	if to < len(list) {
		s += m.z.Mark("pagenext", accent.Render(strconv.Itoa(len(list)-to)+"›"))
	}
	if total > w {
		s += " " + m.z.Mark("pagelist", button.Render("▾"))
	}
	return pad(s, w)
}

func (m *Model) pageClick(msg tea.MouseClickMsg) bool {
	if msg.Y != 1 {
		return false
	}
	list := m.shownPages()
	for i := m.bar[0]; i < m.bar[1] && i < len(list); i++ {
		switch {
		case msg.Button == tea.MouseRight:
			if m.in("page:"+strconv.Itoa(i), msg) || m.in("pageclose:"+strconv.Itoa(i), msg) {
				m.pageMenu(list[i], msg.X, msg.Y+1)
				return true
			}
		case m.in("pageclose:"+strconv.Itoa(i), msg):
			m.closePage(list[i])
			return true
		case m.in("page:"+strconv.Itoa(i), msg):
			m.selectPage(list[i])
			return true
		}
	}
	switch {
	case m.bar[0] > 0 && m.in("pageprev", msg):
		m.stepPage(-1)
	case m.bar[1] < len(list) && m.in("pagenext", msg):
		m.stepPage(1)
	case m.bar[1]-m.bar[0] < len(list) && m.in("pagelist", msg):
		var names []string
		for _, r := range list {
			names = append(names, clean(r))
		}
		m.openDrop("pagelist", names, slices.Index(list, m.cur), func(i int) { m.selectPage(list[i]) })
	default:
		return false
	}
	return true
}

// ---------------------------------------------------------------- the session

// The desktop app's session.json (ui/session.go): the tabs of every collection, and the
// unsaved edits it had when it closed.
type savedSession struct {
	Selected string     `json:"selected,omitempty"`
	Tabs     []savedTab `json:"tabs,omitempty"`
}

type savedTab struct {
	Key   string         `json:"key"`
	Draft map[string]any `json:"draft,omitempty"`
	Hash  string         `json:"hash,omitempty"`
}

const sessionFile = "session.json"

func (m *Model) readSessions() map[string]savedSession {
	all := map[string]savedSession{}
	if path := m.cfg.File(sessionFile); path != "" {
		if b, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(b, &all)
		}
	}
	return all
}

func (m *Model) session() savedSession {
	s := savedSession{Selected: m.cur}
	for _, rel := range m.shownPages() {
		t, ok := m.drafts[rel]
		// Edits that were saved or undone here are gone; ones never looked at are kept.
		if d := m.docs[rel]; !ok || (d != nil && !d.dirty()) {
			delete(m.drafts, rel)
			t = savedTab{Key: rel}
		}
		s.Tabs = append(s.Tabs, t)
	}
	s.Tabs = append(s.Tabs, m.otherTabs...)
	return s
}

// saveSession records the tabs whenever they change.
func (m *Model) saveSession() {
	if m.cfg.File(sessionFile) == "" {
		return
	}
	s := m.session()
	now, err := json.Marshal(s)
	if err != nil || string(now) == m.sessionWas {
		return
	}
	all := m.readSessions()
	all[m.col.Root] = s
	b, err := json.Marshal(all)
	if err == nil {
		err = m.cfg.WriteFile(sessionFile, b)
	}
	if err != nil {
		m.status = "Couldn't save the tabs: " + err.Error()
		return
	}
	m.sessionWas = string(now)
}

// restoreSession reopens the tabs recorded for the collection just opened.
func (m *Model) restoreSession() {
	s := m.readSessions()[m.col.Root]
	if len(s.Tabs) == 0 {
		return
	}
	m.commit()
	m.cur = "" // nothing in the boxes may be taken into what is restored
	unsaved, changed := 0, 0
	for _, t := range s.Tabs {
		switch n := m.node(t.Key); {
		case strings.HasPrefix(t.Key, "\x00") || (n != nil && n.IsDir):
			m.otherTabs = append(m.otherTabs, t)
			continue
		case n == nil:
			continue
		}
		m.pin(t.Key)
		if t.Draft == nil {
			continue
		}
		m.drafts[t.Key] = t // kept even if the file can't be read now
		d, err := m.read(t.Key)
		if err != nil {
			m.status = err.Error()
			continue
		}
		m.applyDraft(t.Key, d)
		m.docs[t.Key] = d
		unsaved++
		if t.Hash != "" && t.Hash != fileHash(filepath.Join(m.col.Root, filepath.FromSlash(t.Key))) {
			changed++
		}
	}
	switch {
	case slices.Contains(m.pages, s.Selected):
		m.open(s.Selected)
	case len(m.pages) > 0:
		m.open(m.pages[0])
	default:
		m.showDoc()
	}
	if unsaved > 0 {
		m.status = "Restored unsaved changes in " + strconv.Itoa(unsaved) + " tab(s)"
		if changed > 0 {
			m.status += "; the file changed on disk since, saving overwrites it"
		}
	}
}

// fileHash is the desktop app's mark of a file's content.
func fileHash(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}
