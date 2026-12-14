package tui

import (
	"os"
	"os/exec"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"github.com/mattn/go-runewidth"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// modal is a question over the screen: a line of input, a yes/no, or a menu.
type modal struct {
	title string
	input bool
	menu  []menuItem
	at    int // highlighted menu item
	ok    func(string) tea.Cmd
	// tab, if set, changes what is being asked for and returns the new title.
	tab func() string
	// yes names the confirming button of a question, and turns the other into Cancel;
	// no, if set, is told when the answer is not yes.
	yes string
	no  func()
}

type menuItem struct {
	label string
	do    func() tea.Cmd
}

type editedMsg struct {
	file string
	err  error
}

func (m *Model) Init() tea.Cmd {
	go m.watchUsage()
	var look tea.Cmd
	if m.checkUpdates {
		look = lookForUpdate
	}
	return tea.Batch(m.listen(), m.watch(), look)
}

func (m *Model) prompt(title, value string, ok func(string)) tea.Cmd {
	m.commit()
	in := m.url // same styling as the URL box
	in.SetValue(value)
	in.CursorEnd()
	m.modalInput = in
	m.modal = &modal{title: title, input: true, ok: func(s string) tea.Cmd { ok(s); return nil }}
	return m.modalInput.Focus()
}

func (m *Model) confirm(title string, ok func() tea.Cmd) {
	m.modal = &modal{title: title, ok: func(string) tea.Cmd { return ok() }}
}

func (m *Model) askPrompts(names []string, got map[string]string) {
	m.prompt("Value for "+names[len(got)], "", func(v string) {
		got[names[len(got)]] = v
		if len(got) < len(names) {
			m.askPrompts(names, got)
			return
		}
		m.send(got)
	})
}

func (m *Model) newRequest() tea.Cmd { return m.newRequestOf(0) }

var requestKinds = []struct{ id, label, method string }{
	{"http-request", "HTTP", "GET"}, {"graphql-request", "GraphQL", "POST"}, {"ws-request", "WebSocket", "GET"},
}

// newRequestOf asks for the name of a request of the given kind; Tab picks another.
func (m *Model) newRequestOf(kind int) tea.Cmd {
	dir, picked := m.folder(), kind != 0
	title := func() string { return "New " + requestKinds[kind].label + " request · Tab changes the type" }
	cmd := m.prompt(title(), "", func(s string) {
		// The collection's preset type applies unless one was picked here.
		k := requestKinds[kind]
		m.createItem("newRequest", map[string]any{"dir": dir, "name": s, "method": k.method, "type": k.id, "typeChosen": picked})
	})
	m.modal.tab = func() string {
		kind, picked = (kind+1)%len(requestKinds), true
		return title()
	}
	return cmd
}

func (m *Model) newFolder() tea.Cmd {
	dir := m.folder()
	return m.prompt("New folder name", "", func(s string) { m.create("newFolder", dir, s) })
}

func (m *Model) askRename(rel string) tea.Cmd {
	n := m.node(rel)
	if n == nil {
		return nil
	}
	return m.prompt("Rename", n.Name, func(s string) { m.rename(rel, s) })
}

func (m *Model) askDelete(rel string) {
	n := m.node(rel)
	if n == nil {
		return
	}
	what := "Delete request \"" + n.Name + "\"?"
	if n.IsDir {
		what = "Delete folder \"" + n.Name + "\" and everything in it?"
	}
	m.confirm(clean(what), func() tea.Cmd { m.remove(rel); return nil })
}

func (m *Model) menu(rel string, x, y int) {
	items := []menuItem{
		{"New request", m.newRequest},
		{"New folder", m.newFolder},
	}
	if rel != "" {
		items = append(items,
			menuItem{"Rename", func() tea.Cmd { return m.askRename(rel) }},
			menuItem{"Clone", func() tea.Cmd { m.clone(rel); return nil }},
			menuItem{"Delete", func() tea.Cmd { m.askDelete(rel); return nil }})
	}
	items = append(append(items, m.moveItems(rel)...), m.runItems(rel)...)
	m.openMenu(x, y, append(items, m.toolMenu(rel)...))
}

func (m *Model) quit() tea.Cmd {
	m.commit()
	n := m.dirtyCount()
	if u, ok := m.screen.(unsaved); ok && u.dirty() {
		n++
	}
	if n > 0 {
		m.confirm("Quit and lose unsaved changes in "+strconv.Itoa(n)+" file(s)?", func() tea.Cmd { return tea.Quit })
		return nil
	}
	return tea.Quit
}

func (m *Model) setFocus(f focus) tea.Cmd {
	m.commit()
	m.focus = f
	if f != focusTree && m.pane == nil {
		m.pin(m.cur)
	}
	if m.pane != nil {
		m.pane.ta.Blur()
	}
	m.url.Blur()
	m.ta.Blur()
	switch f {
	case focusURL:
		return m.url.Focus()
	case focusEditor:
		return m.ta.Focus()
	}
	return nil
}

func (m *Model) copyBody() tea.Cmd {
	r := m.results[m.cur]
	if r == nil {
		return nil
	}
	return m.copyTab(respTabs[m.resTab], m.cur, r)
}

// copyTab copies what a response tab shows, the whole of it.
func (m *Model) copyTab(tab, rel string, r *runner.Result) tea.Cmd {
	text := r.Body
	switch {
	case tab != "Body":
		text = (&respScreen{m: m, r: r, rel: rel, tab: tab}).text()
	case m.binary(r):
		m.status = "A binary body can't be copied: save it to a file"
		return nil
	}
	m.status = "Copied the response " + strings.ToLower(tab)
	return tea.SetClipboard(text)
}

func (m *Model) external() tea.Cmd {
	if m.field() == nil {
		return nil
	}
	m.commit()
	ext := ".txt"
	if m.reqTab == "Pre" || m.reqTab == "Post" || m.reqTab == "Tests" {
		ext = ".js"
	} else if m.reqTab == "Body" && m.doc().f.BodyMode == "json" {
		ext = ".json"
	}
	f, err := os.CreateTemp("", "brugo-*"+ext)
	if err != nil {
		m.status = err.Error()
		return nil
	}
	_, err = f.WriteString(*m.field())
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		m.status = err.Error()
		return nil
	}
	name := f.Name()
	argv := append(editorCommand(m.cfg.Prefs.Editor), name)
	return tea.ExecProcess(exec.Command(argv[0], argv[1:]...), func(err error) tea.Msg { return editedMsg{name, err} })
}

