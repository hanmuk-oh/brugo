package tui

// Collection and folder settings. Only the parts that were edited are written, onto a fresh
// read of the file, so everything else stays as it is on disk.

import (
	"slices"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
)

var settingsTabs = []string{"Headers", "Auth", "Vars", "Res Vars", "Pre", "Post", "Tests", "Docs"}

func init() {
	register(func(m *Model) []command {
		out := []command{{title: "Collection Settings…", detail: "headers, auth, vars, scripts, docs",
			do: func() tea.Cmd { return m.openSettings("") }}}
		add := func(rel, title string) {
			out = append(out, command{title: title, detail: clean(rel), do: func() tea.Cmd { return m.openSettings(rel) }})
		}
		if n := m.node(m.folder()); n != nil {
			add(n.Rel, "Folder Settings…")
		}
		for _, n := range m.col.Nodes {
			if n.IsDir {
				add(n.Rel, "Settings of folder "+n.Name)
			}
		}
		return out
	})
}

// toolMenu is the tree menu's way to the screens, for the mouse.
func (m *Model) toolMenu(rel string) []menuItem {
	var out []menuItem
	if n := m.node(rel); n != nil && n.IsDir {
		out = append(out, menuItem{"Folder settings", func() tea.Cmd { return m.openSettings(rel) }})
	}
	return append(out,
		menuItem{"Collection settings", func() tea.Cmd { return m.openSettings("") }},
		menuItem{"Environments", m.openEnvs},
		menuItem{"Runtime variables", m.openRuntimeVars},
		menuItem{"Show in files", func() tea.Cmd { return m.revealItem(rel) }},
		menuItem{"Cookies", m.openCookies})
}

// ---------------------------------------------------------------- rows as text

// rowText is one header or variable as a line.
func rowText(r map[string]any) string {
	s := str(r["name"]) + ": " + valueText(r["value"])
	if on, ok := r["enabled"].(bool); ok && !on {
		s = "//" + s
	}
	return strings.ReplaceAll(clean(s), "\n", "⏎")
}

func kvText(rows []map[string]any) string {
	var out []string
	for _, r := range rows {
		out = append(out, rowText(r))
	}
	return strings.Join(out, "\n")
}

// kvRows turns lines back into rows. A line left as it was keeps its row exactly; an edited
// one keeps the other keys of the row with the same name.
func kvRows(text string, old []map[string]any) []any {
	var in []string
	for _, s := range strings.Split(text, "\n") {
		if s := strings.TrimSpace(s); s != "" && s != ":" && s != "//:" { // not an empty row
			in = append(in, strings.TrimSpace(s))
		}
	}
	out, used := make([]any, len(in)), make([]bool, len(old))
	for i, s := range in {
		for j, r := range old {
			if !used[j] && strings.TrimSpace(rowText(r)) == s {
				out[i], used[j] = r, true
				break
			}
		}
	}
	for i, s := range in {
		if out[i] != nil {
			continue
		}
		rest, off := strings.CutPrefix(s, "//")
		name, value, _ := strings.Cut(rest, ":")
		name, value = strings.TrimSpace(name), strings.ReplaceAll(strings.TrimSpace(value), "⏎", "\n")
		r := map[string]any{}
		for j, o := range old {
			if !used[j] && str(o["name"]) == name {
				for k, v := range o {
					r[k] = v
				}
				used[j] = true
				break
			}
		}
		r["name"], r["value"], r["enabled"] = name, value, !off
		out[i] = r
	}
	return out
}

// ---------------------------------------------------------------- the parts of a file

type settingsParts struct {
	text [8]string // per tab
	mode string    // of the auth tab
}

func partsOf(root map[string]any, folder bool) settingsParts {
	req := mapOf(root, "request")
	vars, script, auth := mapOf(req, "vars"), mapOf(req, "script"), mapOf(req, "auth")
	p := settingsParts{mode: str(auth["mode"])}
	if p.mode == "" {
		p.mode = "none"
		if folder {
			p.mode = "inherit"
		}
	}
	p.text = [8]string{
		kvText(listOf(req["headers"])), authText(auth, p.mode),
		kvText(listOf(vars["req"])), kvText(listOf(vars["res"])),
		clean(str(script["req"])), clean(str(script["res"])), clean(str(req["tests"])), clean(str(root["docs"])),
	}
	return p
}

