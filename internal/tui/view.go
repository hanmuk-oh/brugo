package tui

import (
	"fmt"
	"image/color"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// The colours of the desktop app's dark theme (gui/ui/theme.go), which follow the app icon.
var (
	cAccent color.Color = lipgloss.Color("#9d72ff")
	cLine   color.Color = lipgloss.Color("#3a365a")
	cMuted  color.Color = lipgloss.Color("#a6a2c3")
	cOK     color.Color = lipgloss.Color("#3fd08a")
	cFail   color.Color = lipgloss.Color("#ff7069")
	cPut    color.Color = lipgloss.Color("#6aadff")
	cWarn   color.Color = lipgloss.Color("#f2c14e")
	// text on the accent
	cOnAccent color.Color = lipgloss.Color("#130c38")

	muted  = lipgloss.NewStyle().Foreground(cMuted)
	accent = lipgloss.NewStyle().Foreground(cAccent).Bold(true)
	chosen = lipgloss.NewStyle().Reverse(true)
	button = lipgloss.NewStyle().Background(lipgloss.Color("#302c54")).Foreground(lipgloss.Color("#e8e4fb")).Padding(0, 1)
)

// clean strips what a file or a server could use to drive the terminal.
func clean(s string) string {
	s = strings.ReplaceAll(ansi.Strip(s), "\r\n", "\n")
	s = strings.ReplaceAll(s, "\t", "  ")
	return strings.Map(func(r rune) rune {
		if r != '\n' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

func methodStyle(m string) lipgloss.Style {
	c := cWarn
	switch strings.ToUpper(m) {
	case "GET":
		c = cOK
	case "DELETE":
		c = cFail
	case "PUT", "PATCH":
		c = cPut
	}
	return lipgloss.NewStyle().Foreground(c).Bold(true)
}

func stripped(s string) string { return ansi.Strip(s) }

// cut shortens s to w columns; pad also fills it up to them.
func cut(s string, w int) string { return ansi.Truncate(s, max(w, 0), "…") }
func pad(s string, w int) string {
	s = cut(s, w)
	return s + strings.Repeat(" ", max(w-lipgloss.Width(s), 0))
}

// padded is box with a column of space inside each side; its lines are w-4 wide. The tree,
// the request, the response and the settings use it, so their text lines up.
func padded(lines []string, w, h int, focused bool) string {
	out := make([]string, len(lines))
	for i, s := range lines {
		out[i] = " " + cut(s, w-4)
	}
	return box(out, w, h, focused)
}

// box is a bordered area of exactly w×h cells holding the given lines.
func box(lines []string, w, h int, focused bool) string {
	edge := cLine
	if focused {
		edge = cAccent
	}
	b := lipgloss.NewStyle().Foreground(edge)
	in := w - 2
	out := []string{b.Render("╭" + strings.Repeat("─", in) + "╮")}
	for i := range h - 2 {
		s := ""
		if i < len(lines) {
			s = lines[i]
		}
		out = append(out, b.Render("│")+pad(s, in)+b.Render("│"))
	}
	return strings.Join(append(out, b.Render("╰"+strings.Repeat("─", in)+"╯")), "\n")
}

// treeRows leaves room for the title, the ticked filters and the New button.
func (m *Model) treeRows() int { return m.layout().mainH - 2 - 2 - m.filterLines() }

func (m *Model) resize(w, h int) {
	m.w, m.h = w, h
	l := m.layout()
	in := l.reqW - 4
	if l.narrowReq() {
		m.url.SetWidth(max(in-10, 8))
	} else {
		m.url.SetWidth(max(in-40, 10))
	}
	m.ta.SetWidth(in)
	m.ta.SetHeight(max(l.reqH-2-l.reqHead(), 1))
	m.resp.SetWidth(l.respW - 4)
	m.resp.SetHeight(max(l.respH-2-l.respHead(), 1))
	if sz, ok := m.screen.(interface{ resize(w, h int) }); ok {
		w, h, _ := m.screenSize(m.screen, l)
		sz.resize(w, h)
	}
}

func (m *Model) showResult() {
	m.resp.SetContent(m.resultText())
	m.resp.GotoTop()
}

func (m *Model) resultText() string {
	if m.running == m.cur && m.cur != "" {
		if len(m.sse[m.cur]) > 0 {
			return m.eventsText(m.cur)
		}
		return muted.Render("Sending… (Esc cancels)")
	}
	r := m.results[m.cur]
	if respTabs[m.resTab] == "Log" {
		if s := m.logs[m.cur]; s != "" {
			return limit(clean(s))
		}
		return muted.Render("No log")
	}
	if r == nil {
		return muted.Render("Press s or ^R to send")
	}
	switch respTabs[m.resTab] {
	case "Headers":
		var out []string
		for _, h := range r.Headers {
			out = append(out, accent.Render(clean(h.Key))+": "+clean(h.Value))
		}
		return strings.Join(out, "\n")
	case "Tests":
		var out []string
		for _, c := range r.Checks {
			mark := lipgloss.NewStyle().Foreground(cOK).Render("✓ ")
			if !c.Pass {
				mark = lipgloss.NewStyle().Foreground(cFail).Render("✗ ")
			}
			out = append(out, mark+clean(c.Msg))
		}
		if len(out) == 0 {
			return muted.Render("No tests or assertions")
		}
		return strings.Join(out, "\n")
	}
	if r.Error != "" && r.Status == 0 {
		return lipgloss.NewStyle().Foreground(cFail).Render(clean(r.Error)) + m.unsetHint(r.URL)
	}
	if len(m.sse[m.cur]) > 0 {
		return m.eventsText(m.cur)
	}
	if m.binary(r) { // its characters would only be noise
		kind := ""
		b, _ := m.bytesOf(r)
		if t := mediaType(r, b); t != "" {
			kind = clean(t) + " · "
		}
		return "Binary body · " + kind + size(r.Size) + "\n\n" +
			muted.Render("^P then \"Open Response in External Program\"\n^P then \"Save Response to File…\"")
	}
	return limit(clean(r.Body))
}

var variable = regexp.MustCompile(`\{\{[^{}]+\}\}`)

// unsetHint explains a request that failed with a variable still in its URL.
func (m *Model) unsetHint(url string) string {
	v := variable.FindString(url)
	if v == "" {
		return ""
	}
	why := "check the environment (F4 changes it)"
	if m.env() == "" && len(m.col.Envs) > 0 {
		why = "no environment is selected (F4 picks one)"
	}
	return "\n\n" + accent.Render(clean(v)+" has no value") + ": " + why
}

// limit keeps what is drawn small: the first lines, none of them endless.
func limit(s string) string {
	var out []string
	for i := 0; s != ""; i++ {
		if i == lineBudget {
			out = append(out, muted.Render("… cut here; ^Y copies the whole body"))
			break
		}
		line, rest, _ := strings.Cut(s, "\n")
		if len(line) > 4000 {
			line = strings.ToValidUTF8(line[:4000], "") + " …"
		}
		out, s = append(out, line), rest
	}
	return strings.Join(out, "\n")
}

func size(n int) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return strconv.Itoa(n) + " B"
}

func (m *Model) statusLine() string {
	r := m.results[m.cur]
	if r == nil {
		return muted.Render("Response")
	}
	c := cOK
	if r.Status == 0 || r.Status >= 400 {
		c = cFail
	}
	head := strconv.Itoa(r.Status) + " " + clean(r.StatusText)
	if r.Status == 0 {
		head = "No response"
	}
	s := lipgloss.NewStyle().Foreground(c).Bold(true).Render(head) +
		muted.Render(fmt.Sprintf(" · %.0f ms · %s", r.DurationMs, size(r.Size)))
	passed := 0
	for _, c := range r.Checks {
		if c.Pass {
			passed++
		}
	}
	if n := len(r.Checks); n > 0 {
		c := cOK
		if passed < n {
			c = cFail
		}
		s += " · " + lipgloss.NewStyle().Foreground(c).Render(fmt.Sprintf("%d/%d passed", passed, n))
	}
	return s
}

func (m *Model) tree(l layout) string {
	vis, rows := m.visible(), m.treeRows()
	for i, n := range vis { // keep the cursor on screen when it was moved by keyboard
		if n.Rel == m.sel && m.focus == focusTree && m.dragged == nil {
			m.treeTop = min(max(m.treeTop, i-rows+1), i)
		}
	}
	m.treeTop = max(min(m.treeTop, len(vis)-rows), 0)
	funnel := m.filterButton()
	name := accent.Render(cut(clean(m.col.Name), l.treeW-7-lipgloss.Width(m.dropMark(""))-lipgloss.Width(funnel)))
	if m.settingsDirty("") {
		name += accent.Render(" ●")
	}
	if m.pane != nil && m.pane.rel == "" {
		name = chosen.Render(ansi.Strip(name))
	}
	// The name opens the collection's settings, the ▾ switches collections.
	title := m.z.Mark("colname", name) + m.z.Mark("colswitch", muted.Render(" ▾")) + m.dropMark("")
	title += strings.Repeat(" ", max(l.treeW-4-lipgloss.Width(name)-2-lipgloss.Width(m.dropMark(""))-lipgloss.Width(funnel), 1)) + funnel
	out := []string{title}
	head := 1 + m.filterLines()
	if head > 1 {
		out = append(out, m.filterLine(l.treeW-4))
	}
	for i := m.treeTop; i < len(vis) && i < m.treeTop+rows; i++ {
		n := vis[i]
		s := strings.Repeat("  ", n.Depth)
		if n.IsDir {
			arrow := "▾ "
			if m.collapsed[n.Rel] {
				arrow = "▸ "
			}
			s += arrow + clean(n.Name)
		} else {
			method := strings.ToUpper(n.Method)
			if len(method) > 4 {
				method = method[:3]
			}
			s += methodStyle(n.Method).Render(method) + " " + clean(n.Name)
		}
		if d := m.docs[n.Rel]; (d != nil && d.dirty()) || (n.IsDir && m.settingsDirty(n.Rel)) {
			s += accent.Render(" ●")
		}
		// The tags take what the name leaves, short of the menu's mark.
		if note, room := m.tagNote(n.Rel), l.treeW-7-lipgloss.Width(s); !n.IsDir && note != "" && room >= 4 {
			s += " " + muted.Render(cut(note, room))
		}
		if mark := m.dropMark(n.Rel); mark != "" {
			s = pad(s, l.treeW-4-lipgloss.Width(mark)) + mark
		} else if n.Rel == m.sel { // the ⋯ opens the same menu as a right click
			s = chosen.Render(ansi.Strip(pad(s, l.treeW-6))) + m.z.Mark("more", chosen.Render("⋯ "))
		} else {
			s = pad(s, l.treeW-4)
		}
		out = append(out, m.z.Mark("row:"+strconv.Itoa(i), s))
	}
	for len(out) < rows+head {
		out = append(out, "")
	}
	out = append(out, m.z.Mark("new", button.Render("+ New request")))
	return m.z.Mark("tree", padded(out, l.treeW, l.mainH, m.focus == focusTree))
}

func (m *Model) tabBar(names []string, at int, id func(int) string) string {
	var out []string
	for i, n := range names {
		s := muted.Render(n)
		if i == at {
			s = accent.Underline(true).Render(n)
		}
		out = append(out, m.z.Mark(id(i), s))
	}
	return " " + strings.Join(out, "  ")
}

func (m *Model) request(l layout) string {
	focused := m.focus == focusURL || m.focus == focusEditor
	d := m.doc()
	if d == nil {
		return box([]string{"", muted.Render(" Select a request, or press n to create one")}, l.reqW, l.reqH, false)
	}
	in := l.reqW - 4
	sendLabel := "Send ^R"
	if m.running != "" {
		sendLabel = "Cancel"
	}
	method := d.f.Method
	if m.isStream(m.cur) {
		method, sendLabel = strings.ToUpper(m.node(m.cur).Method), "Connect ^R"
	}
	save := "Save"
	if d.dirty() {
		save = "Save ●"
	}
	right := m.z.Mark("send", button.Background(cAccent).Foreground(cOnAccent).Render(sendLabel)) + " " +
		m.z.Mark("save", button.Render(save))
	if d.dirty() {
		right += " " + m.z.Mark("discard", button.Render("Discard"))
	}
	left := m.z.Mark("method", methodStyle(method).Render(pad(method, 7))) + " "

	at := 0
	tabs := m.tabs()
	for i, t := range tabs {
		if t == m.reqTab {
			at = i
		}
	}
	// The URL takes all the line the method and the buttons leave it.
	room := in - lipgloss.Width(left)
	if !l.narrowReq() {
		room -= lipgloss.Width(right) + 1
	}
	if w := max(room-1, 8); w != m.url.Width() {
		m.url.SetWidth(w)
		m.url.SetCursor(m.url.Position()) // scrolls again
	}
	url := m.url
	if m.focus != focusURL {
		url.SetCursor(0)
	}
	var head []string
	if l.narrowReq() {
		head = []string{left + m.z.Mark("url", pad(url.View(), in-lipgloss.Width(left))), right, m.tabStrip(tabs, at, in), m.infoLine()}
	} else {
		top := left + m.z.Mark("url", pad(url.View(), in-lipgloss.Width(left)-lipgloss.Width(right)-1)) + " " + right
		head = []string{top, m.tabStrip(tabs, at, in), m.infoLine()}
	}
	content := append(head, m.editorLines(in, m.ta.Height())...)
	return m.z.Mark("request", padded(content, l.reqW, l.reqH, focused))
}

func (m *Model) response(l layout) string {
	bar := m.tabBar(respTabs, m.resTab, func(i int) string { return "res:" + strconv.Itoa(i) })
	buttons := ""
	if m.results[m.cur] != nil {
		buttons = m.z.Mark("copy", button.Render("Copy ^Y"))
	}
	buttons += m.responseButtons()
	head := []string{m.statusLine()}
	if l.narrowResp() {
		head = append(head, strings.TrimPrefix(bar, " "), strings.TrimPrefix(buttons, " "))
	} else {
		if m.results[m.cur] != nil {
			bar += "   "
		}
		head = append(head, strings.TrimPrefix(bar, " ")+buttons)
	}
	content := append(head, strings.Split(m.resp.View(), "\n")...)
	return m.z.Mark("response", padded(content, l.respW, l.respH, m.focus == focusResp))
}

func (m *Model) dialog() string {
	md := m.modal
	w := min(max(lipgloss.Width(md.title)+4, 44), m.w)
	var out []string
	for _, l := range wrapped(md.title, w-2, 8) { // a long question is read whole
		out = append(out, accent.Render(l))
	}
	out = append(out, "")
	switch {
	case md.menu != nil:
		for i, it := range md.menu {
			s := pad(" "+it.label, 30)
			if i == md.at {
				s = chosen.Render(s)
			}
			out = append(out, m.z.Mark("menu:"+strconv.Itoa(i), s))
		}
	case md.input:
		out = append(out, m.modalInput.View(), "",
			m.z.Mark("ok", button.Render("OK ⏎"))+" "+m.z.Mark("cancel", button.Render("Cancel Esc")))
	case md.yes != "":
		out = append(out, m.z.Mark("ok", button.Render(md.yes+" ⏎"))+" "+m.z.Mark("cancel", button.Render("Cancel Esc")))
	default:
		out = append(out, m.z.Mark("ok", button.Render("Yes (y)"))+" "+m.z.Mark("cancel", button.Render("No (n)")))
	}
	return m.z.Mark("modal", box(out, w, len(out)+2, true))
}

// render is the whole screen.
func (m *Model) render() string {
	l := m.layout()
	env := m.env()
	if env == "" {
		env = "no environment"
	}
	title := " " + m.z.Mark("palette", button.Render("≡")) + accent.Render(" brugo ")
	global := m.global
	if global == "" {
		global = "none"
	}
	right := m.z.Mark("dotenv", button.Render(".env")) + " " +
		m.z.Mark("global", button.Render("global: "+cut(clean(global), 16)+" ▾")) + " " +
		m.z.Mark("env", button.Render("env: "+cut(clean(env), 20)+" ▾"))
	if git := m.z.Mark("git", button.Render("git")); lipgloss.Width(title+git+right)+3 < l.treeW+l.rightW {
		right = git + " " + right
	}
	header := title + strings.Repeat(" ", max(l.treeW+l.rightW-lipgloss.Width(title)-lipgloss.Width(right)-1, 1)) + right

	var main string
	var sw, sh int
	var float bool
	if m.screen != nil {
		sw, sh, float = m.screenSize(m.screen, l)
	}
	if m.screen != nil && !float {
		main = m.screen.view(sw, sh)
	} else {
		// While the drawer or a window has the keys, nothing under it looks focused.
		had := m.focus
		if m.dockFocus || float {
			m.focus = focusCount
		}
		right := ""
		if m.pane != nil {
			right = m.pane.view(l.rightW, l.mainH)
		} else {
			right = m.pageBar(l.rightW) + "\n" + l.join(m.request(l), m.response(l))
		}
		main = lipgloss.JoinHorizontal(lipgloss.Top, m.tree(l), right)
		m.focus = had
		if float {
			main = splice(dim(main), floatX, floatY, m.screen.view(sw, sh))
		}
	}
	if l.dockH > 0 {
		main += "\n" + m.z.Mark("dock", m.dock.view(l.treeW+l.rightW, l.dockH))
	}
	foot := m.status
	if foot == "" {
		foot = m.hints()
	}
	full := header + "\n" + main + "\n" + m.footer(foot, l.treeW+l.rightW)
	if m.modal != nil { // a dialog sits on top; the screen stays visible around it
		d := m.dialog()
		full = splice(full, max((m.w-lipgloss.Width(d))/2, 0), max((l.mainH-lipgloss.Height(d))/2, 1), d)
	}
	full = m.filterWindow(full)
	out := m.overlay(m.z.Scan(full))
	out = m.completionView(out)
	if m.pal != nil {
		out = m.paletteView(out)
	}
	return out
}

func (m *Model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	return v
}

// hints are the shortcuts that matter for what is selected, the most useful first: a narrow
// window cuts the end.
func (m *Model) hints() string {
	var keys []string
	n := m.node(m.sel)
	switch {
	case m.dockFocus:
		keys = []string{"Tab console/network", "Enter detail", "c clear", "Alt+↑ back", "Esc close"}
	case m.screen != nil: // screens show their own keys
		keys = []string{"Esc close", "F12 dev tools"}
	case m.pane != nil && m.focus != focusTree:
		keys = []string{"^S save", "^R run", "Alt+1-8 tabs", "Esc tree"}
	case m.focus == focusURL:
		keys = []string{"^R send", "^S save", "Alt+M method", "^Space complete", "Esc tree"}
	case m.focus == focusEditor:
		keys = []string{"^R send", "^S save", "^O editor", "^Space complete", "^Z undo", "Esc tree"}
	case m.focus == focusResp && m.pane == nil:
		keys = []string{"1-4 tabs", "/ find", "y copy", "i history", "s send", "Tab focus", "? keys"}
	case m.pane != nil && m.pane.rel == "":
		keys = []string{"s run collection", "n new request", "N folder", "? keys"}
	case m.pane != nil || n != nil && n.IsDir:
		keys = []string{"s run folder", "n new request", "N folder", "r rename", "d delete", "? keys"}
	default:
		keys = []string{"s send", "n new", "r rename", "d delete", "/ search", "e env", "? keys"}
	}
	return strings.Join(append(keys, "^P palette", "^Q quit"), "  ")
}