func (m *Model) edited(msg editedMsg) {
	defer os.Remove(msg.file)
	b, err := os.ReadFile(msg.file)
	if msg.err != nil {
		err = msg.err
	}
	if err != nil {
		m.status = "Editor: " + err.Error()
		return
	}
	if p := m.field(); p != nil {
		// Editors add a final newline of their own.
		s := strings.TrimSuffix(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
		*p = s
		m.showField()
	}
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	model, cmd := m.handle(msg)
	m.saveSession()
	return model, cmd
}

func (m *Model) handle(msg tea.Msg) (tea.Model, tea.Cmd) {
	m.track()
	defer m.track()
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.resize(msg.Width, msg.Height)
		return m, nil
	case resultMsg:
		m.got(msg)
		return m, m.listen()
	case sseMsg:
		m.gotEvent(msg)
		return m, m.listen()
	case doneMsg:
		m.finish(msg)
		return m, m.listen()
	case latestMsg:
		m.offerUpdate(msg)
		return m, nil
	case updatedMsg:
		m.updated(msg)
		return m, nil
	case postMsg:
		return m, tea.Batch(msg.f(), m.listen())
	case filesMsg:
		m.looked(msg)
		return m, m.watch()
	case editedMsg:
		m.edited(msg)
		return m, nil
	// A status message gives way to the shortcuts at the next input.
	case tea.KeyPressMsg:
		m.status = ""
		was, had := m.typingIn()
		cmd := m.key(msg)
		m.afterKey(was, had)
		return m, cmd
	case tea.MouseMotionMsg:
		if m.divider != nil || m.dragged != nil {
			m.mouseMotion(msg.Mouse())
		} else {
			m.drag(msg)
		}
		return m, nil
	case tea.MouseReleaseMsg:
		m.endDrag()
		m.mouseRelease(msg.Mouse())
		return m, nil
	case tea.MouseClickMsg:
		m.status = ""
		return m, m.click(msg)
	case tea.MouseWheelMsg:
		m.wheel(msg)
		return m, nil
	case tea.MouseMsg:
		return m, nil
	}
	// Pastes and cursor blinking go to whatever is being typed in.
	var cmd tea.Cmd
	switch {
	case m.pal != nil:
		// Filtering moves the selection to the top, so only a paste may do it.
		was := m.pal.input.Value()
		m.pal.input, cmd = m.pal.input.Update(msg)
		if m.pal.input.Value() != was {
			m.pal.filter()
		}
	case m.dockFocus && m.dockRows() > 0: // a paste has nowhere to go in the drawer
	case m.screen != nil && m.modal == nil:
		cmd = m.screen.update(msg)
	case m.modal != nil && m.modal.input:
		m.modalInput, cmd = m.modalInput.Update(msg)
	case m.modal != nil:
	case m.pane == nil && m.focus == focusEditor && (m.table() != nil || m.isForm()):
		cmd, _ = m.editorUpdate(msg)
	case m.pane != nil:
		if m.focus != focusTree {
			cmd = m.pane.update(msg)
		}
	case m.focus == focusURL:
		m.url, cmd = m.url.Update(msg)
		m.commitTyped()
	case m.focus == focusEditor && m.field() != nil:
		m.ta, cmd = m.ta.Update(msg)
		m.commitTyped()
	}
	return m, cmd
}