// apply writes tab i of p into root.
func (p settingsParts) apply(root map[string]any, i int) {
	text := p.text[i]
	if settingsTabs[i] == "Docs" {
		root["docs"] = nilIfEmpty(text)
		return
	}
	req := ensureMap(root, "request")
	switch settingsTabs[i] {
	case "Headers":
		req["headers"] = kvRows(text, listOf(req["headers"]))
	case "Auth":
		applyAuth(ensureMap(req, "auth"), p.mode, text)
	case "Vars":
		ensureMap(req, "vars")["req"] = kvRows(text, listOf(mapOf(req, "vars")["req"]))
	case "Res Vars":
		ensureMap(req, "vars")["res"] = kvRows(text, listOf(mapOf(req, "vars")["res"]))
	case "Pre":
		ensureMap(req, "script")["req"] = nilIfEmpty(text)
	case "Post":
		ensureMap(req, "script")["res"] = nilIfEmpty(text)
	case "Tests":
		req["tests"] = nilIfEmpty(text)
	}
}

// ---------------------------------------------------------------- the pane

// The settings of a folder or the collection take the place of the request and response, next
// to the tree. Like requests, each keeps its unsaved edits while something else is shown.

type settingsPane struct {
	m         *Model
	rel, name string // rel "" = the collection
	tab       int
	now, was  settingsParts
	ta        textarea.Model
	shown     string // what the editor was filled with

	kv   *kvTable // headers and variables
	form *fieldForm
	bulk bool // the tables are edited as text
}

// read returns the file's settings, and the collection's configuration.
func (s *settingsPane) read() (root, config map[string]any, err error) {
	var out map[string]any
	if s.rel == "" {
		out, err = s.m.eng.Call("readCollection", nil)
		root, config = mapOf(out, "root"), mapOf(out, "config")
	} else {
		out, err = s.m.eng.Call("readFolder", map[string]any{"path": s.rel})
		root = mapOf(out, "folder")
	}
	if root == nil {
		root = map[string]any{}
	}
	return root, config, err
}

// openSettings goes to the settings of a folder, or of the collection (""), ready to edit.
func (m *Model) openSettings(rel string) tea.Cmd {
	if u, ok := m.screen.(unsaved); ok && u.dirty() {
		m.confirm("Discard the unsaved changes?", func() tea.Cmd { m.screen = nil; return m.openSettings(rel) })
		return nil
	}
	m.screen = nil
	for dir := range m.collapsed {
		if rel != dir && under(rel, dir) {
			delete(m.collapsed, dir)
		}
	}
	m.showSettings(rel)
	if m.pane == nil {
		return nil
	}
	return m.focusPane()
}

// showSettings selects rel and shows its settings, leaving the focus where it is.
func (m *Model) showSettings(rel string) {
	m.commit()
	m.sel = rel
	s := m.settings[rel]
	if s == nil || !s.dirty() {
		tab := 0
		if s != nil {
			tab = s.tab
		}
		s = &settingsPane{m: m, rel: rel, tab: tab, ta: textarea.New(), form: newFieldForm("setfield:"),
			kv: newKVTable("setkv", "Name", "Value")}
		s.ta.Prompt, s.ta.ShowLineNumbers, s.ta.CharLimit, s.ta.MaxHeight, s.ta.MaxWidth = "", false, 0, 0, 0
		root, _, err := s.read()
		if err != nil {
			m.status, m.pane = err.Error(), nil
			return
		}
		s.now = partsOf(root, rel != "")
		s.was = s.now
		l := m.layout()
		s.resize(l.rightW, l.mainH)
		s.fill()
		if m.settings == nil {
			m.settings = map[string]*settingsPane{}
		}
		m.settings[rel] = s
	}
	s.name = m.col.Name
	if n := m.node(rel); n != nil {
		s.name = n.Name
	}
	m.pane = s
}

func (m *Model) focusPane() tea.Cmd {
	m.setFocus(focusEditor)
	m.ta.Blur()
	return m.pane.ta.Focus()
}

func (m *Model) settingsDirty(rel string) bool {
	s := m.settings[rel]
	return s != nil && s.dirty()
}

func (m *Model) dirtySettings() int {
	n := 0
	for rel := range m.settings {
		if m.settingsDirty(rel) {
			n++
		}
	}
	return n
}

