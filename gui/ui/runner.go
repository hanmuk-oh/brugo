package ui

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"

	"github.com/hanmuk-oh/brugo/internal/collection"
	"github.com/hanmuk-oh/brugo/internal/runner"
)

// The Runner screen: pick the requests of a folder (or the collection), run them as `bru run`
// would, and go through the results. This file is its state; runner_view.go draws it.

const (
	maxIterations = 1000
	maxDelayMs    = 600_000
	maxParallel   = 64
	maxNotRun     = 2000 // "not run" rows added after a run that stopped early
)

const (
	showAll = iota
	showPassed
	showFailed
	showSkipped
)

const (
	tagAny = iota
	tagInclude
	tagExclude
)

type runnerScreen struct {
	shown   bool
	results bool // showing the results rather than the configuration

	dir       string // the folder, "" = the collection
	col       *collection.Collection
	picks     []*runPick // every request under dir, in run order
	folders   map[string]*pickFolderState
	reordered bool

	parallel map[string]bool // folders (collection-relative) whose members run side by side

	subfolders, bail               widget.Bool
	delay, iterations, concurrency widget.Editor

	tags     map[string][]string // by request
	tagsErr  error
	loading  bool // tags
	tagState map[string]int
	chips    map[string]*widget.Clickable

	plan     runner.Plan // of the run shown
	rows     []*runRow
	running  bool
	done     *runner.PlanDone
	took     time.Duration
	started  time.Time
	env      string // as it was when the run began, for the report
	filter   int
	selected *runRow

	closeBtn, runBtn, againBtn, cancelBtn, configBtn, resultsBtn widget.Clickable
	allBtn, noneBtn, orderBtn, saveBtn                           widget.Clickable
	filters                                                      [4]widget.Clickable
	pickList, optionList, rowList                                widget.List
	split                                                        split
}

type runPick struct {
	rel, name, method string
	on                widget.Bool
	up, down          widget.Clickable
}

type runRow struct {
	rel, name, method string
	iteration         int
	slot              int            // of the engine's start, 0 if it gave none
	order             []int          // where the row belongs, see runner.Step
	result            *runner.Result // nil while in flight
	click             widget.Clickable
}

func newRunnerScreen(dir string, last *runnerScreen) *runnerScreen {
	s := &runnerScreen{dir: dir, tagState: map[string]int{}, chips: map[string]*widget.Clickable{}}
	s.subfolders.Value = true
	for _, e := range []*widget.Editor{&s.delay, &s.iterations, &s.concurrency} {
		e.SingleLine, e.Filter = true, "0123456789"
	}
	s.delay.SetText("0")
	s.iterations.SetText("1")
	s.pickList.Axis, s.optionList.Axis, s.rowList.Axis = layout.Vertical, layout.Vertical, layout.Vertical
	if last != nil { // settings carry over from folder to folder
		s.subfolders.Value, s.bail.Value = last.subfolders.Value, last.bail.Value
		s.delay.SetText(last.delay.Text())
		s.iterations.SetText(last.iterations.Text())
		s.tagState, s.tags = last.tagState, last.tags
	}
	return s
}

func (u *UI) runnerShown() bool { return u.runs != nil && u.runs.shown }

// openRunner shows the screen for a folder. A run in progress is shown instead.
func (u *UI) openRunner(dir string) {
	if u.col == nil || dir != "" && u.node(dir) == nil {
		return
	}
	u.envGuard(func() {
		u.uncover()
		u.hideLoad()
		u.envs, u.popup = nil, nil
		u.globalDD.open, u.colDD.open = false, false
		s := u.runs
		switch {
		case s != nil && s.running:
		case s == nil || s.dir != dir:
			s = newRunnerScreen(dir, s)
			u.remember(&s.split, "runner", 0.45)
			n := u.cfg.Concurrency
			if n < 1 || n > maxParallel {
				n = runner.DefaultConcurrency
			}
			s.concurrency.SetText(strconv.Itoa(n))
		default:
			s.results = false
		}
		u.runs, s.shown = s, true
		u.syncPicks()
		u.loadTags()
	})
}