// commitTyped keeps the unsaved mark current while typing, without moving the cursor.
func (m *Model) commitTyped() {
	d := m.doc()
	if d == nil {
		return
	}
	d.f.URL = m.url.Value()
	if p := m.field(); p != nil && m.ta.Value() != clean(*p) {
		*p = m.ta.Value()
	}
	// The URL box and the params follow each other as they are typed.
	d.f.sync(d.synced)
	d.synced = d.f
}

func (m *Model) closeModal(yes bool, value string) tea.Cmd {
	md := m.modal
	m.modal = nil
	if !yes {
		if md.no != nil {
			md.no()
		}
		return nil
	}
	if md.menu != nil {
		return md.menu[md.at].do()
	}
	if md.input && strings.TrimSpace(value) == "" {
		return nil
	}
	return md.ok(strings.TrimSpace(value))
}

func (m *Model) modalKey(msg tea.KeyPressMsg) tea.Cmd {
	md := m.modal
	switch k := msg.String(); {
	case k == "esc" || k == "ctrl+c":
		return m.closeModal(false, "")
	case k == "enter":
		return m.closeModal(true, m.modalInput.Value())
	case md.tab != nil && (k == "tab" || k == "shift+tab"):
		md.title = md.tab()
	case md.input:
		var cmd tea.Cmd
		m.modalInput, cmd = m.modalInput.Update(msg)
		return cmd
	case md.menu != nil:
		if k == "up" {
			md.at = max(md.at-1, 0)
		} else if k == "down" {
			md.at = min(md.at+1, len(md.menu)-1)
		}
	case k == "y":
		return m.closeModal(true, "")
	case k == "n":
		return m.closeModal(false, "")
	}
	return nil
}

