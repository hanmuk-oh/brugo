package tui

import (
	"context"
	"fmt"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/hanmuk-oh/brugo/internal/report"
	"github.com/hanmuk-oh/brugo/internal/runner"
	"github.com/hanmuk-oh/brugo/internal/update"
)

// A load test: the requests are sent once as a run sends them, then resent by several senders
// at once for a while. Only numbers are kept. Nothing goes out before the addresses have
// been shown and agreed to.

const (
	loadOptions = iota
	loadAsk     // the addresses, waiting for a yes
	loadResults // running, or over
)

type loadScreen struct {
	m           *Model
	root, dir   string // dir: the folder or request under load ("" = the collection)
	paths       []string
	concurrency int
	seconds     int

	state   int
	targets []runner.LoadTarget
	prompts map[string]string
	running bool
	stats   runner.LoadStats
	rates   []int // requests in each second so far
	done    runner.LoadDone
	started time.Time
	env     string
	stop    runner.Canceler

	mu    sync.Mutex
	inbox []func()
}

func loadable(method string) bool {
	return !strings.EqualFold(method, "ws") && !strings.EqualFold(method, "grpc")
}

// openLoad shows the load test of a request or a folder ("" = the collection). One that is
// running is shown instead.
func (m *Model) openLoad(rel string) *loadScreen {
	s := m.runState.load
	if s == nil || !s.running {
		last := s
		s = &loadScreen{m: m, root: m.col.Root, dir: rel, concurrency: 10, seconds: 30}
		if last != nil {
			s.concurrency, s.seconds = last.concurrency, last.seconds
		}
		if n := m.node(rel); n != nil && !n.IsDir {
			s.paths = []string{rel}
		} else {
			for _, n := range m.col.Nodes {
				if !n.IsDir && loadable(n.Method) && (rel == "" || strings.HasPrefix(n.Rel, rel+"/")) {
					s.paths = append(s.paths, n.Rel)
				}
			}
		}
		m.runState.load = s
	}
	m.show(s)
	return s
}

func (s *loadScreen) title() string {
	if n := s.m.node(s.dir); n != nil {
		return n.Name
	}
	return s.m.col.Name
}

// seconds as people say them: 45 s, 5 min, 1 min 30 s.
func spanText(seconds int) string {
	switch {
	case seconds < 120:
		return strconv.Itoa(seconds) + " s"
	case seconds%60 == 0:
		return strconv.Itoa(seconds/60) + " min"
	}
	return fmt.Sprintf("%d min %d s", seconds/60, seconds%60)
}

// parseSpan reads "90", "90s", "5m" or "1m30s" as seconds.
func parseSpan(v string) (int, bool) {
	v = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(v)), " ", "")
	v = strings.TrimSuffix(v, "in") // 5min
	if n, err := strconv.Atoi(v); err == nil {
		return n, n > 0
	}
	d, err := time.ParseDuration(v)
	return int(d / time.Second), err == nil && d >= time.Second
}

func (s *loadScreen) plan() runner.LoadPlan {
	return runner.LoadPlan{Paths: s.paths, Load: s.paths, Concurrency: s.concurrency,
		Duration: time.Duration(s.seconds) * time.Second, Prompts: s.prompts}.Limited()
}

func (s *loadScreen) askConcurrency() tea.Cmd {
	return s.m.ask(fmt.Sprintf("Requests at once (1–%d)", runner.MaxLoadConcurrency), strconv.Itoa(s.concurrency), func(v string) {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || n < 1 {
			s.m.status = "Not a number of requests: " + clean(v)
			return
		}
		s.concurrency = min(n, runner.MaxLoadConcurrency)
	})
}

func (s *loadScreen) askSeconds() tea.Cmd {
	return s.m.ask("For how long (seconds, or 5m; 30 min at most)", strconv.Itoa(s.seconds), func(v string) {
		n, ok := parseSpan(v)
		if !ok {
			s.m.status = "Not a length of time: " + clean(v)
			return
		}
		s.seconds = min(n, int(runner.MaxLoadDuration/time.Second))
	})
}

