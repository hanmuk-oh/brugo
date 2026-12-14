package tui

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// The runner: pick how to run a folder or the collection, watch it, open its results.

const (
	maxIterations = 1000
	maxDelayMs    = 600_000
	maxNotRun     = 2000      // "not run" rows added after a run that stopped early
	maxRunBody    = 256 << 10 // body bytes kept per result
	maxRunBytes   = 16 << 20  // and over a whole run
)

const (
	tagAny = iota
	tagInclude
	tagExclude
)

// The fixed rows of the options; the tags follow.
const (
	optRun = iota
	optDelay
	optIterations
	optBail
	optSubfolders
	optTags
)

type runRow struct {
	rel, name, method string
	iteration, slot   int
	order             []int
	result            *runner.Result // nil while in flight
}

type runScreen struct {
	m         *Model
	root, dir string

	delay, iterations int
	bail, subfolders  bool
	tags              map[string][]string // by request
	tagNames          []string
	tagState          map[string]int
	options           picker

	results    bool // showing the results rather than the options
	plan       runner.Plan
	rows       []*runRow
	list       picker
	failedOnly bool
	running    bool
	summary    string
	kept       int // body bytes held
	started    time.Time
	took       time.Duration
	env, note  string // for the report: what was run against, why it stopped early
	stop       runner.Canceler

	mu    sync.Mutex
	inbox []func() // what the engine reported and the UI hasn't taken yet
}

func (t *taskState) running() bool {
	return t.run != nil && t.run.running || t.load != nil && t.load.running
}

// openRunner shows the options for running a folder ("" = the collection). A run in progress
// is shown instead.
func (m *Model) openRunner(dir string) tea.Cmd {
	s := m.runState.run
	if s == nil || !s.running {
		last := s
		s = &runScreen{m: m, root: m.col.Root, dir: dir, iterations: 1, subfolders: true, tagState: map[string]int{},
			options: picker{id: "runopt:"}, list: picker{id: "runrow:"}}
		if last != nil { // settings carry over
			s.delay, s.iterations, s.bail, s.subfolders, s.tagState = last.delay, last.iterations, last.bail, last.subfolders, last.tagState
		}
		tags, err := m.eng.Tags()
		if err != nil {
			m.status = "Couldn't read the tags: " + err.Error()
		}
		s.tags = tags
		for _, rel := range s.requests(true) {
			s.tagNames = append(s.tagNames, tags[rel]...)
		}
		slices.Sort(s.tagNames)
		s.tagNames = slices.Compact(s.tagNames)
		m.runState.run = s
	}
	m.show(s)
	return nil
}

// requests are those under the folder that a run can send, in tree order.
func (s *runScreen) requests(subfolders bool) []string {
	var out []string
	for _, n := range s.m.col.Nodes {
		parent := path.Dir(n.Rel)
		if parent == "." {
			parent = ""
		}
		if n.IsDir || strings.EqualFold(n.Method, "ws") || strings.EqualFold(n.Method, "grpc") ||
			s.dir != "" && !strings.HasPrefix(n.Rel, s.dir+"/") || !subfolders && parent != s.dir {
			continue
		}
		out = append(out, n.Rel)
	}
	return out
}

// passesTags is bru's --tags / --exclude-tags rule.
func (s *runScreen) passesTags(rel string) bool {
	wanted, has := false, false
	for _, t := range s.tagNames {
		mine := slices.Contains(s.tags[rel], t)
		switch s.tagState[t] {
		case tagInclude:
			wanted, has = true, has || mine
		case tagExclude:
			if mine {
				return false
			}
		}
	}
	return !wanted || has
}

func (s *runScreen) chosen() []string {
	out := slices.DeleteFunc(s.requests(s.subfolders), func(rel string) bool { return !s.passesTags(rel) })
	return runner.Arrange(out, s.m.cfg.Parallel[s.root])
}

func (s *runScreen) title() string {
	if n := s.m.node(s.dir); n != nil {
		return n.Name
	}
	return s.m.col.Name
}

