package tui

// The request editor under the URL: which tabs there are, and which of a text area, a table
// (kvtable.go) or a form shows the current one.

import (
	"slices"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
)

// editor is the state of the request editor beyond the text area.
type editor struct {
	bulk     bool // tables are edited as text
	varsPost bool // the Vars tab shows post-response variables
	table    *kvTable
	tableKey string // what the table was last showing

	form     *fieldForm
	dragging *textarea.Model
	gql      map[string]*gqlState // GraphQL schemas by request
}

var varsModes = []string{"pre-request", "post-response"}

// ---------------------------------------------------------------- tabs

var shortTab = map[string]string{"Params": "Prm", "Headers": "Hdrs", "Assert": "Asrt", "Tests": "Test", "Settings": "Set", "GqlVars": "GQL"}

// tabStrip draws the tab names in w columns: spaced out if they fit, else shortened, else
// scrolled around the current one.
func (m *Model) tabStrip(tabs []string, at, w int) string {
	labels := slices.Clone(tabs)
	width := func(gap int) int {
		n := 1 - gap
		for _, l := range labels {
			n += len(l) + gap
		}
		return n
	}
	gap := 2
	if width(gap) > w {
		gap = 1
	}
	if width(gap) > w {
		for i, l := range labels {
			if s := shortTab[l]; s != "" {
				labels[i] = s
			}
		}
	}
	from, to := 0, len(labels)
	if width(gap) > w {
		from, to = at, at+1
		used := len(labels[at]) + 3
		for grown := true; grown; {
			grown = false
			if to < len(labels) && used+len(labels[to])+1 <= w {
				used, to, grown = used+len(labels[to])+1, to+1, true
			}
			if from > 0 && used+len(labels[from-1])+1 <= w {
				used, from, grown = used+len(labels[from-1])+1, from-1, true
			}
		}
	}
	var out []string
	for i := from; i < to; i++ {
		s := muted.Render(labels[i])
		if i == at {
			s = accent.Underline(true).Render(labels[i])
		}
		out = append(out, m.z.Mark("tab:"+tabs[i], s))
	}
	left, right := "", ""
	if from > 0 {
		left = m.z.Mark("tabprev", muted.Render("‹"))
	}
	if to < len(labels) {
		right = m.z.Mark("tabnext", muted.Render(" ›"))
	}
	return left + strings.Join(out, strings.Repeat(" ", gap)) + right
}

func (m *Model) stepTab(delta int) {
	t := m.tabs()
	i := slices.Index(t, m.reqTab)
	m.setTab(t[(i+delta+len(t))%len(t)])
}

// ---------------------------------------------------------------- what the tab shows

// tabText is the text the current tab edits, however it is shown; nil if it has none.
func (m *Model) tabText() *string {
	d := m.doc()
	if d == nil {
		return nil
	}
	switch m.reqTab {
	case "Params":
		return &d.f.Params
	case "Headers":
		return &d.f.Headers
	case "Body":
		if d.f.BodyMode == "none" || d.f.BodyMode == "ws" || d.f.BodyMode == "grpc" {
			return nil
		}
		return &d.f.Body
	case "GqlVars":
		return &d.f.GQLVars
	case "Vars":
		if m.ed.varsPost {
			return &d.f.VarsPost
		}
		return &d.f.VarsPre
	case "Assert":
		return &d.f.Assert
	case "Pre":
		return &d.f.Pre
	case "Post":
		return &d.f.Post
	case "Tests":
		return &d.f.Tests
	case "Docs":
		return &d.f.Docs
	}
	return nil
}

// tableShape says how the current tab's lines look as a table, if they are one.
func (m *Model) tableShape() (heads [2]string, radio, ok bool) {
	d := m.doc()
	if d == nil {
		return
	}
	switch m.reqTab {
	case "Params", "Headers", "Vars":
		return [2]string{"Name", "Value"}, false, true
	case "Assert":
		return [2]string{"Expression", "Operator and value"}, false, true
	case "Body":
		switch d.f.BodyMode {
		case "formUrlEncoded":
			return [2]string{"Name", "Value"}, false, true
		case "multipartForm":
			return [2]string{"Name", "Value or @file(path)"}, false, true
		case "file":
			return [2]string{"File path", "Content type"}, true, true
		}
	}
	return
}

// table is the current tab's table, nil when it isn't shown as one.
func (m *Model) table() *kvTable {
	heads, radio, ok := m.tableShape()
	if !ok || m.ed.bulk {
		return nil
	}
	if m.ed.table == nil {
		m.ed.table = newKVTable("kv", "", "")
	}
	t := m.ed.table
	key := m.cur + "|" + m.reqTab + "|" + m.doc().f.BodyMode + "|" + strconv.FormatBool(m.ed.varsPost)
	if key != m.ed.tableKey {
		m.ed.tableKey = key
		t.reset()
	}
	t.heads, t.radio = heads, radio
	return t
}

func (m *Model) isForm() bool {
	return m.doc() != nil && (m.reqTab == "Auth" || m.reqTab == "Settings")
}