// saveSettingsUnder saves what a rename of rel would otherwise lose.
func (m *Model) saveSettingsUnder(rel string) bool {
	for r, s := range m.settings {
		if r != "" && under(r, rel) && s.dirty() {
			if s.save(false); s.dirty() {
				return false
			}
		}
	}
	return true
}

// forgetSettings drops the settings of folders that are gone, at or under rel.
func (m *Model) forgetSettings(rel string) {
	for r := range m.settings {
		if r != "" && under(r, rel) {
			delete(m.settings, r)
		}
	}
	if m.pane != nil && m.pane.rel != "" && under(m.pane.rel, rel) {
		m.pane = nil
	}
}

// reshowSettings reads the pane again after everything was reloaded.
func (m *Model) reshowSettings(s *settingsPane) {
	m.pane = nil
	for rel := range m.settings {
		if !m.settingsDirty(rel) && rel != s.rel {
			delete(m.settings, rel)
		}
	}
	if s.rel == "" || m.node(s.rel) != nil {
		m.showSettings(s.rel)
	}
}

// paneKey takes the keys that mean something else while settings are shown.
func (m *Model) paneKey(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	s, focused := m.pane, m.focus != focusTree
	if focused {
		if cmd, ok := s.editKey(msg); ok {
			return cmd, true
		}
	}
	switch k := msg.String(); k {
	case "ctrl+s":
		s.save(false)
	case "alt+t":
		s.modeDrop()
	case "f8":
		s.setTab(settingsTabs[(s.tab+1)%len(settingsTabs)])
	case "alt+c":
		if s.rel == "" {
			return m.openConfig(), true
		}
	case "alt+1", "alt+2", "alt+3", "alt+4", "alt+5", "alt+6", "alt+7", "alt+8":
		s.setTab(settingsTabs[k[4]-'1'])
	case "ctrl+r", "f5": // the folder or collection is run
		return m.openRunner(s.rel), true
	case "ctrl+o", "ctrl+y", "alt+m":
	case "shift+tab":
		if focused {
			return m.setFocus(focusTree), true
		}
		return m.focusPane(), true
	case "tab":
		switch {
		case !focused:
			return m.focusPane(), true
		case s.area():
			s.ta.InsertString("  ")
		default:
			return m.setFocus(focusTree), true
		}
	case "esc":
		if m.stop != nil {
			return nil, false
		}
		return m.setFocus(focusTree), true
	default:
		if !focused {
			return nil, false
		}
		return s.update(msg), true
	}
	return nil, true
}

// paneClick takes the clicks inside the pane.
func (m *Model) paneClick(msg tea.MouseClickMsg) (tea.Cmd, bool) {
	s := m.pane
	if !m.in("pane", msg) {
		return nil, false
	}
	cmd := m.focusPane()
	for i, t := range settingsTabs {
		if m.in("settab:"+strconv.Itoa(i), msg) {
			s.setTab(t)
			return cmd, true
		}
	}
	switch {
	case m.in("setdiscard", msg):
		m.askDiscard()
	case m.in("setsave", msg):
		s.save(false)
	case s.rel == "" && m.in("setconfig", msg):
		return m.openConfig(), true
	case m.in("setmode", msg):
		s.modeDrop()
	case m.in("setbulk", msg) && s.tabled():
		s.toggleBulk()
	case m.in("setreveal", msg):
		s.form.reveal = !s.form.reveal
	case m.in("settext", msg) && s.area():
		x, y := m.z.Get("settext").Pos(msg)
		place(&s.ta, x, y)
		m.beginDrag(&s.ta, x, y)
	case s.table() != nil:
		c := s.now.text[s.tab]
		if s.kv.click(m, msg, &c) {
			s.now.text[s.tab] = c
		}
	case s.isForm():
		s.form.click(m, s.formData(), msg)
	}
	return cmd, true
}

func (s *settingsPane) fill() {
	s.ta.SetValue(s.now.text[s.tab])
	s.ta.MoveToBegin()
	s.shown = s.ta.Value()
}

func (s *settingsPane) commit() {
	if v := s.ta.Value(); v != s.shown {
		s.now.text[s.tab], s.shown = v, v
	}
}

func (s *settingsPane) setTab(name string) {
	s.commit()
	s.tab = max(slices.Index(settingsTabs, name), 0)
	s.kv.reset()
	s.fill()
}

