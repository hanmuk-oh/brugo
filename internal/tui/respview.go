package tui

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/mattn/go-runewidth"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// A response on the whole main area, with search. The request on screen, the history and the
// runner all open their responses in it.

const (
	maxMatches   = 10000
	maxShownBody = 4 << 20
)

var (
	matchOther = lipgloss.NewStyle().Background(lipgloss.Color("#6b5a12")).Foreground(lipgloss.Color("#ffffff"))
	matchHere  = lipgloss.NewStyle().Background(lipgloss.Color("#ff8010")).Foreground(lipgloss.Color("#000000"))
)

// span is the bytes [from, to) of a line.
type span struct{ line, from, to int }

type respScreen struct {
	m          *Model
	back       screen // where Esc leads; nil is the main screen
	rel, title string
	r          *runner.Result
	tab        string

	input   textinput.Model
	finding bool
	matches []span
	cur     int
	jump    bool // bring the current match into view

	lines []string // of the tab
	rows  []span   // lines wrapped to the width
	width int      // the width rows were made for, 0 = make them again
	top   int
	high  int // rows on screen
}

func (m *Model) showResponse(rel string, r *runner.Result, title string, back screen) {
	s := &respScreen{m: m, back: back, rel: rel, r: r, title: title, input: textinput.New()}
	s.input.Prompt = ""
	s.input.SetWidth(24)
	s.setTab("Body")
	m.show(s)
}

// viewResponse opens the response of the request on screen.
func (m *Model) viewResponse() *respScreen {
	r := m.results[m.cur]
	if r == nil || m.running == m.cur {
		m.status = "Send the request first"
		return nil
	}
	m.showResponse(m.cur, r, "Response", nil)
	s, ok := m.screen.(*respScreen)
	if !ok { // a screen with unsaved work asked first
		return nil
	}
	s.setTab(respTabs[m.resTab])
	return s
}

func (m *Model) openSearch() tea.Cmd {
	if s := m.viewResponse(); s != nil {
		return s.find()
	}
	return nil
}

// responseButtons is added to the response pane's tab bar.
func (m *Model) responseButtons() string {
	s := ""
	if m.results[m.cur] != nil {
		s += " " + m.z.Mark("respfind", button.Render("Find"))
	}
	if len(m.history(m.cur)) > 0 {
		s += " " + m.z.Mark("resphistory", button.Render("History"))
	}
	return s
}

func (m *Model) responseClick(msg tea.MouseClickMsg) (tea.Cmd, bool) {
	switch {
	case m.results[m.cur] != nil && m.in("respfind", msg):
		return m.openSearch(), true
	case len(m.history(m.cur)) > 0 && m.in("resphistory", msg):
		return m.openHistory(m.cur), true
	}
	return nil, false
}

func (s *respScreen) tabs() []string {
	t := []string{"Body", "Headers", "Tests", "Request"}
	if s.back == nil && s.m.logs[s.rel] != "" {
		t = append(t, "Log")
	}
	return t
}

// text is what a tab shows, safe to draw.
func (s *respScreen) text() string {
	r := s.r
	var b strings.Builder
	switch s.tab {
	case "Headers":
		for _, h := range r.Headers {
			b.WriteString(h.Key + ": " + h.Value + "\n")
		}
	case "Tests":
		for _, c := range r.Checks {
			mark := "✓ "
			if !c.Pass {
				mark = "✗ "
			}
			b.WriteString(mark + c.Msg + "\n")
		}
		if len(r.Checks) == 0 {
			return "No tests or assertions"
		}
	case "Request":
		b.WriteString(r.Method + " " + r.URL + "\n\n")
		for _, h := range r.ReqHeaders {
			b.WriteString(h.Key + ": " + h.Value + "\n")
		}
		b.WriteString("\n" + r.ReqBody)
	case "Log":
		return clean(cutBody(s.m.logs[s.rel], maxShownBody))
	default:
		if r.Error != "" && r.Status == 0 {
			return clean(r.Error)
		}
		if s.m.binary(r) {
			return fmt.Sprintf("Binary body, %s: press s to save it to a file", size(r.Size))
		}
		return clean(cutBody(r.Body, maxShownBody))
	}
	return clean(strings.TrimSuffix(b.String(), "\n"))
}

func (s *respScreen) setTab(t string) {
	s.tab = t // text() reads it
	s.lines, s.width, s.top = strings.Split(s.text(), "\n"), 0, 0
	s.search()
}