// edited carries a change made in a table or a form to the URL box and the unsaved mark.
func (m *Model) synced() {
	if d := m.doc(); d != nil {
		d.f.sync(d.synced)
		d.synced = d.f
		if d.f.URL != m.url.Value() {
			m.url.SetValue(d.f.URL)
		}
	}
}

func (m *Model) toggleBulk() {
	m.commit()
	m.ed.bulk = !m.ed.bulk
	m.showDoc()
}

// ---------------------------------------------------------------- forms

// formData is what the Auth or Settings tab of the request shows.
func (m *Model) formData() formData {
	d, tab := m.doc(), m.reqTab
	if m.ed.form == nil {
		m.ed.form = newFieldForm("form:")
	}
	if tab == "Auth" {
		return formData{
			scope: m.cur + "|Auth|" + d.f.AuthMode, rows: authRows(d.f.AuthMode, d.f.Auth), empty: emptyAuth(d.f.AuthMode),
			get: func(k string) string { return values(d.f.Auth)[k] },
			set: func(k, v string) { d.f.Auth = setValue(d.f.Auth, k, v) },
		}
	}
	return formData{
		scope: m.cur + "|Settings",
		rows: []formRow{
			{key: "encodeUrl", label: "URL encoding", toggle: true},
			{key: "followRedirects", label: "Follow redirects", toggle: true},
			{key: "maxRedirects", label: "Max redirects"},
			{key: "timeout", label: "Timeout (ms)"},
			{key: "tags", label: "Tags (a, b)"},
		},
		get: func(k string) string {
			if k == "tags" {
				return d.f.Tags
			}
			return values(d.f.Settings)[k]
		},
		set: func(k, v string) {
			if k == "tags" {
				d.f.Tags = v
			} else {
				d.f.Settings = setValue(d.f.Settings, k, v)
			}
		},
	}
}

// ---------------------------------------------------------------- drawing

// infoLine is the row under the tabs: the body or auth type, buttons and a hint.
func (m *Model) infoLine() string {
	d := m.doc()
	info := ""
	add := func(id, label string) { info += m.z.Mark(id, button.Render(label)) + " " }
	if _, cur := m.modes(); cur != "" {
		add("mode", cur+" ▾")
	}
	note := ""
	_, _, tabled := m.tableShape()
	switch {
	case tabled && m.ed.bulk:
		add("bulk", "Table")
		add("external", "Editor ^O")
		note = "name: value · // off · /path"
	case tabled:
		add("bulk", "Bulk edit")
		note = "^T on/off · ^D delete"
	case m.field() != nil:
		add("external", "Editor ^O")
	}
	switch m.reqTab {
	case "Auth":
		if m.fetchable() {
			switch {
			case m.tok.link != "":
				add("tokopen", "Open")
				add("toklink", "Copy link")
				add("tokpaste", "Paste URL")
				add("tokcancel", "Cancel")
			case m.tok.busy != "":
				add("tokcancel", "Cancel")
				note = m.tok.busy
			default:
				add("tokget", "Get token")
				add("tokrefresh", "Refresh")
				add("tokclear", "Clear")
			}
		}
		if d := m.formData(); m.tok.link == "" && slices.ContainsFunc(d.rows, func(r formRow) bool { return r.secret }) {
			label := "Show"
			if m.ed.form.reveal {
				label = "Hide"
			}
			add("reveal", label)
		}
		if !slices.Contains(authModes(), d.f.AuthMode) {
			note = "not supported by this engine"
		}
	case "GqlVars":
		note = m.gqlButtons(add)
	case "Body":
		if d.f.BodyMode == "graphql" {
			note = m.gqlButtons(add)
		}
		if d.f.BodyMode == "ws" {
			note = "messages: ^R opens the connection"
		}
	case "Pre":
		note = "script run before sending"
	case "Post":
		note = "script run after the response"
	case "Tests":
		note = "test(\"name\", function () { expect(res.status).to.equal(200) })"
	case "Docs":
		note = "Markdown notes about the request"
	}
	return info + muted.Render(note)
}

// editorLines is what is drawn under the info line, h lines of width w.
func (m *Model) editorLines(w, h int) []string {
	if t := m.table(); t != nil {
		return t.view(m, *m.tabText(), w, h, m.focus == focusEditor)
	}
	if m.isForm() {
		d := m.formData()
		return m.ed.form.view(m, d, w, h, m.focus == focusEditor)
	}
	if m.field() == nil {
		return make([]string, h)
	}
	return strings.Split(m.z.Mark("editor", m.ta.View()), "\n")
}