func (s *settingsPane) changed(i int) bool {
	return s.now.text[i] != s.was.text[i] || (settingsTabs[i] == "Auth" && s.now.mode != s.was.mode)
}

func (s *settingsPane) dirty() bool {
	s.commit()
	for i := range settingsTabs {
		if s.changed(i) {
			return true
		}
	}
	return false
}

func (s *settingsPane) modes() []string {
	if s.rel == "" {
		return slices.DeleteFunc(authModes(), func(m string) bool { return m == "inherit" })
	}
	return authModes()
}

func (s *settingsPane) modeDrop() {
	if settingsTabs[s.tab] != "Auth" {
		return
	}
	modes := s.modes()
	s.m.openDrop("setmode", modes, slices.Index(modes, s.now.mode), func(i int) {
		s.commit()
		s.now.mode = modes[i]
		if s.now.mode == s.was.mode {
			s.now.text[s.tab] = s.was.text[s.tab]
		} else {
			root, _, _ := s.read()
			s.now.text[s.tab] = authText(mapOf(mapOf(root, "request"), "auth"), s.now.mode)
		}
		s.fill()
	})
}

func (s *settingsPane) save(force bool) {
	if !s.dirty() {
		return
	}
	root, config, err := s.read()
	if err != nil {
		s.m.status = "Not saved: " + err.Error()
		return
	}
	disk := partsOf(root, s.rel != "")
	for i := range settingsTabs {
		moved := disk.text[i] != s.was.text[i] || (settingsTabs[i] == "Auth" && disk.mode != s.was.mode)
		if s.changed(i) && moved && !force {
			s.m.confirm(settingsTabs[i]+" was changed by another program. Overwrite it?",
				func() tea.Cmd { s.save(true); return nil })
			return
		}
	}
	for i := range settingsTabs {
		if s.changed(i) {
			s.now.apply(root, i)
		}
	}
	op, args := "writeCollection", map[string]any{"root": root, "config": config}
	if s.rel != "" {
		op, args = "writeFolder", map[string]any{"path": s.rel, "folder": root}
	}
	if _, err := s.m.eng.Call(op, args); err != nil {
		s.m.status = "Not saved: " + err.Error()
		return
	}
	// What is on disk now, including what others changed.
	if root, _, err = s.read(); err == nil {
		s.now = partsOf(root, s.rel != "")
		s.fill()
	}
	s.was = s.now
	s.m.status = "Saved"
	s.m.reload()
}

func (s *settingsPane) isForm() bool { return settingsTabs[s.tab] == "Auth" }

func (s *settingsPane) tabled() bool {
	t := settingsTabs[s.tab]
	return t == "Headers" || t == "Vars" || t == "Res Vars"
}

// table is the tab's table, nil when it isn't shown as one.
func (s *settingsPane) table() *kvTable {
	if s.tabled() && !s.bulk {
		return s.kv
	}
	return nil
}

// area reports whether the tab is shown in the text area.
func (s *settingsPane) area() bool { return !s.isForm() && s.table() == nil }

func (s *settingsPane) toggleBulk() {
	s.commit()
	s.bulk = !s.bulk
	s.fill()
}

func (s *settingsPane) formData() formData {
	i := s.tab
	return formData{
		scope: "settings|" + s.rel + "|" + s.now.mode, rows: authRows(s.now.mode, s.now.text[i]), empty: emptyAuth(s.now.mode),
		get: func(k string) string { return values(s.now.text[i])[k] },
		set: func(k, v string) { s.now.text[i] = setValue(s.now.text[i], k, v) },
	}
}

// editKey gives the tab's editor the keys that are its own.
func (s *settingsPane) editKey(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	switch msg.String() {
	case "ctrl+z":
		s.m.undo(false)
		return nil, true
	case "alt+z", "ctrl+shift+z":
		s.m.undo(true)
		return nil, true
	case "alt+e":
		if s.tabled() {
			s.toggleBulk()
		}
		return nil, true
	}
	if t := s.table(); t != nil {
		return t.key(msg, &s.now.text[s.tab])
	}
	if s.isForm() {
		return s.form.key(s.m, s.formData(), msg)
	}
	return nil, false
}

