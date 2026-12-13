package tui

// Devtools: what scripts printed, and the requests that were sent. The engine keeps both and
// bounds them. It opens as a drawer under the request; a window too short for that shows it
// whole.

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

type devScreen struct {
	m       *Model
	network bool
	p       picker
	n       int // entries when last drawn, to follow new ones
	docked  bool
}

// The drawer leaves the request and the response at least dockSpare rows.
const (
	minDock   = 6
	dockSpare = 14
)

func (m *Model) dockRows() int {
	if m.dock == nil || m.h-2-dockSpare < minDock {
		return 0
	}
	return min(max(m.h/3, 8), m.h-2-dockSpare)
}

func (m *Model) openDevtools(network bool) {
	s := &devScreen{m: m, p: picker{id: "dev"}}
	s.tab(network)
	if m.h-2-dockSpare >= minDock {
		s.docked = true
		m.dock, m.dockFocus = s, true
		if u, ok := m.screen.(*devScreen); ok && !u.docked {
			m.screen = nil
		}
		m.relayout()
		return
	}
	m.enterScreen(s)
}

func (m *Model) closeDock() {
	m.dock, m.dockFocus = nil, false
	m.relayout()
}

// toggleDevtools is the F12 key: the drawer opens, or closes.
func (m *Model) toggleDevtools() {
	if m.dock != nil {
		m.closeDock()
		return
	}
	if s, ok := m.screen.(*devScreen); ok && !s.docked {
		m.closeScreen()
		return
	}
	m.openDevtools(false)
}

func (s *devScreen) tab(network bool) {
	s.network, s.n, s.p.at, s.p.top = network, 0, 0, 0
}

// rows are the entries of the tab, one line each.
func (s *devScreen) rows() (int, func(int) string) {
	if s.network {
		net := s.m.eng.Network()
		return len(net), func(i int) string {
			e := net[i]
			c, status := cOK, fmt.Sprint(e.Status)
			if e.Status == 0 {
				c, status = cFail, "ERR"
			} else if e.Status >= 400 {
				c = cFail
			}
			return " " + muted.Render(e.At.Format("15:04:05")) + " " + methodStyle(e.Method).Render(pad(clean(e.Method), 6)) + " " +
				lipgloss.NewStyle().Foreground(c).Render(pad(status, 3)) + " " + muted.Render(fmt.Sprintf("%5.0f ms ", e.DurationMs)) +
				oneLine(e.URL)
		}
	}
	logs, _ := s.m.eng.Console()
	return len(logs), func(i int) string {
		e := logs[i]
		st := muted
		switch e.Level {
		case "error":
			st = lipgloss.NewStyle().Foreground(cFail)
		case "warn":
			st = lipgloss.NewStyle().Foreground(cAccent)
		}
		return " " + muted.Render(e.At.Format("15:04:05")) + " " + st.Render(pad(e.Level, 6)) + " " + oneLine(e.Text)
	}
}

// oneLine is the start of s on one line, without anything that drives the terminal.
func oneLine(s string) string {
	if len(s) > 400 {
		s = strings.ToValidUTF8(s[:400], "") + "…"
	}
	return strings.Join(strings.Fields(clean(s)), " ")
}

func networkDetail(e runner.NetworkEntry) string {
	var b strings.Builder
	head := func(list []runner.Header) {
		for _, h := range list {
			b.WriteString(h.Key + ": " + h.Value + "\n")
		}
	}
	fmt.Fprintf(&b, "%s %s\n%d %s · %.0f ms · %s\n", e.Method, e.URL, e.Status, e.StatusText, e.DurationMs, size(e.Size))
	if e.Error != "" {
		b.WriteString(e.Error + "\n")
	}
	b.WriteString("\n── Request headers ──\n")
	head(e.ReqHeaders)
	if e.ReqBody != "" {
		b.WriteString("\n── Request body ──\n" + e.ReqBody + "\n")
	}
	b.WriteString("\n── Response headers ──\n")
	head(e.Headers)
	if e.Body != "" {
		b.WriteString("\n── Response body ──\n" + e.Body + "\n")
	}
	return clean(b.String())
}