func (s *runScreen) start(paths []string) {
	m := s.m
	switch {
	case s.running:
	case m.running != "":
		m.status = "Still sending (Esc cancels)"
	case len(paths) == 0:
		m.status = "No requests to run"
	default:
		s.run(runner.Plan{Paths: paths, Delay: time.Duration(s.delay) * time.Millisecond, Iterations: s.iterations,
			StopOnFail: s.bail, Parallel: m.cfg.Parallel[s.root], Concurrency: m.cfg.Concurrency})
	}
}

// deliver hands what the engine reports to the UI goroutine. Only one message is ever waiting,
// so a fast run can't fill the queue and stall the engine.
func (s *runScreen) deliver(f func()) {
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

func (s *runScreen) run(p runner.Plan) {
	s.plan, s.rows, s.kept, s.summary = p, nil, 0, ""
	s.started, s.took, s.note = time.Now(), 0, ""
	s.env = s.m.env()
	if g := s.m.global; g != "" {
		s.env = strings.TrimPrefix(s.env+" + global "+g, " + ")
	}
	s.running, s.results, s.failedOnly = true, true, false
	s.list.at, s.list.top = 0, 0
	s.m.eng.OnServerEvent(nil) // a run shows results, not streams
	s.stop = s.m.eng.RunPlan(p,
		func(st runner.Step) { s.deliver(func() { s.step(st) }) },
		func(d runner.PlanDone) { s.deliver(func() { s.finish(d) }) })
}

func (s *runScreen) newRow(rel string, iteration int) *runRow {
	r := &runRow{rel: rel, name: rel, iteration: iteration}
	if n := s.m.node(rel); n != nil {
		r.name, r.method = n.Name, n.Method
	}
	return r
}

func (s *runScreen) step(st runner.Step) {
	var row *runRow
	for i := len(s.rows) - 1; i >= 0 && row == nil; i-- {
		if r := s.rows[i]; r.result == nil && r.rel == st.Rel && r.slot == st.Slot {
			row = r
		}
	}
	if row == nil {
		row = s.newRow(st.Rel, st.Iteration)
		row.slot, row.order = st.Slot, st.Order
		at := len(s.rows) // tree order, whatever order they start in
		for at > 0 && slices.Compare(s.rows[at-1].order, st.Order) > 0 {
			at--
		}
		follow := s.list.at >= len(s.shownRows())-1
		s.rows = slices.Insert(s.rows, at, row)
		if follow {
			s.list.at = len(s.shownRows()) - 1
		}
	}
	if st.Result == nil {
		return
	}
	r := st.Result
	if s.m.col.Root == s.root {
		s.m.record(st.Rel, r)
	}
	r.Bytes, r.Raw = nil, ""
	r.ReqBody = cutBody(r.ReqBody, 16<<10)
	limit := maxRunBody
	if s.kept >= maxRunBytes {
		limit = 1 << 10
	}
	r.Body = strings.Clone(cutBody(r.Body, limit))
	s.kept += len(r.Body) + len(r.ReqBody)
	row.result = r
}

func (s *runScreen) finish(d runner.PlanDone) {
	s.running, s.stop = false, nil
	m := s.m
	if len(d.Prompts) > 0 {
		s.rows, s.results = nil, false
		s.askPrompts(d.Prompts, map[string]string{})
		return
	}
	reason := map[string]string{
		runner.HaltCancelled: "the run was cancelled",
		runner.HaltFailure:   "stopped after the first failure",
		runner.HaltScript:    "a script stopped the run",
		"":                   "a script jumped past it, or the file couldn't be read",
	}[d.Halt]
	if d.Error != "" {
		reason = "the run failed"
	}
	s.took = d.Wall
	switch {
	case d.Error != "":
		s.note = "The run failed: " + d.Error
	case d.Halt == runner.HaltCancelled:
		s.note = "The run was cancelled."
	case d.Halt == runner.HaltFailure:
		s.note = "The run stopped after the first failure."
	case d.Halt == runner.HaltScript:
		s.note = "A script stopped the run."
	}
	type at struct {
		rel       string
		iteration int
	}
	ran := map[at]bool{}
	for _, r := range s.rows {
		ran[at{r.rel, r.iteration}] = true
		if r.result == nil {
			r.result = &runner.Result{Skipped: true, StatusText: "interrupted"}
		}
	}
	added := 0
	for i := range max(s.plan.Iterations, 1) {
		for _, rel := range s.plan.Paths {
			if added < maxNotRun && !ran[at{rel, i}] {
				row := s.newRow(rel, i)
				row.result = &runner.Result{Skipped: true, StatusText: reason}
				s.rows = append(s.rows, row)
				added++
			}
		}
	}

	passed, failed, skipped, ok, checks := 0, 0, 0, 0, 0
	latest := map[string]*runner.Result{}
	for _, row := range s.rows {
		r := row.result
		switch {
		case r.Skipped:
			skipped++
			continue
		case r.Passed:
			passed++
		default:
			failed++
		}
		ok, checks = ok+passedChecks(r.Checks), checks+len(r.Checks)
		latest[row.rel] = r
	}
	s.summary = fmt.Sprintf("%d requests: %d passed, %d failed", passed+failed+skipped, passed, failed)
	if skipped > 0 {
		s.summary += fmt.Sprintf(", %d skipped", skipped)
	}
	if checks > 0 {
		s.summary += fmt.Sprintf(" · tests %d/%d", ok, checks)
	}
	s.summary += fmt.Sprintf(" · %s", d.Wall.Round(time.Millisecond))
	switch {
	case d.Error != "":
		s.summary = "Error: " + d.Error
	case d.Halt == runner.HaltCancelled:
		s.summary = "Cancelled · " + s.summary
	case d.Halt != "":
		s.summary += " · " + reason
	}
	if m.col.Root == s.root {
		for rel, r := range latest {
			c := *r // the response pane trims its own copies
			m.results[rel] = &c
		}
		m.showResult()
	}
	if m.screen != screen(s) {
		m.status = "Run finished: " + s.summary
	}
}

func (s *runScreen) askPrompts(names []string, got map[string]string) {
	s.m.prompt("Value for "+clean(names[len(got)]), "", func(v string) {
		got[names[len(got)]] = v
		if len(got) < len(names) {
			s.askPrompts(names, got)
			return
		}
		p := s.plan
		p.Prompts = got
		s.run(p)
	})
}

// again repeats the last run; only those that failed if asked for.
func (s *runScreen) again(failed bool) {
	if s.running || !s.results {
		return
	}
	paths := s.plan.Paths
	if failed {
		bad := map[string]bool{}
		for _, r := range s.rows {
			if r.result != nil && !r.result.Skipped && !r.result.Passed {
				bad[r.rel] = true
			}
		}
		paths = slices.DeleteFunc(slices.Clone(paths), func(rel string) bool { return !bad[rel] })
		if len(paths) == 0 {
			s.m.status = "Nothing failed"
			return
		}
	}
	p := s.plan
	p.Prompts = nil // asked again, like the first time
	p.Paths = slices.DeleteFunc(slices.Clone(paths), func(rel string) bool { return s.m.node(rel) == nil })
	if s.m.running != "" || len(p.Paths) == 0 {
		return
	}
	s.run(p)
}

func (s *runScreen) shownRows() []*runRow {
	if !s.failedOnly {
		return s.rows
	}
	return slices.DeleteFunc(slices.Clone(s.rows), func(r *runRow) bool {
		return r.result == nil || r.result.Skipped || r.result.Passed
	})
}

func (s *runScreen) open(i int) {
	rows := s.shownRows()
	if i < 0 || i >= len(rows) || rows[i].result == nil || rows[i].result.Skipped {
		return
	}
	s.m.showResponse(rows[i].rel, rows[i].result, "Run result", s)
}

func (s *runScreen) cancel() {
	if s.stop != nil {
		s.stop.Cancel()
		s.m.status = "Cancelling…"
	}
}

// activate does what a row of the options does.
func (s *runScreen) activate(i int) tea.Cmd {
	m := s.m
	number := func(title string, v *int, lo, hi int) tea.Cmd {
		return m.prompt(title, strconv.Itoa(*v), func(text string) {
			n, err := strconv.Atoi(text)
			if err != nil || n < lo || n > hi {
				m.status = fmt.Sprintf("%s: a number from %d to %d", title, lo, hi)
				return
			}
			*v = n
		})
	}
	switch i {
	case optRun:
		s.start(s.chosen())
	case optDelay:
		return number("Delay (ms)", &s.delay, 0, maxDelayMs)
	case optIterations:
		return number("Iterations", &s.iterations, 1, maxIterations)
	case optBail:
		s.bail = !s.bail
	case optSubfolders:
		s.subfolders = !s.subfolders
	default:
		if t := i - optTags; t >= 0 && t < len(s.tagNames) {
			s.tagState[s.tagNames[t]] = (s.tagState[s.tagNames[t]] + 1) % 3
		}
	}
	return nil
}

func (s *runScreen) key(msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	if !s.results {
		switch k {
		case "esc", "q":
			s.m.closeScreen()
		case "enter", "space":
			return s.activate(s.options.at)
		case "r":
			return s.activate(optRun)
		default:
			s.options.key(k, optTags+len(s.tagNames))
		}
		return nil
	}
	switch k {
	case "esc", "q":
		if s.running {
			s.cancel()
		} else {
			s.m.closeScreen()
		}
	case "enter":
		s.open(s.list.at)
	case "r":
		s.again(false)
	case "x":
		s.again(true)
	case "v":
		s.failedOnly, s.list.at = !s.failedOnly, 0
	case "s":
		return s.saveReport()
	case "o":
		if !s.running {
			s.results = false
		}
	default:
		s.list.key(k, len(s.shownRows()))
	}
	return nil
}

func (s *runScreen) click(msg tea.MouseClickMsg) tea.Cmd {
	m := s.m
	if m.in("run:close", msg) {
		m.closeScreen()
		return nil
	}
	if !s.results {
		if i, ok := s.options.click(m, msg, optTags+len(s.tagNames)); ok {
			return s.activate(i)
		}
		return nil
	}
	switch {
	case s.running && m.in("run:cancel", msg):
		s.cancel()
	case !s.running && m.in("run:again", msg):
		s.again(false)
	case !s.running && m.in("run:failed", msg):
		s.again(true)
	case !s.running && m.in("run:save", msg):
		return s.saveReport()
	case !s.running && m.in("run:options", msg):
		s.results = false
	case m.in("run:filter", msg):
		s.failedOnly, s.list.at = !s.failedOnly, 0
	default:
		if i, ok := s.list.click(m, msg, len(s.shownRows())); ok {
			s.open(i)
		}
	}
	return nil
}

func (s *runScreen) wheel(delta int) {
	if s.results {
		s.list.wheel(delta, len(s.shownRows()))
	} else {
		s.options.wheel(delta/3, optTags+len(s.tagNames))
	}
}

func (s *runScreen) update(tea.Msg) tea.Cmd { return nil }

func (s *runScreen) button(id, label string) string {
	return s.m.z.Mark(id, button.Render(label)) + " "
}

func check(on bool) string {
	if on {
		return "[x] "
	}
	return "[ ] "
}

func (s *runScreen) view(w, h int) string {
	out := []string{accent.Render(" Run · " + clean(s.title()))}
	if !s.results {
		return box(append(out, s.optionsView(w-2, h-3)...), w, h, true)
	}
	state := s.summary
	if s.running {
		done := 0
		for _, r := range s.rows {
			if r.result != nil {
				done++
			}
		}
		state = fmt.Sprintf("Running… %d of %d done", done, len(s.plan.Paths)*max(s.plan.Iterations, 1))
	}
	filter := "Failed only v"
	if s.failedOnly {
		filter = "Show all v"
	}
	bar := " "
	if s.running {
		bar += s.button("run:cancel", "Cancel Esc") + s.button("run:filter", filter)
	} else {
		bar += s.button("run:again", "Rerun r") + s.button("run:failed", "Run failed x") + s.button("run:filter", filter) +
			s.button("run:save", "Save report s") + s.button("run:options", "Options o")
	}
	bar += s.button("run:close", "Close")
	for _, l := range wrapped(state, w-4, 2) { // the outcome is read whole
		out = append(out, " "+l)
	}
	out = append(out, bar, "")
	rows := s.shownRows()
	name := max(w-42, 10)
	lines := s.list.view(s.m, len(rows), w-2, h-2-len(out), func(i int) string {
		row := rows[i]
		mark, c := "…", cMuted
		tail := ""
		if r := row.result; r != nil {
			switch {
			case r.Skipped:
				mark, tail = "–", muted.Render("not run: "+clean(r.StatusText))
			default:
				mark, c = "✓", cOK
				if !r.Passed {
					mark, c = "✗", cFail
				}
				status := strconv.Itoa(r.Status)
				if r.Status == 0 {
					status = "ERR"
				}
				tail = fmt.Sprintf("%-4s %6.0f ms", status, r.DurationMs)
				if n := len(r.Checks); n > 0 {
					tail += fmt.Sprintf("  %d/%d", passedChecks(r.Checks), n)
				}
				if r.Status == 0 {
					tail += " " + clean(strings.ReplaceAll(r.Error, "\n", " "))
				}
			}
		}
		label := clean(row.name)
		if s.plan.Iterations > 1 {
			label = "#" + strconv.Itoa(row.iteration+1) + " " + label
		}
		method := strings.ToUpper(row.method)
		if len(method) > 4 {
			method = method[:3]
		}
		return " " + lipgloss.NewStyle().Foreground(c).Render(mark) + " " +
			methodStyle(row.method).Render(pad(method, 4)) + " " + pad(label, name) + " " + tail
	})
	return box(append(out, lines...), w, h, true)
}

// optionsView is the settings, then what would run.
func (s *runScreen) optionsView(w, h int) []string {
	paths := s.chosen()
	plural := "s"
	if len(paths) == 1 {
		plural = ""
	}
	n := optTags + len(s.tagNames)
	rows := s.options.view(s.m, n, w, min(n, max(h-4, 1)), func(i int) string {
		switch i {
		case optRun:
			return fmt.Sprintf(" ▶ Run %d request%s", len(paths), plural)
		case optDelay:
			return fmt.Sprintf("   Delay between requests (ms): %d", s.delay)
		case optIterations:
			return fmt.Sprintf("   Iterations: %d", s.iterations)
		case optBail:
			return "   " + check(s.bail) + "Stop on the first failure"
		case optSubfolders:
			return "   " + check(s.subfolders) + "Include subfolders"
		}
		t := s.tagNames[i-optTags]
		return "   tag " + clean(t) + ": " + [...]string{"any", "only with it", "without it"}[s.tagState[t]]
	})
	rows = append(rows, "", " "+s.button("run:close", "Close Esc")+muted.Render("Enter changes a setting · r runs"))
	for i := 0; len(rows) < h; i++ {
		if i >= len(paths) {
			break
		}
		if len(rows) == h-1 && i < len(paths)-1 {
			rows = append(rows, muted.Render(fmt.Sprintf("   … %d more", len(paths)-i)))
			break
		}
		rows = append(rows, muted.Render("   "+clean(paths[i])))
	}
	return rows
}

// runItems are the tree menu's entries for rel.
func (m *Model) runItems(rel string) []menuItem {
	n := m.node(rel)
	switch {
	case n == nil:
		return []menuItem{{"Run collection", func() tea.Cmd { return m.openRunner("") }}}
	case n.IsDir:
		return []menuItem{{"Run folder", func() tea.Cmd { return m.openRunner(rel) }},
			{"Load test folder", func() tea.Cmd { m.openLoad(rel); return nil }}}
	case loadable(n.Method):
		return []menuItem{{"History", func() tea.Cmd { return m.openHistory(rel) }},
			{"Load test", func() tea.Cmd { m.openLoad(rel); return nil }}}
	}
	return []menuItem{{"History", func() tea.Cmd { return m.openHistory(rel) }}}
}

func init() {
	register(func(m *Model) []command {
		out := []command{{title: "Run Collection", do: func() tea.Cmd { return m.openRunner("") }}}
		if dir := m.folder(); dir != "" {
			out = append(out, command{title: "Run Folder: " + dir, do: func() tea.Cmd { return m.openRunner(dir) }})
		}
		if s := m.runState.run; s != nil && s.results && s.root == m.col.Root {
			out = append(out, command{title: "Show Run Results", do: func() tea.Cmd { m.show(s); return nil }})
		}
		return out
	})
}