// preview finds where the requests would go and asks. Nothing is sent.
func (s *loadScreen) preview() {
	m := s.m
	switch {
	case s.running:
		return
	case m.running != "" || m.runState.running():
		m.status = "Still sending (Esc cancels)"
		return
	case len(s.paths) == 0:
		m.status = "No requests to load"
		return
	case m.col.Root != s.root:
		m.status = "That load test was of another collection"
		return
	}
	targets, prompts, err := m.eng.LoadTargets(s.plan())
	switch {
	case err != nil:
		m.status = "Couldn't prepare the load test: " + err.Error()
	case len(prompts) > 0:
		m.askValues(prompts, map[string]string{}, func(got map[string]string) {
			s.prompts = got
			s.preview()
		})
	default:
		s.targets, s.state = targets, loadAsk
	}
}

func (s *loadScreen) deliver(f func()) {
	s.mu.Lock()
	s.inbox = append(s.inbox, f)
	first := len(s.inbox) == 1
	s.mu.Unlock()
	if first {
		s.m.post(func() {
			s.mu.Lock()
			todo := s.inbox
			s.inbox = nil
			s.mu.Unlock()
			for _, f := range todo {
				f()
			}
		})
	}
}

func (s *loadScreen) start() {
	m := s.m
	if s.running || m.running != "" || m.runState.running() {
		return
	}
	s.state, s.running = loadResults, true
	s.stats, s.rates, s.done = runner.LoadStats{}, nil, runner.LoadDone{}
	s.started = time.Now()
	s.env = m.env()
	if g := m.global; g != "" {
		s.env = strings.TrimPrefix(s.env+" + global "+g, " + ")
	}
	m.eng.OnServerEvent(nil)
	s.stop = m.eng.RunLoad(s.plan(),
		func(st runner.LoadStats) { s.deliver(func() { s.tick(st) }) },
		func(d runner.LoadDone) { s.deliver(func() { s.finish(d) }) })
}

func (s *loadScreen) tick(st runner.LoadStats) {
	if !s.running {
		return
	}
	s.rates = append(s.rates, st.Requests-s.stats.Requests)
	s.stats = st
}

func (s *loadScreen) finish(d runner.LoadDone) {
	s.running, s.done, s.stats, s.stop = false, d, d.Stats, nil
	s.rates = s.rates[:0]
	for _, p := range d.Series {
		s.rates = append(s.rates, p.Requests)
	}
	if len(d.Prompts) > 0 { // asked for at the preview; a script wants more
		s.done.Error = "values are needed for " + strings.Join(d.Prompts, ", ")
	}
}

func (s *loadScreen) cancel() {
	if s.stop != nil {
		s.stop.Cancel()
	}
}

func (s *loadScreen) saveReport() tea.Cmd {
	m := s.m
	if s.running || s.state != loadResults || s.done.Error != "" || s.done.Stats.Requests == 0 {
		return nil
	}
	return m.askReport(m.col.Name+" load test "+s.started.Format("2006-01-02 1504"), s.writeReport)
}

func (s *loadScreen) writeReport(file string) error {
	known, err := s.m.eng.Call("completions", map[string]any{"path": ""})
	if err != nil {
		return err
	}
	info := report.LoadInfo{Targets: s.targets, Info: report.Info{
		Collection: s.m.col.Name, Environment: s.env, RunBy: report.Who(), Version: update.Current(),
		Started: s.started, Took: s.done.Stats.Elapsed,
	}}
	if s.done.Cancelled {
		info.Note = "stopped early"
	}
	info.Commit, info.Dirty = report.Commit(context.Background(), s.root)
	var page strings.Builder
	if err := report.Load(&page, info, s.done, report.Secrets(known)); err != nil {
		return err
	}
	return os.WriteFile(file, []byte(page.String()), 0o600)
}