func (s *devScreen) detail() {
	if s.network {
		if net := s.m.eng.Network(); s.p.at >= 0 && s.p.at < len(net) {
			s.m.reader("Request "+net[s.p.at].Rel, networkDetail(net[s.p.at]))
		}
		return
	}
	if logs, _ := s.m.eng.Console(); s.p.at >= 0 && s.p.at < len(logs) {
		e := logs[s.p.at]
		s.m.reader(e.Level+" · "+e.At.Format("15:04:05"), clean(e.Text))
	}
}

func (s *devScreen) buttons() []zbutton {
	name := func(label string, on bool) string {
		if on {
			return "● " + label
		}
		return label
	}
	return []zbutton{
		{"devconsole", name("Console", !s.network), func() tea.Cmd { s.tab(false); return nil }},
		{"devnetwork", name("Network", s.network), func() tea.Cmd { s.tab(true); return nil }},
		{"devclear", "Clear (c)", func() tea.Cmd {
			if s.network {
				s.m.eng.ClearNetwork()
			} else {
				s.m.eng.ClearConsole()
			}
			s.tab(s.network)
			return nil
		}},
		{"devclose", "Close Esc", func() tea.Cmd { s.close(); return nil }},
	}
}

func (s *devScreen) view(w, h int) string {
	n, row := s.rows()
	if s.p.at >= s.n-1 {
		s.p.at = max(n-1, 0) // following the newest
	}
	s.n = n
	noun := "entries"
	if n == 1 {
		noun = "entry"
	}
	count := muted.Render(fmt.Sprintf("  %d %s · Tab switches · Enter shows one", n, noun))
	out := []string{accent.Render(" Devtools") + count, s.m.zoneButtons(s.buttons())}
	focused := true
	if s.docked { // one line of head: the drawer is short
		out, focused = []string{s.m.zoneButtons(s.buttons()) + count}, s.m.dockFocus
	}
	if n == 0 {
		out = append(out, muted.Render(" Nothing yet: send a request"))
	} else {
		out = append(out, s.p.view(s.m, n, w-2, max(h-2-len(out), 1), row)...)
	}
	return box(out, w, h, focused)
}

func (s *devScreen) close() {
	if s.docked {
		s.m.closeDock()
		return
	}
	s.m.closeScreen()
}

func (s *devScreen) key(msg tea.KeyPressMsg) tea.Cmd {
	n, _ := s.rows()
	switch k := msg.String(); k {
	case "esc", "q":
		s.close()
	case "tab", "shift+tab", "left", "right":
		s.tab(!s.network)
	case "1", "2", "alt+1", "alt+2":
		s.tab(k[len(k)-1] == '2')
	case "c":
		return s.buttons()[2].do()
	case "enter":
		s.detail()
	default:
		s.p.key(k, n)
	}
	return nil
}

func (s *devScreen) click(msg tea.MouseClickMsg) tea.Cmd {
	if cmd, ok := s.m.zoneClick(s.buttons(), msg); ok {
		return cmd
	}
	n, _ := s.rows()
	if _, ok := s.p.click(s.m, msg, n); ok {
		s.detail()
	}
	return nil
}

func (s *devScreen) wheel(delta int) {
	n, _ := s.rows()
	s.p.wheel(delta, n)
}

func (s *devScreen) update(tea.Msg) tea.Cmd { return nil }

func init() {
	register(func(m *Model) []command {
		open := func(network bool) func() tea.Cmd {
			return func() tea.Cmd { m.openDevtools(network); return nil }
		}
		return []command{
			{title: "Devtools: Console", detail: "script output", do: open(false)},
			{title: "Devtools: Network", detail: "requests sent", do: open(true)},
		}
	})
}