// editorClick handles clicks on what this file and its neighbours draw.
func (m *Model) editorClick(msg tea.MouseClickMsg) (tea.Cmd, bool) {
	if m.doc() == nil || msg.Button != tea.MouseLeft {
		return nil, false
	}
	switch {
	case m.in("tabprev", msg):
		m.stepTab(-1)
	case m.in("tabnext", msg):
		m.stepTab(1)
	case m.isGraphQL() && m.in("gqlload", msg):
		m.loadSchema()
	case m.isGraphQL() && m.in("gqldocs", msg):
		m.openDocs()
	case m.in("bulk", msg):
		if _, _, ok := m.tableShape(); ok {
			m.toggleBulk()
			return m.setFocus(focusEditor), true
		}
		return nil, false
	case m.reqTab == "Auth" && m.in("reveal", msg):
		m.formData()
		m.ed.form.reveal = !m.ed.form.reveal
	case m.reqTab == "Auth" && m.in("tokget", msg):
		m.token("oauthToken")
	case m.reqTab == "Auth" && m.in("tokrefresh", msg):
		m.token("oauthRefresh")
	case m.reqTab == "Auth" && m.in("tokclear", msg):
		m.token("oauthClear")
	case m.reqTab == "Auth" && m.in("tokcancel", msg):
		m.token("oauthCancel")
	case m.reqTab == "Auth" && m.tok.link != "" && m.in("toklink", msg):
		return m.copySignIn(), true
	case m.reqTab == "Auth" && m.tok.link != "" && m.in("tokopen", msg):
		m.openSignIn()
	case m.reqTab == "Auth" && m.tok.link != "" && m.in("tokpaste", msg):
		return m.askRedirect(), true
	default:
		if t := m.table(); t != nil {
			c := *m.tabText()
			if t.click(m, msg, &c) {
				cmd := m.setFocus(focusEditor)
				*m.tabText() = c
				m.synced()
				return cmd, true
			}
		}
		if m.isForm() {
			if d := m.formData(); m.ed.form.click(m, d, msg) {
				return m.setFocus(focusEditor), true
			}
		}
		return nil, false
	}
	return nil, true
}

// editorKey takes the keys of the request editor before the program's own.
func (m *Model) editorKey(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	if m.doc() == nil {
		return nil, false
	}
	switch k := msg.String(); k {
	case "ctrl+z":
		m.undo(false)
		return nil, true
	case "alt+z", "ctrl+shift+z":
		m.undo(true)
		return nil, true
	case "alt+,":
		m.stepTab(-1)
		return nil, true
	case "alt+.":
		m.stepTab(1)
		return nil, true
	case "alt+9", "alt+0":
		i := 8
		if k == "alt+0" {
			i = 9
		}
		if t := m.tabs(); i < len(t) {
			m.setTab(t[i])
		}
		return nil, true
	case "alt+e":
		if _, _, ok := m.tableShape(); ok {
			m.toggleBulk()
		}
		return nil, true
	case "f10":
		return m.showCode(), true
	case "alt+s":
		if m.isGraphQL() {
			m.openDocs()
			return nil, true
		}
	case "ctrl+y":
		if m.focus == focusEditor && m.field() != nil && m.ta.HasSelection() {
			m.status = "Copied the selection"
			return tea.SetClipboard(m.ta.SelectedText()), true
		}
	}
	if m.focus != focusEditor {
		return nil, false
	}
	if t := m.table(); t != nil {
		p := m.tabText()
		cmd, used := t.key(msg, p)
		m.synced()
		return cmd, used
	}
	if m.isForm() {
		d := m.formData()
		return m.ed.form.key(m, d, msg)
	}
	return nil, false
}

// editorUpdate takes pastes and cursor blinks for a table or a form.
func (m *Model) editorUpdate(msg tea.Msg) (tea.Cmd, bool) {
	if m.focus != focusEditor || m.doc() == nil {
		return nil, false
	}
	if t := m.table(); t != nil {
		cmd := t.update(msg, m.tabText())
		m.synced()
		return cmd, true
	}
	if m.isForm() {
		d := m.formData()
		return m.ed.form.update(d, msg), true
	}
	return nil, false
}

// editorWheel scrolls a table or a form under the mouse.
func (m *Model) editorWheel(delta int, msg tea.MouseMsg) bool {
	if m.doc() == nil || !m.in("request", msg) {
		return false
	}
	if t := m.table(); t != nil {
		t.wheel(delta, *m.tabText())
		return true
	}
	if m.isForm() {
		d := m.formData()
		m.ed.form.wheel(delta, d)
		return true
	}
	return false
}

// ---------------------------------------------------------------- mouse selection

// editorOrigin is the screen cell of the editor's top left corner.
func (m *Model) editorOrigin() (x, y int) {
	l := m.layout()
	return l.treeW + 2, 3 + l.reqHead() // the header, the tabs and the box's edge above it
}

func (m *Model) beginDrag(ta *textarea.Model, x, y int) {
	ta.BeginSelection(x, y)
	m.ed.dragging = ta
}

func (m *Model) drag(msg tea.MouseMotionMsg) {
	ta := m.ed.dragging
	if ta == nil {
		return
	}
	x, y := m.editorOrigin()
	ta.ExtendSelection(msg.X-x, msg.Y-y)
	*ta, _ = ta.Update(nil) // scrolls to the cursor
}

func (m *Model) endDrag() {
	if m.ed.dragging != nil {
		m.ed.dragging.EndSelection()
		m.ed.dragging = nil
	}
}