func (s *loadScreen) key(msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	switch s.state {
	case loadOptions:
		switch k {
		case "esc", "q":
			s.m.closeScreen()
		case "c":
			return s.askConcurrency()
		case "d":
			return s.askSeconds()
		case "enter", "r":
			s.preview()
		}
	case loadAsk:
		switch k {
		case "y", "enter":
			s.start()
		case "esc", "n", "q":
			s.state = loadOptions
		}
	default:
		switch {
		case k == "esc" || k == "q":
			if s.running {
				s.cancel()
			} else {
				s.m.closeScreen()
			}
		case s.running:
		case k == "r":
			s.preview()
		case k == "o":
			s.state = loadOptions
		case k == "s":
			return s.saveReport()
		}
	}
	return nil
}

func (s *loadScreen) click(msg tea.MouseClickMsg) tea.Cmd {
	for id, k := range map[string]string{"load:close": "close", "load:start": "enter", "load:yes": "y", "load:back": "esc",
		"load:stop": "esc", "load:again": "r", "load:save": "s", "load:options": "o", "load:at-once": "c", "load:for": "d"} {
		if !s.m.in(id, msg) {
			continue
		}
		if k == "close" {
			if !s.running {
				s.m.closeScreen()
			}
			return nil
		}
		return s.key(tea.KeyPressMsg{Code: []rune(k)[0], Text: k})
	}
	return nil
}

func (s *loadScreen) wheel(int)                  {}
func (s *loadScreen) update(tea.Msg) tea.Cmd     { return nil }
func (s *loadScreen) button(id, l string) string { return s.m.z.Mark(id, button.Render(l)) + " " }

// spark draws counts as a row of bars w wide at most, the tallest full height.
func spark(counts []int, w int) string {
	if len(counts) == 0 || w < 1 {
		return ""
	}
	if len(counts) > w { // several seconds to a bar
		per := (len(counts) + w - 1) / w
		var merged []int
		for i := 0; i < len(counts); i += per {
			sum, n := 0, 0
			for _, c := range counts[i:min(i+per, len(counts))] {
				sum, n = sum+c, n+1
			}
			merged = append(merged, sum/n)
		}
		counts = merged
	}
	top := max(slices.Max(counts), 1)
	bars := []rune("▁▂▃▄▅▆▇█")
	var b strings.Builder
	for _, c := range counts {
		b.WriteRune(bars[min(c*len(bars)/top, len(bars)-1)])
	}
	return b.String()
}

func (s *loadScreen) view(w, h int) string {
	out := []string{accent.Render(" Load test · " + clean(s.title()))}
	p := s.plan()
	how := fmt.Sprintf("%d at once for %s", p.Concurrency, spanText(int(p.Duration/time.Second)))
	switch s.state {
	case loadOptions:
		what := fmt.Sprintf("%d requests, one after another", len(s.paths))
		if len(s.paths) == 1 {
			what = clean(path.Base(s.paths[0]))
		}
		out = append(out, "",
			"  Requests   "+what,
			"  "+s.m.z.Mark("load:at-once", fmt.Sprintf("At once    %-8d", s.concurrency)+muted.Render("c")),
			"  "+s.m.z.Mark("load:for", fmt.Sprintf("For        %-8s", spanText(s.seconds))+muted.Render("d")),
			"")
		for _, l := range wrapped("Each request is sent once first, with its scripts. Then they are resent as they went out, "+
			"without scripts, as fast as the server answers. Only numbers are kept.", w-6, 4) {
			out = append(out, "  "+muted.Render(l))
		}
		out = append(out, "", " "+s.button("load:start", "Start Enter")+s.button("load:close", "Close Esc"))
	case loadAsk:
		for _, l := range wrapped("This sends to the addresses below, "+how+", as fast as the server answers. "+
			"Load only servers that are yours to load.", w-6, 4) {
			out = append(out, "  "+l)
		}
		out = append(out, "")
		room := max(h-len(out)-5, 1)
		for i, t := range s.targets {
			if i == room-1 && len(s.targets) > room {
				out = append(out, muted.Render(fmt.Sprintf("    … %d more", len(s.targets)-i)))
				break
			}
			out = append(out, fmt.Sprintf("    %-6s %s", clean(t.Method), clean(t.URL)))
		}
		out = append(out, "", " "+s.button("load:yes", "Send y")+s.button("load:back", "Back Esc"))
	default:
		out = append(out, s.resultLines(w, how)...)
	}
	return box(out, w, h, true)
}