func (u *UI) closeRunner() {
	u.runs.shown = false
	u.treeFocused = false // give the keyboard back to the sidebar
}

// RunAll runs the whole collection with the Runner's defaults, without showing its screen.
func (u *UI) RunAll() {
	u.openRunner("")
	if u.runs != nil {
		u.startPlan(u.screenPlan())
		u.runs.shown = false
	}
}

// syncPicks matches the list with the tree, keeping what was ticked and any chosen order.
func (u *UI) syncPicks() {
	s := u.runs
	s.col = u.col
	s.parallel = map[string]bool{}
	for _, dir := range u.cfg.Parallel[u.col.Root] {
		s.parallel[dir] = true
	}
	old := map[string]*runPick{}
	for _, p := range s.picks {
		old[p.rel] = p
	}
	var picks []*runPick
	for _, n := range u.col.Nodes {
		// WebSocket and gRPC connections are interactive; a run leaves them out.
		if n.IsDir || streamMethod(n.Method) || s.dir != "" && !strings.HasPrefix(n.Rel, s.dir+"/") {
			continue
		}
		p := old[n.Rel]
		if p == nil {
			p = &runPick{rel: n.Rel}
			p.on.Value = true
		}
		p.name, p.method = n.Name, n.Method
		picks = append(picks, p)
	}
	if s.reordered {
		pos := map[*runPick]int{}
		for i, p := range s.picks {
			pos[p] = i + 1
		}
		at := func(p *runPick) int {
			if i := pos[p]; i > 0 {
				return i
			}
			return len(s.picks) + 1 // new requests go last
		}
		slices.SortStableFunc(picks, func(a, b *runPick) int { return at(a) - at(b) })
	}
	s.picks = picks
}

func (u *UI) resetOrder() {
	u.runs.reordered = false
	u.syncPicks()
}

// toggleParallel changes how a folder ("" = the collection) runs, and remembers it.
func (u *UI) toggleParallel(dir string) {
	s := u.runs
	if s.parallel[dir] {
		delete(s.parallel, dir)
	} else {
		s.parallel[dir] = true
	}
	if u.cfg.Parallel == nil {
		u.cfg.Parallel = map[string][]string{}
	}
	if len(s.parallel) == 0 {
		delete(u.cfg.Parallel, u.col.Root)
	} else {
		u.cfg.Parallel[u.col.Root] = s.parallelDirs()
	}
	u.saveConfig()
}

func (s *runnerScreen) parallelDirs() []string {
	var out []string
	for dir := range s.parallel {
		out = append(out, dir)
	}
	slices.Sort(out)
	return out
}

// listed are the requests the list shows: all below the folder, or only those directly in it.
func (s *runnerScreen) listed() []*runPick {
	out := s.picks
	if !s.subfolders.Value {
		out = nil
		for _, p := range s.picks {
			if parentDir(p.rel) == s.dir {
				out = append(out, p)
			}
		}
	}
	if len(s.parallel) == 0 {
		return out
	}
	byRel := map[string]*runPick{}
	rels := make([]string, len(out))
	for i, p := range out {
		rels[i], byRel[p.rel] = p.rel, p
	}
	arranged := make([]*runPick, len(out))
	for i, rel := range runner.Arrange(rels, s.parallelDirs()) {
		arranged[i] = byRel[rel]
	}
	return arranged
}

// move takes p one place up or down in the list shown. Where a parallel folder keeps a subfolder
// together that can mean passing all of it.
func (s *runnerScreen) move(p *runPick, by int) {
	listed := slices.Clone(s.listed())
	picks := s.picks
	for j := slices.Index(listed, p) + by; j >= 0 && j < len(listed) && listed[j] != p; j += by {
		try := slices.DeleteFunc(slices.Clone(picks), func(q *runPick) bool { return q == p })
		at := slices.Index(try, listed[j])
		if by > 0 {
			at++
		}
		s.picks = slices.Insert(try, at, p)
		if !slices.Equal(s.listed(), listed) {
			s.reordered = true
			return
		}
	}
	s.picks = picks
}