func (m *Model) key(msg tea.KeyPressMsg) tea.Cmd {
	if m.modal != nil {
		return m.modalKey(msg)
	}
	if m.pal != nil {
		return m.paletteKey(msg)
	}
	if m.filtering != nil {
		return m.filterKey(msg)
	}
	k := msg.String()
	if m.drop != nil {
		return m.dropKey(k)
	}
	switch k {
	case "ctrl+q", "ctrl+c":
		return m.quit()
	case "ctrl+p", "f1":
		return m.openPalette(">")
	}
	if k == "f12" {
		m.toggleDevtools()
		return nil
	}
	if m.dockFocus && m.dockRows() > 0 {
		if k == "alt+up" {
			m.dockFocus = false
			return nil
		}
		return m.dock.key(msg)
	}
	if k == "alt+down" && m.screen != nil && m.dockRows() > 0 {
		m.dockFocus = true
		return nil
	}
	if m.completionKey(k) {
		return nil
	}
	if m.screen != nil {
		return m.screen.key(msg)
	}
	if dir, ok := strings.CutPrefix(k, "alt+"); ok && (dir == "left" || dir == "right" || dir == "up" || dir == "down") {
		return m.focusToward(dir)
	}
	if k == "alt+y" {
		return m.copyFocused()
	}
	if cmd, ok := m.shellKey(msg); ok {
		return cmd
	}
	if m.pane != nil {
		if cmd, ok := m.paneKey(msg); ok {
			return cmd
		}
	} else if cmd, used := m.editorKey(msg); used {
		return cmd
	}
	if cmd, ok := m.letterKey(msg); ok {
		return cmd
	}
	switch k {
	case "ctrl+r", "f5":
		// A folder is run; a request is sent.
		if n := m.node(m.sel); n != nil && n.IsDir {
			return m.openRunner(n.Rel)
		}
		m.send(nil)
		return nil
	case "ctrl+s":
		m.save(m.cur)
		return nil
	case "ctrl+n":
		return m.newRequest()
	case "f7":
		return m.newFolder()
	case "f2":
		return m.askRename(m.sel)
	case "f4":
		m.envDrop()
		return nil
	case "f8":
		m.resTab = (m.resTab + 1) % len(respTabs)
		m.showResult()
		return nil
	case "ctrl+o":
		return m.external()
	case "ctrl+y":
		return m.copyBody()
	case "ctrl+f":
		return m.openSearch()
	case "f9":
		return m.openHistory(m.sel)
	case "ctrl+l":
		m.reloadAll()
		return nil
	case "f3":
		m.globalDrop()
		return nil
	case "f6":
		return m.openDotEnv()
	case "ctrl+g":
		m.openGit(gitChanges)
		return nil
	case "alt+m":
		m.methodDrop()
		return nil
	case "alt+t":
		m.modeDrop()
		return nil
	case "alt+1", "alt+2", "alt+3", "alt+4", "alt+5", "alt+6", "alt+7", "alt+8":
		// The numbers belong to whichever half has the focus.
		m.numberTab(int(k[4] - '1'))
		return nil
	case "shift+tab":
		return m.setFocus((m.focus + focusCount - 1) % focusCount)
	case "tab":
		if m.focus == focusEditor && m.field() != nil {
			m.ta.InsertString("  ")
			m.commitTyped()
			return nil
		}
		return m.setFocus((m.focus + 1) % focusCount)
	case "esc":
		if m.stop != nil {
			m.stop.Cancel()
			m.status = "Cancelling…"
			return nil
		}
		return m.setFocus(focusTree)
	}
	var cmd tea.Cmd
	switch m.focus {
	case focusURL:
		if k == "enter" {
			m.send(nil)
			return nil
		}
		m.url, cmd = m.url.Update(msg)
		m.commitTyped()
	case focusEditor:
		if m.field() != nil {
			m.ta, cmd = m.ta.Update(msg)
			m.commitTyped()
		}
	case focusResp:
		if k == "q" {
			return m.quit()
		}
		m.resp, cmd = m.resp.Update(msg)
	case focusTree:
		n := m.node(m.sel)
		switch k {
		case "q":
			return m.quit()
		case "up", "k":
			m.move(-1)
		case "down", "j":
			m.move(1)
		case "enter", "space":
			switch {
			case k == "space" && n != nil && n.IsDir:
				m.collapsed[n.Rel] = !m.collapsed[n.Rel]
			case k == "enter" && m.pane != nil:
				return m.focusPane()
			case k == "enter" && n != nil && n.IsDir:
				m.showSettings(n.Rel)
				if m.pane != nil {
					return m.focusPane()
				}
			case k == "enter":
				m.send(nil)
			}
		case "right", "l":
			if n != nil && n.IsDir {
				delete(m.collapsed, n.Rel)
			}
		case "left", "h":
			if n != nil && n.IsDir {
				m.collapsed[n.Rel] = true
			}
		case "delete":
			m.askDelete(m.sel)
		case "m":
			x, y := 4, 3
			if z := m.z.Get("more"); !z.IsZero() {
				x, y = z.StartX, z.EndY+1
			}
			m.menu(m.sel, x, y)
		}
	}
	return cmd
}