func (s *loadScreen) resultLines(w int, how string) []string {
	st, d := s.stats, s.done
	var out []string
	switch {
	case s.running:
		out = append(out, fmt.Sprintf(" Running… %s of %s", report.Span(st.Elapsed.Truncate(time.Second)), how[strings.Index(how, "for ")+4:]+", "+how[:strings.Index(how, " for ")]))
	case d.Error != "":
		for _, l := range wrapped("Nothing was loaded: "+clean(d.Error), w-4, 3) {
			out = append(out, " "+failText(l))
		}
	case d.Cancelled:
		out = append(out, fmt.Sprintf(" Stopped early after %s, %d at once", report.Span(st.Elapsed), d.Senders))
	default:
		out = append(out, fmt.Sprintf(" Done: %s, %d at once", report.Span(st.Elapsed), d.Senders))
	}
	bar := " "
	if s.running {
		bar += s.button("load:stop", "Stop Esc")
	} else {
		bar += s.button("load:again", "Run again r")
		if d.Error == "" && st.Requests > 0 {
			bar += s.button("load:save", "Save report s")
		}
		bar += s.button("load:options", "Options o") + s.button("load:close", "Close Esc")
	}
	out = append(out, bar, "")
	if d.Error != "" && !s.running {
		return out
	}
	failed := report.Count(st.Failed) + " (" + report.FailedShare(st) + ")"
	if st.Failed > 0 {
		failed = failText(failed)
	}
	row := func(a, av, b, bv string) string { return fmt.Sprintf("  %-10s %-18s %-8s %s", a, av, b, bv) }
	out = append(out,
		row("Requests", report.Count(st.Requests), "Median", report.Millis(st.P50)),
		row("A second", report.Count(int(st.RPS+0.5)), "95%", report.Millis(st.P95)),
		"  "+fmt.Sprintf("%-10s ", "Failed")+pad(failed, 18)+" "+fmt.Sprintf("%-8s %s", "99%", report.Millis(st.P99)),
		row("Received", report.Bytes(st.Bytes), "Slowest", report.Millis(st.Max)))
	if len(s.rates) > 0 {
		out = append(out, "", "  A second, over time (most "+report.Count(slices.Max(s.rates))+")", "  "+accent.Render(spark(s.rates, w-6)))
	}
	if s.running {
		return out
	}
	if len(d.Status) > 0 {
		codes := slices.Sorted(func(yield func(int) bool) {
			for c := range d.Status {
				if !yield(c) {
					return
				}
			}
		})
		var parts []string
		for _, c := range codes {
			parts = append(parts, fmt.Sprintf("%d × %s", c, report.Count(d.Status[c])))
		}
		out = append(out, "", "  Responses  "+strings.Join(parts, "   "))
	}
	for i, e := range d.Errors {
		if i == 3 {
			break
		}
		out = append(out, "  "+failText(report.Count(e.Count)+" × "+cut(clean(e.Text), w-16)))
	}
	return out
}

func init() {
	register(func(m *Model) []command {
		if s := m.runState.load; s != nil && s.running {
			return []command{{title: "Show Load Test", do: func() tea.Cmd { m.show(s); return nil }}}
		}
		target, detail := "", "the collection"
		if n := m.node(m.cur); n != nil && loadable(n.Method) {
			target, detail = m.cur, n.Name
		}
		out := []command{{title: "Load Test…", detail: detail, do: func() tea.Cmd { m.openLoad(target); return nil }}}
		if dir := m.folder(); dir != "" {
			out = append(out, command{title: "Load Test Folder: " + dir, do: func() tea.Cmd { m.openLoad(dir); return nil }})
		}
		return out
	})
}

func failText(s string) string { return lipgloss.NewStyle().Foreground(cFail).Render(s) }