func (s *runnerScreen) allTags() []string {
	var out []string
	for _, list := range s.tags {
		out = append(out, list...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// passesTags is bru's --tags / --exclude-tags rule. Tags that no longer exist don't count.
func (s *runnerScreen) passesTags(rel string) bool {
	wanted, has := false, false
	for _, t := range s.allTags() {
		mine := slices.Contains(s.tags[rel], t)
		switch s.tagState[t] {
		case tagInclude:
			wanted = true
			has = has || mine
		case tagExclude:
			if mine {
				return false
			}
		}
	}
	return !wanted || has
}

// chosen are the requests a run would send, in order.
func (s *runnerScreen) chosen() []string {
	var out []string
	for _, p := range s.listed() {
		if p.on.Value && s.passesTags(p.rel) {
			out = append(out, p.rel)
		}
	}
	return out
}

// number reads a field, "" counting as def.
func number(e *widget.Editor, def, lo, hi int) (int, bool) {
	t := strings.TrimSpace(e.Text())
	if t == "" {
		return def, true
	}
	n, err := strconv.Atoi(t)
	return n, err == nil && n >= lo && n <= hi
}

// invalid says why the settings can't be run, "" if they can.
func (s *runnerScreen) invalid() string {
	if _, ok := number(&s.delay, 0, 0, maxDelayMs); !ok {
		return fmt.Sprintf("Delay must be at most %d ms.", maxDelayMs)
	}
	if _, ok := number(&s.concurrency, runner.DefaultConcurrency, 1, maxParallel); !ok {
		return fmt.Sprintf("Parallel requests must be between 1 and %d.", maxParallel)
	}
	if _, ok := number(&s.iterations, 1, 1, maxIterations); !ok {
		return fmt.Sprintf("Iterations must be between 1 and %d.", maxIterations)
	}
	return ""
}

func (u *UI) screenPlan() runner.Plan {
	s := u.runs
	delay, _ := number(&s.delay, 0, 0, maxDelayMs)
	n, _ := number(&s.iterations, 1, 1, maxIterations)
	at, _ := number(&s.concurrency, runner.DefaultConcurrency, 1, maxParallel)
	p := runner.Plan{Paths: s.chosen(), Delay: time.Duration(delay) * time.Millisecond,
		Iterations: max(n, 1), StopOnFail: s.bail.Value, Parallel: s.parallelDirs(), Concurrency: at}
	if !u.canParallel() {
		p.Iterations, p.Parallel = 1, nil
	}
	return p
}

// canParallel reports whether the engine can run what only the resident one can.
func (u *UI) canParallel() bool {
	return u.engine.Resident() || u.engine.Status() == "starting engine…"
}

// loadTags asks the engine for the tags. It answers only between other commands, so not during a run.
func (u *UI) loadTags() {
	s := u.runs
	if u.run != nil || s.loading {
		return
	}
	s.loading = true
	gen := u.gen
	u.pending++
	u.inOrder(func() {
		tags, err := u.engine.Tags()
		u.post(func() {
			u.pending--
			s.loading = false
			if gen == u.gen && u.runs == s {
				s.tags, s.tagsErr = tags, err
			}
		})
	})
}

func (u *UI) runnerTitle() string {
	if n := u.node(u.runs.dir); n != nil {
		return n.Name
	}
	return u.col.Name
}

func (u *UI) startPlan(p runner.Plan) {
	s := u.runs
	if u.run != nil || len(p.Paths) == 0 {
		return
	}
	s.plan, s.rows, s.selected, s.done = p, nil, nil, nil
	s.running, s.results, s.filter = true, true, showAll
	s.started, s.env = time.Now(), u.environmentLabel()
	s.rowList.Position = layout.Position{}
	u.runLabel, u.runStart = u.runnerTitle(), time.Now()
	done := make(chan struct{})
	u.runDone = done
	gen := u.gen
	u.sse = nil // the Runner shows results, not streams
	u.engine.OnServerEvent(nil)
	u.run = u.engine.RunPlan(p,
		func(st runner.Step) {
			u.post(func() {
				if gen == u.gen {
					u.planStep(s, st)
				}
			})
		},
		func(d runner.PlanDone) {
			u.post(func() {
				if gen == u.gen {
					u.planDone(s, d)
				}
			})
			close(done)
		})
}

// runAgain repeats the last run, leaving out requests that are gone.
func (u *UI) runAgain() {
	p := u.runs.plan
	p.Prompts = nil // asked again, like the first time
	p.Paths = slices.DeleteFunc(slices.Clone(p.Paths), func(rel string) bool { return u.node(rel) == nil })
	u.startPlan(p)
}

func (u *UI) newRunRow(rel string, iteration int) *runRow {
	r := &runRow{rel: rel, name: strings.TrimSuffix(path.Base(rel), path.Ext(rel)), iteration: iteration}
	if n := u.node(rel); n != nil {
		r.name, r.method = n.Name, n.Method
	}
	return r
}

// follow keeps the newest row in sight unless the user scrolled away from the end.
func (s *runnerScreen) follow() {
	if pos := s.rowList.Position; s.filter == showAll && pos.Count > 0 && pos.First+pos.Count >= len(s.rows)-1 {
		s.rowList.ScrollTo(len(s.rows))
	}
}

func (u *UI) planStep(s *runnerScreen, st runner.Step) {
	var row *runRow
	for i := len(s.rows) - 1; i >= 0 && row == nil; i-- {
		if r := s.rows[i]; r.result == nil && r.rel == st.Rel && r.slot == st.Slot {
			row = r
		}
	}
	if row == nil {
		row = u.newRunRow(st.Rel, st.Iteration)
		row.slot, row.order = st.Slot, st.Order
		at := len(s.rows) // tree order, whatever order they start in
		for at > 0 && slices.Compare(s.rows[at-1].order, st.Order) > 0 {
			at--
		}
		s.rows = slices.Insert(s.rows, at, row)
		s.follow()
	}
	if st.Result == nil {
		u.runLabel = u.runnerTitle() + " · " + row.name
		return
	}
	row.result = st.Result
	u.gotResult(st.Rel, st.Result)
}

func notRun(reason string) *runner.Result { return &runner.Result{Skipped: true, StatusText: reason} }

func (u *UI) planDone(s *runnerScreen, d runner.PlanDone) {
	s.running, s.done, s.took = false, &d, d.Wall
	if len(d.Prompts) > 0 {
		s.rows, s.results, s.done = nil, false, nil
		u.run, u.log = nil, d.Log
		p := s.plan
		u.askPrompts(d.Prompts, func(v map[string]string) {
			p.Prompts = v
			u.startPlan(p)
		})
		return
	}
	reason := map[string]string{
		runner.HaltCancelled: "Not run: the run was cancelled",
		runner.HaltFailure:   "Not run: stopped after the first failure",
		runner.HaltScript:    "Not run: a script stopped the run",
		"":                   "Not run: a script jumped past it, or bru couldn't read the file",
	}[d.Halt]
	if d.Error != "" {
		reason = "Not run: the run failed"
	}
	type at struct {
		rel       string
		iteration int
	}
	ran := map[at]bool{}
	for _, r := range s.rows {
		ran[at{r.rel, r.iteration}] = true
		if r.result == nil {
			r.result = notRun("Interrupted")
		}
	}
	place := map[string]int{}
	for i, rel := range s.plan.Paths {
		place[rel] = i
	}
	added := 0
	for i := range s.plan.Iterations {
		for _, rel := range s.plan.Paths {
			if added >= maxNotRun || ran[at{rel, i}] {
				continue
			}
			row := u.newRunRow(rel, i)
			row.result = notRun(reason)
			to := len(s.rows)
			// Beside parallel folders what never started can sit anywhere in the tree.
			if len(s.plan.Parallel) > 0 {
				if j := slices.IndexFunc(s.rows, func(r *runRow) bool {
					return r.iteration > i || r.iteration == i && place[r.rel] > place[rel]
				}); j >= 0 {
					to = j
				}
			}
			s.rows = slices.Insert(s.rows, to, row)
			added++
		}
	}

	c := s.count()
	summary := fmt.Sprintf("%d requests: %d passed, %d failed", c.total(), c.passed, c.failed)
	if c.skipped > 0 {
		summary += fmt.Sprintf(", %d skipped", c.skipped)
	}
	switch {
	case d.Error != "":
		summary = "Error: " + d.Error
	case d.Halt == runner.HaltCancelled:
		summary = "Cancelled · " + summary
	}
	latest := map[string]*runner.Result{}
	for _, r := range s.rows {
		if !r.result.Skipped {
			latest[r.rel] = r.result
		}
	}
	u.finish(runner.Done{Results: latest, Summary: summary, Log: d.Log, Vars: d.Vars, Wall: d.Wall})
}

type runCount struct {
	passed, failed, skipped, running   int
	tests, testsOK, asserts, assertsOK int
}

func (c runCount) total() int { return c.passed + c.failed + c.skipped + c.running }

func (s *runnerScreen) count() runCount {
	var c runCount
	for _, row := range s.rows {
		switch {
		case row.result == nil:
			c.running++
			continue
		case row.result.Skipped:
			c.skipped++
		case row.result.Passed:
			c.passed++
		default:
			c.failed++
		}
		for _, k := range row.result.Checks {
			n, ok := &c.tests, &c.testsOK
			if k.Assertion {
				n, ok = &c.asserts, &c.assertsOK
			}
			*n++
			if k.Pass {
				*ok++
			}
		}
	}
	return c
}

// filtered are the rows of the chosen filter.
func (s *runnerScreen) filtered() []*runRow {
	if s.filter == showAll {
		return s.rows
	}
	var out []*runRow
	for _, row := range s.rows {
		r := row.result
		if r == nil {
			continue
		}
		if s.filter == showSkipped && r.Skipped || s.filter == showPassed && !r.Skipped && r.Passed ||
			s.filter == showFailed && !r.Skipped && !r.Passed {
			out = append(out, row)
		}
	}
	return out
}

// shownResult is the result the response tools act on: on the Runner screen the selected one,
// which with several iterations needn't be the request's latest.
func (u *UI) shownResult(key string) *runner.Result {
	r := u.pickedResult(key)
	u.show(r)
	return r
}

func (u *UI) pickedResult(key string) *runner.Result {
	if u.runnerShown() {
		if row := u.runs.selected; u.runs.results && row != nil && row.rel == key && row.result != nil {
			return row.result
		}
		return u.results[key]
	}
	return u.paneResult(key)
}

func (s *runnerScreen) step(by int) {
	rows := s.filtered()
	if len(rows) == 0 {
		return
	}
	i := slices.Index(rows, s.selected)
	if i < 0 {
		i = 0
	} else {
		i = min(max(i+by, 0), len(rows)-1)
	}
	s.selected = rows[i]
	if pos := s.rowList.Position; i < pos.First {
		s.rowList.ScrollTo(i)
	} else if pos.Count > 0 && i >= pos.First+pos.Count-1 {
		s.rowList.ScrollTo(i - pos.Count + 2)
	}
}

func (u *UI) runnerShortcuts(gtx C) {
	s := u.runs
	filters := []event.Filter{
		key.Filter{Name: key.NameReturn, Required: key.ModShortcut, Optional: key.ModShift},
		key.Filter{Name: key.NameEscape},
		key.Filter{Name: key.NameUpArrow},
		key.Filter{Name: key.NameDownArrow},
		key.Filter{Name: "F", Required: key.ModShortcut | key.ModShift},
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press || !s.shown {
			continue
		}
		switch e.Name {
		case key.NameReturn:
			switch {
			case s.results:
				u.runAgain()
			case s.invalid() == "":
				u.startPlan(u.screenPlan())
			}
		case key.NameEscape:
			switch {
			case u.popup != nil:
				u.popup = nil
			case u.globalDD.open || u.colDD.open:
				u.globalDD.open, u.colDD.open = false, false
			case u.extra.find.open:
				u.extra.find.open = false
			case u.run != nil:
				u.run.Cancel()
			case s.results && s.selected != nil:
				s.selected = nil
			default:
				u.closeRunner()
			}
		case key.NameUpArrow:
			s.step(-1)
		case key.NameDownArrow:
			s.step(1)
		case "F":
			u.openFind()
		}
	}
}