func (m *Model) in(id string, msg tea.MouseMsg) bool { return m.z.Get(id).InBounds(msg) }

func (m *Model) click(msg tea.MouseClickMsg) tea.Cmd {
	left, right := msg.Button == tea.MouseLeft, msg.Button == tea.MouseRight
	if !left && !right {
		return nil
	}
	if m.pal != nil {
		return m.paletteClick(msg)
	}
	if m.filtering != nil {
		return m.filterClick(msg)
	}
	if m.drop != nil {
		return m.dropClick(msg)
	}
	if md := m.modal; md != nil {
		for i := range md.menu {
			if left && m.in("menu:"+strconv.Itoa(i), msg) {
				md.at = i
				return m.closeModal(true, "")
			}
		}
		switch {
		case m.in("ok", msg):
			return m.closeModal(true, m.modalInput.Value())
		case m.in("cancel", msg), !m.in("modal", msg):
			return m.closeModal(false, "")
		}
		return nil
	}
	if m.dockRows() > 0 {
		if m.dockFocus = m.in("dock", msg); m.dockFocus {
			return m.dock.click(msg)
		}
	}
	if m.completionClick(msg) {
		return nil
	}
	if m.screen != nil {
		return m.screen.click(msg)
	}
	if cmd, ok := m.shellClick(msg); ok {
		return cmd
	}
	if m.pane == nil {
		if cmd, used := m.editorClick(msg); used {
			return cmd
		}
	}
	if left && m.in("more", msg) {
		m.menu(m.sel, msg.X, msg.Y+1)
		return nil
	}
	if m.in("colname", msg) {
		cmd := m.setFocus(focusTree)
		m.showSettings("")
		if right {
			m.menu("", msg.X, msg.Y+1)
		}
		return cmd
	}
	if left && m.in("filter", msg) {
		cmd := m.setFocus(focusTree)
		m.openFilter()
		return cmd
	}
	if left && m.in("unfilter", msg) {
		m.clearFilter()
		return m.setFocus(focusTree)
	}
	for i, n := range m.visible() {
		if !m.in("row:"+strconv.Itoa(i), msg) {
			continue
		}
		cmd := m.setFocus(focusTree)
		// A folder's arrow opens and shuts it; its name shows its settings.
		if x, _ := m.z.Get("row:" + strconv.Itoa(i)).Pos(msg); left && n.IsDir && x < 2*n.Depth+2 {
			m.collapsed[n.Rel] = !m.collapsed[n.Rel]
			return cmd
		}
		m.pick(n.Rel)
		if left {
			m.pin(n.Rel)
			if !m.filter.Active() {
				m.dragged = &treeDrag{rel: n.Rel, y: msg.Y}
			}
		}
		if right {
			m.menu(n.Rel, msg.X, msg.Y+1)
		}
		return cmd
	}
	if right {
		if m.in("tree", msg) {
			m.sel = ""
			m.menu("", msg.X, msg.Y+1)
		}
		return nil
	}
	if cmd, ok := m.responseClick(msg); ok {
		return cmd
	}
	if m.pane != nil {
		if cmd, ok := m.paneClick(msg); ok {
			return cmd
		}
	}
	for _, t := range m.tabs() {
		if m.in("tab:"+t, msg) {
			m.setTab(t)
			return nil
		}
	}
	for i := range respTabs {
		if m.in("res:"+strconv.Itoa(i), msg) {
			m.resTab = i
			m.showResult()
			return nil
		}
	}
	switch {
	case m.in("palette", msg):
		return m.openPalette(">")
	case m.in("colswitch", msg):
		m.openCollections()
	case m.in("global", msg):
		m.globalDrop()
	case m.in("dotenv", msg):
		return m.openDotEnv()
	case m.in("git", msg):
		m.openGit(gitChanges)
	case m.in("env", msg):
		m.envDrop()
	case m.in("new", msg):
		return m.newRequest()
	case m.in("method", msg):
		m.methodDrop()
	case m.in("send", msg):
		if m.stop != nil {
			m.stop.Cancel()
		} else {
			m.send(nil)
		}
	case m.in("discard", msg):
		m.askDiscard()
	case m.in("save", msg):
		m.save(m.cur)
	case m.in("mode", msg):
		m.modeDrop()
	case m.in("external", msg):
		return m.external()
	case m.in("copy", msg):
		return m.copyBody()
	case m.in("url", msg):
		cmd := m.setFocus(focusURL)
		x, _ := m.z.Get("url").Pos(msg)
		// The box scrolls when the URL is longer than it is; only place the cursor when it isn't.
		if runewidth.StringWidth(m.url.Value()) < m.url.Width() {
			m.url.SetCursor(runeAt(m.url.Value(), x))
		}
		return cmd
	case m.in("editor", msg):
		cmd := m.setFocus(focusEditor)
		x, y := m.z.Get("editor").Pos(msg)
		if m.field() != nil {
			place(&m.ta, x, y)
			m.beginDrag(&m.ta, x, y)
		}
		return cmd
	case m.in("tree", msg):
		return m.setFocus(focusTree)
	case m.in("response", msg):
		return m.setFocus(focusResp)
	}
	return nil
}