// search finds the query in the tab, ignoring case.
func (s *respScreen) search() {
	s.matches, s.cur, s.jump = nil, 0, false
	q := s.input.Value()
	if !s.finding || q == "" {
		return
	}
	re, err := regexp.Compile("(?i)" + regexp.QuoteMeta(strings.ToValidUTF8(q, "")))
	if err != nil {
		return
	}
	for i, l := range s.lines {
		for _, at := range re.FindAllStringIndex(l, maxMatches-len(s.matches)) {
			s.matches = append(s.matches, span{i, at[0], at[1]})
		}
		if len(s.matches) >= maxMatches {
			break
		}
	}
	s.jump = len(s.matches) > 0
}

func (s *respScreen) step(by int) {
	if n := len(s.matches); n > 0 {
		s.cur, s.jump = (s.cur+by+n)%n, true
	}
}

func (s *respScreen) find() tea.Cmd {
	s.finding = true
	s.input.CursorEnd()
	s.search()
	return s.input.Focus()
}

func (s *respScreen) stopFinding() {
	s.finding, s.matches = false, nil
	s.input.Blur()
}

func (s *respScreen) close() {
	if s.back == nil {
		s.m.screen = nil
		return
	}
	s.m.show(s.back)
}

func (s *respScreen) copy() tea.Cmd {
	return s.m.copyTab(s.tab, s.rel, s.r)
}

func (s *respScreen) key(msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	page := max(s.high-1, 1)
	switch k {
	case "pgup":
		s.top -= page
		return nil
	case "pgdown":
		s.top += page
		return nil
	case "ctrl+f":
		return s.find()
	case "ctrl+y":
		return s.copy()
	}
	if s.finding {
		switch k {
		case "esc":
			s.stopFinding()
		case "enter", "down":
			s.step(1)
		case "up", "shift+enter":
			s.step(-1)
		default:
			return s.update(msg)
		}
		return nil
	}
	switch k {
	case "esc", "q":
		s.close()
	case "/":
		return s.find()
	case "n":
		s.step(1)
	case "N":
		s.step(-1)
	case "up", "k":
		s.top--
	case "down", "j":
		s.top++
	case "space":
		s.top += page
	case "home":
		s.top = 0
	case "end":
		s.top = len(s.rows)
	case "1", "2", "3", "4", "alt+1", "alt+2", "alt+3", "alt+4":
		if t, i := s.tabs(), int(k[len(k)-1]-'1'); i < len(t) {
			s.setTab(t[i])
		}
	case "tab", "right", "shift+tab", "left":
		by := 1
		if k == "shift+tab" || k == "left" {
			by = -1
		}
		t := s.tabs()
		for i := range t {
			if t[i] == s.tab {
				s.setTab(t[(i+by+len(t))%len(t)])
				break
			}
		}
	case "s":
		return s.m.saveBody(s.rel, s.r)
	case "e":
		return s.m.saveExample(s.rel, s.r)
	case "c":
		return s.copy()
	case "o":
		s.m.openBody(s.rel, s.r)
	}
	return nil
}

// update takes what is typed or pasted into the search box.
func (s *respScreen) update(msg tea.Msg) tea.Cmd {
	if !s.finding {
		return nil
	}
	was := s.input.Value()
	var cmd tea.Cmd
	s.input, cmd = s.input.Update(msg)
	if s.input.Value() != was {
		s.search()
	}
	return cmd
}

func (s *respScreen) click(msg tea.MouseClickMsg) tea.Cmd {
	m := s.m
	for i, t := range s.tabs() {
		if m.in("resp:tab:"+strconv.Itoa(i), msg) {
			s.setTab(t)
			return nil
		}
	}
	switch {
	case m.in("resp:find", msg):
		return s.find()
	case m.in("resp:save", msg):
		return m.saveBody(s.rel, s.r)
	case m.in("resp:example", msg):
		return m.saveExample(s.rel, s.r)
	case m.in("resp:copy", msg):
		return s.copy()
	case m.in("resp:open", msg):
		m.openBody(s.rel, s.r)
	case m.in("resp:back", msg):
		s.close()
	case s.finding && m.in("resp:prev", msg):
		s.step(-1)
	case s.finding && m.in("resp:next", msg):
		s.step(1)
	case s.finding && m.in("resp:done", msg):
		s.stopFinding()
	}
	return nil
}

func (s *respScreen) wheel(delta int) { s.top += delta }