func (s *settingsPane) undoable() *undoable {
	i := s.tab
	key := "settings|" + s.rel + "|" + settingsTabs[i]
	switch {
	case s.area():
		return areaEdit(key, &s.ta, s.commit)
	case s.table() != nil:
		return &undoable{key, func() snap { return snap{text: s.now.text[i]} }, func(v snap) { s.now.text[i] = v.text }}
	}
	return nil
}

// textBox is what completion types into here.
func (s *settingsPane) textBox() (textBox, bool) {
	x, y := s.m.editorOrigin()
	id := "settings|" + s.rel + "|" + settingsTabs[s.tab]
	switch t := s.table(); {
	case t != nil:
		if t.adding(kvParse(s.now.text[s.tab])) {
			return textBox{}, false
		}
		return tableBox(t, id, "", s.rel, x, y, &s.now.text[s.tab], func() {}), true
	case s.isForm():
		return formBox(s.form, s.formData(), id, s.rel, x, y)
	}
	b := areaBox(id, &s.ta, x, y, scriptModes[settingsTabs[s.tab]], s.rel)
	return b, true
}

func (s *settingsPane) wheel(delta int) {
	switch {
	case s.table() != nil:
		s.kv.wheel(delta, s.now.text[s.tab])
	case s.isForm():
		s.form.wheel(delta, s.formData())
	default:
		scroll(&s.ta, delta)
	}
}

// resize takes the size of the pane.
func (s *settingsPane) resize(w, h int) {
	s.ta.SetWidth(w - 4)
	s.ta.SetHeight(max(h-6, 1))
}

func (s *settingsPane) update(msg tea.Msg) tea.Cmd {
	switch {
	case s.table() != nil:
		return s.kv.update(msg, &s.now.text[s.tab])
	case s.isForm():
		return s.form.update(s.formData(), msg)
	}
	var cmd tea.Cmd
	s.ta, cmd = s.ta.Update(msg)
	return cmd
}

var settingsNotes = map[string]string{
	"Headers": "sent with every request here", "Vars": "set before sending", "Res Vars": "taken from the response",
	"Pre": "script run before every request", "Post": "script run after every response",
	"Tests": "tests run for every request", "Docs": "markdown",
}

func (s *settingsPane) view(w, h int) string {
	m := s.m
	s.resize(w, h)
	title := "Collection settings"
	if s.rel != "" {
		title = "Folder settings"
	}
	title += ": " + clean(s.name)
	if s.dirty() {
		title += " ●"
	}
	note := muted.Render(" " + settingsNotes[settingsTabs[s.tab]])
	switch {
	case s.isForm():
		note = " " + m.z.Mark("setmode", button.Render(clean(s.now.mode)+" ▾")) + muted.Render(" Alt+T")
		if slices.ContainsFunc(s.formData().rows, func(r formRow) bool { return r.secret }) {
			label := "Show"
			if s.form.reveal {
				label = "Hide"
			}
			note += " " + m.z.Mark("setreveal", button.Render(label))
		}
	case s.tabled():
		label := "Bulk edit"
		if s.bulk {
			label = "Table"
		}
		note = " " + m.z.Mark("setbulk", button.Render(label)) + note
	}
	var text []string
	focused := m.focus != focusTree
	switch {
	case s.table() != nil:
		text = s.kv.view(m, s.now.text[s.tab], w-4, max(h-6, 1), focused)
	case s.isForm():
		text = s.form.view(m, s.formData(), w-4, max(h-6, 1), focused)
	default:
		text = strings.Split(m.z.Mark("settext", s.ta.View()), "\n")
	}
	out := []string{accent.Render(title), strings.TrimPrefix(m.tabBar(settingsTabs, s.tab, func(i int) string { return "settab:" + strconv.Itoa(i) }), " "), strings.TrimPrefix(note, " ")}
	out = append(out, text...)
	bar := m.z.Mark("setsave", button.Render("Save ^S"))
	if s.dirty() {
		bar += " " + m.z.Mark("setdiscard", button.Render("Discard"))
	}
	if s.rel == "" {
		bar += " " + m.z.Mark("setconfig", button.Render("Proxy, certs… Alt+C"))
	}
	out = append(out, bar+muted.Render("  Alt+1-8 tabs · Esc tree"))
	return m.z.Mark("pane", padded(out, w, h, m.focus != focusTree))
}