// runeAt is the index of the rune drawn in column x of s.
func runeAt(s string, x int) int {
	n, w := 0, 0
	for _, r := range s {
		if w += runewidth.RuneWidth(r); w > x {
			break
		}
		n++
	}
	return n
}

// place puts an editor's cursor where the mouse was clicked.
func place(ta *textarea.Model, x, y int) {
	top, h := ta.ScrollYOffset(), ta.Height()
	// Moving to the last row on screen first keeps the view from jumping.
	down := func() {
		ta.MoveToBegin()
		for range top + h - 1 {
			ta.CursorDown()
		}
		*ta, _ = ta.Update(nil)
	}
	down()
	down()
	for range h - 1 - y {
		ta.CursorUp()
	}
	li := ta.LineInfo()
	line := []rune(strings.Split(ta.Value(), "\n")[ta.Line()])
	start := min(li.StartColumn, len(line))
	ta.SetCursorColumn(start + runeAt(string(line[start:]), x))
}

func (m *Model) wheel(msg tea.MouseWheelMsg) {
	delta := 3
	if msg.Button == tea.MouseWheelUp {
		delta = -3
	}
	switch {
	case m.pal != nil:
		m.pal.at = max(min(m.pal.at+delta/3, len(m.pal.shown)-1), 0)
	case m.filtering != nil:
		m.filterWheel(delta)
	case m.drop != nil:
		m.drop.at = max(min(m.drop.at+delta/3, len(m.drop.items)-1), 0)
	case m.modal != nil:
	case m.dock != nil && m.in("dock", msg):
		m.dock.wheel(delta)
	case m.screen != nil:
		m.screen.wheel(delta)
	case m.pane != nil && m.in("pane", msg):
		m.pane.wheel(delta)
	case m.pane == nil && m.editorWheel(delta, msg):
	case m.in("tree", msg):
		m.treeTop = max(min(m.treeTop+delta, len(m.visible())-m.treeRows()), 0)
	case m.in("editor", msg) && m.focus == focusEditor:
		for range 3 {
			if delta < 0 {
				m.ta.CursorUp()
			} else {
				m.ta.CursorDown()
			}
		}
		m.ta, _ = m.ta.Update(nil)
	case m.in("response", msg):
		m.resp.SetYOffset(m.resp.YOffset() + delta)
	}
}
