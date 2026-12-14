package tui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// The responses each request has had since brugo started.

const (
	maxSentPerRequest = 20
	maxSentBody       = 512 << 10 // body bytes kept per response
	maxSentBytes      = 16 << 20  // and over all of them
	maxSentEntries    = 500
)

// taskState is what the runner, the history and the response tools keep on the model.
type taskState struct {
	hist  map[string][]*sentResponse // collection root + request, oldest first
	seq   int
	exact exactBody
	run   *runScreen
	load  *loadScreen
}

type sentResponse struct {
	seq int
	at  time.Time
	r   *runner.Result
}

func (m *Model) sentKey(rel string) string { return m.col.Root + "\x00" + rel }

func (m *Model) history(rel string) []*sentResponse { return m.runState.hist[m.sentKey(rel)] }

// cutBody shortens a body to n bytes, saying so.
func cutBody(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + cutMark
}

const cutMark = "\n… (cut: send again for the whole body)"

// record keeps a copy of a response, without its bytes.
func (m *Model) record(rel string, r *runner.Result) {
	if r.Skipped {
		return
	}
	c := *r
	c.Bytes, c.Raw = nil, ""
	c.Body, c.ReqBody = cutBody(c.Body, maxSentBody), cutBody(c.ReqBody, 16<<10)
	at := r.Started
	if at.IsZero() {
		at = time.Now()
	}
	st := &m.runState
	if st.hist == nil {
		st.hist = map[string][]*sentResponse{}
	}
	st.seq++
	k := m.sentKey(rel)
	l := append(st.hist[k], &sentResponse{st.seq, at, &c})
	st.hist[k] = slices.Delete(l, 0, max(len(l)-maxSentPerRequest, 0))
	st.trim()
}

// trim drops the oldest responses until what is left is within the budget.
func (st *taskState) trim() {
	for {
		bytes, n, oldest := 0, 0, ""
		for k, l := range st.hist {
			for _, e := range l {
				bytes += len(e.r.Body) + len(e.r.ReqBody)
				n++
			}
			if oldest == "" || l[0].seq < st.hist[oldest][0].seq {
				oldest = k
			}
		}
		if bytes <= maxSentBytes && n <= maxSentEntries {
			return
		}
		if l := st.hist[oldest]; len(l) > 1 {
			st.hist[oldest] = slices.Delete(l, 0, 1)
		} else {
			delete(st.hist, oldest)
		}
	}
}

// moveHistory follows a renamed request or folder; dropHistory forgets a deleted one.
func (m *Model) moveHistory(from, to string) {
	root := m.sentKey("")
	for k, l := range m.runState.hist {
		if rel := strings.TrimPrefix(k, root); rel != k && under(rel, from) {
			delete(m.runState.hist, k)
			m.runState.hist[root+to+strings.TrimPrefix(rel, from)] = l
		}
	}
}

func (m *Model) dropHistory(rel string) {
	root := m.sentKey("")
	for k := range m.runState.hist {
		if r := strings.TrimPrefix(k, root); r != k && under(r, rel) {
			delete(m.runState.hist, k)
		}
	}
}

// ---------------------------------------------------------------- the screen

type sentScreen struct {
	m    *Model
	rel  string
	list picker
}

func (m *Model) openHistory(rel string) tea.Cmd {
	if n := m.node(rel); n == nil || n.IsDir {
		m.status = "Select a request to see its history"
		return nil
	}
	m.show(&sentScreen{m: m, rel: rel, list: picker{id: "sent:"}})
	return nil
}

// entries are the responses, newest first.
func (s *sentScreen) entries() []*sentResponse {
	l := slices.Clone(s.m.history(s.rel))
	slices.Reverse(l)
	return l
}

func (s *sentScreen) open(i int) {
	l := s.entries()
	if i < 0 || i >= len(l) {
		return
	}
	title := "Response of " + l[i].at.Format("15:04:05")
	if i == 0 {
		title = "Latest response"
	}
	s.m.showResponse(s.rel, l[i].r, title, s)
}

func (s *sentScreen) clear() {
	if len(s.m.history(s.rel)) > 0 {
		s.m.confirm("Clear the history of this request?", func() tea.Cmd { s.m.dropHistory(s.rel); return nil })
	}
}

func (s *sentScreen) key(msg tea.KeyPressMsg) tea.Cmd {
	switch k := msg.String(); k {
	case "esc", "f9", "q":
		s.m.closeScreen()
	case "enter":
		s.open(s.list.at)
	case "x", "delete":
		s.clear()
	default:
		s.list.key(k, len(s.m.history(s.rel)))
	}
	return nil
}

func (s *sentScreen) click(msg tea.MouseClickMsg) tea.Cmd {
	switch {
	case s.m.in("sentclear", msg):
		s.clear()
	case s.m.in("sentclose", msg):
		s.m.closeScreen()
	default:
		if i, ok := s.list.click(s.m, msg, len(s.m.history(s.rel))); ok {
			s.open(i)
		}
	}
	return nil
}

func (s *sentScreen) wheel(delta int)        { s.list.wheel(delta/3, len(s.m.history(s.rel))) }
func (s *sentScreen) update(tea.Msg) tea.Cmd { return nil }

func (s *sentScreen) view(w, h int) string {
	m, l := s.m, s.entries()
	name := s.rel
	if n := m.node(s.rel); n != nil {
		name = n.Name
	}
	out := []string{
		accent.Render(" History · " + clean(name)),
		" " + m.z.Mark("sentclear", button.Render("Clear x")) + " " + m.z.Mark("sentclose", button.Render("Close Esc")) +
			muted.Render("  Enter opens a response"),
		"",
	}
	rows := s.list.view(m, len(l), w-2, h-2-len(out), func(i int) string {
		e := l[i]
		head, c := strconv.Itoa(e.r.Status)+" "+clean(e.r.StatusText), cOK
		if e.r.Status == 0 {
			head = "No response"
		}
		if e.r.Status == 0 || e.r.Status >= 400 {
			c = cFail
		}
		line := " " + e.at.Format("15:04:05") + "  " + pad(lipgloss.NewStyle().Foreground(c).Bold(true).Render(head), 22) +
			muted.Render(fmt.Sprintf("%7.0f ms %10s", e.r.DurationMs, size(e.r.Size)))
		if n := len(e.r.Checks); n > 0 {
			line += fmt.Sprintf("  %d/%d", passedChecks(e.r.Checks), n)
		}
		if i == 0 {
			line += accent.Render("  latest")
		}
		return line
	})
	if len(l) == 0 {
		rows[0] = muted.Render(" No responses for this request since brugo started")
	}
	return box(append(out, rows...), w, h, true)
}

func passedChecks(cs []runner.Check) int {
	n := 0
	for _, c := range cs {
		if c.Pass {
			n++
		}
	}
	return n
}

func init() {
	register(func(m *Model) []command {
		if n := m.node(m.sel); n == nil || n.IsDir {
			return nil
		}
		rel := m.sel
		return []command{{title: "Response History", detail: "F9", do: func() tea.Cmd { return m.openHistory(rel) }}}
	})
}