// wrap cuts the lines into rows of at most w columns.
func (s *respScreen) wrap(w int) {
	if s.width == w {
		return
	}
	s.width, s.rows, s.jump = w, s.rows[:0], len(s.matches) > 0
	for i, l := range s.lines {
		from, col := 0, 0
		for at := 0; at < len(l); {
			r, n := utf8.DecodeRuneInString(l[at:])
			rw := runewidth.RuneWidth(r)
			if col+rw > w && at > from {
				s.rows = append(s.rows, span{i, from, at})
				from, col = at, 0
			}
			col, at = col+rw, at+n
		}
		s.rows = append(s.rows, span{i, from, len(l)})
	}
}

// row draws one row, tinting the matches in it.
func (s *respScreen) row(r span) string {
	line := s.lines[r.line]
	var b strings.Builder
	at := r.from
	// The first match that ends after the row starts.
	lo, hi := 0, len(s.matches)
	for lo < hi {
		mid := (lo + hi) / 2
		if x := s.matches[mid]; x.line < r.line || x.line == r.line && x.to <= r.from {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	for i := lo; i < len(s.matches); i++ {
		x := s.matches[i]
		if x.line != r.line || x.from >= r.to {
			break
		}
		from, to := max(x.from, r.from), min(x.to, r.to)
		style := matchOther
		if i == s.cur {
			style = matchHere
		}
		b.WriteString(line[at:from])
		b.WriteString(style.Render(line[from:to]))
		at = to
	}
	b.WriteString(line[at:r.to])
	return b.String()
}

func (s *respScreen) view(w, h int) string {
	m, r := s.m, s.r
	s.wrap(max(w-4, 1))

	head, c := strconv.Itoa(r.Status)+" "+clean(r.StatusText), cOK
	if r.Status == 0 {
		head = "No response"
	}
	if r.Status == 0 || r.Status >= 400 {
		c = cFail
	}
	name := s.rel
	if n := m.node(s.rel); n != nil {
		name = n.Name
	}
	status := " " + lipgloss.NewStyle().Foreground(c).Bold(true).Render(head) +
		muted.Render(fmt.Sprintf(" · %.0f ms · %s", r.DurationMs, size(r.Size)))
	if n := len(r.Checks); n > 0 {
		status += fmt.Sprintf(" · %d/%d passed", passedChecks(r.Checks), n)
	}
	status += muted.Render("  " + clean(s.title+" · "+name))

	tabs, at := s.tabs(), 0
	for i, t := range tabs {
		if t == s.tab {
			at = i
		}
	}
	bar := m.tabBar(tabs, at, func(i int) string { return "resp:tab:" + strconv.Itoa(i) })

	actions := " "
	for _, b := range [][2]string{{"resp:find", "Find /"}, {"resp:save", "Save s"}, {"resp:example", "Example e"},
		{"resp:copy", "Copy c"}, {"resp:open", openLabel()}, {"resp:back", "Back Esc"}} {
		actions += m.z.Mark(b[0], button.Render(b[1])) + " "
	}
	find := ""
	if s.finding {
		count := ""
		switch n := len(s.matches); {
		case s.input.Value() == "":
		case n == 0:
			count = "No matches"
		case n == maxMatches:
			count = fmt.Sprintf("%d of %d+", s.cur+1, n)
		default:
			count = fmt.Sprintf("%d of %d", s.cur+1, n)
		}
		find = " Find: " + pad(s.input.View(), 26) + " " + pad(count, 13) + " " +
			m.z.Mark("resp:prev", button.Render("↑")) + " " + m.z.Mark("resp:next", button.Render("↓")) + " " +
			m.z.Mark("resp:done", button.Render("×"))
	}
	out := []string{status, bar, actions, find}

	s.high = max(h-2-len(out), 1)
	if s.jump {
		s.jump = false
		x := s.matches[s.cur]
		for i, r := range s.rows {
			if r.line == x.line && x.from < r.to {
				if i < s.top || i >= s.top+s.high {
					s.top = i - s.high/3
				}
				break
			}
		}
	}
	s.top = max(min(s.top, len(s.rows)-s.high), 0)
	for i := s.top; i < len(s.rows) && i < s.top+s.high; i++ {
		out = append(out, " "+s.row(s.rows[i]))
	}
	return box(out, w, h, true)
}

func init() {
	register(func(m *Model) []command {
		if m.results[m.cur] == nil {
			return nil
		}
		return []command{
			{title: "Search in Response", detail: "^F", do: m.openSearch},
			{title: "Save Response to File…", do: func() tea.Cmd { return m.saveBody(m.cur, m.results[m.cur]) }},
			{title: "Save Response as Example…", do: func() tea.Cmd { return m.saveExample(m.cur, m.results[m.cur]) }},
		}
	})
}
