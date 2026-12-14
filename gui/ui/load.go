package ui

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"os"
	"slices"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/report"
	"github.com/hanmuk-oh/brugo/internal/runner"
	"github.com/hanmuk-oh/brugo/internal/update"
)

// The load test screen: the requests are sent once as a run sends them, then resent by
// several senders at once for a while. Only numbers are kept. Nothing goes out before the
// addresses have been shown and agreed to.

type loadScreen struct {
	shown bool
	dir   string // the folder or request under load ("" = the collection)
	paths []string

	concurrency, seconds widget.Editor
	startBtn, sendBtn    widget.Clickable
	backBtn, stopBtn     widget.Clickable
	againBtn, saveBtn    widget.Clickable
	configBtn, closeBtn  widget.Clickable
	targetList           widget.List

	asking  bool // the addresses are shown, waiting for a yes
	results bool // running, or over
	running bool
	targets []runner.LoadTarget
	prompts map[string]string
	plan    runner.LoadPlan
	stats   runner.LoadStats
	points  []runner.LoadPoint // each second so far
	done    *runner.LoadDone
	started time.Time
	env     string
}

func (u *UI) loadShown() bool { return u.loads != nil && u.loads.shown }

func (u *UI) hideLoad() {
	if u.loads != nil {
		u.loads.shown = false
	}
}

// openLoad shows the load test of a request or a folder ("" = the collection). One that is
// running is shown instead.
func (u *UI) openLoad(rel string) {
	if u.col == nil || rel != "" && u.node(rel) == nil {
		return
	}
	u.envGuard(func() {
		u.uncover()
		u.envs, u.popup = nil, nil
		u.globalDD.open, u.colDD.open = false, false
		if u.runs != nil {
			u.runs.shown = false
		}
		u.git.shown = false
		s := u.loads
		if s == nil || !s.running {
			last := s
			s = &loadScreen{dir: rel}
			for _, e := range []*widget.Editor{&s.concurrency, &s.seconds} {
				e.SingleLine, e.Filter = true, "0123456789"
			}
			s.concurrency.SetText("10")
			s.seconds.SetText("30")
			s.targetList.Axis = layout.Vertical
			if last != nil { // settings carry over
				s.concurrency.SetText(last.concurrency.Text())
				s.seconds.SetText(last.seconds.Text())
			}
			if n := u.node(rel); n != nil && !n.IsDir {
				s.paths = []string{rel}
			} else {
				for _, n := range u.col.Nodes {
					if !n.IsDir && !streamMethod(n.Method) && (rel == "" || strings.HasPrefix(n.Rel, rel+"/")) {
						s.paths = append(s.paths, n.Rel)
					}
				}
			}
		}
		u.loads, s.shown = s, true
	})
}

func (u *UI) closeLoad() {
	u.loads.shown = false
	u.treeFocused = false
}

func (u *UI) loadTitle() string {
	if n := u.node(u.loads.dir); n != nil {
		return n.Name
	}
	return u.col.Name
}

// invalid says why the settings can't be run, "" if they can.
func (s *loadScreen) invalid() string {
	if len(s.paths) == 0 {
		return "There are no requests here to load."
	}
	if _, ok := number(&s.concurrency, 10, 1, runner.MaxLoadConcurrency); !ok {
		return fmt.Sprintf("Requests at once: 1 to %d.", runner.MaxLoadConcurrency)
	}
	if _, ok := number(&s.seconds, 30, 1, int(runner.MaxLoadDuration/time.Second)); !ok {
		return fmt.Sprintf("Seconds: 1 to %d (30 minutes).", int(runner.MaxLoadDuration/time.Second))
	}
	return ""
}

func (s *loadScreen) screenPlan() runner.LoadPlan {
	n, _ := number(&s.concurrency, 10, 1, runner.MaxLoadConcurrency)
	sec, _ := number(&s.seconds, 30, 1, int(runner.MaxLoadDuration/time.Second))
	return runner.LoadPlan{Paths: s.paths, Load: s.paths, Concurrency: n, Duration: time.Duration(sec) * time.Second, Prompts: s.prompts}
}

// previewLoad finds where the requests would go and shows that. Nothing is sent.
func (u *UI) previewLoad() {
	s := u.loads
	if u.run != nil || s.running || s.invalid() != "" {
		return
	}
	p := s.screenPlan()
	p.Paths = slices.DeleteFunc(slices.Clone(p.Paths), func(rel string) bool { return u.node(rel) == nil })
	p.Load = p.Paths
	u.pending++
	gen := u.gen
	u.inOrder(func() {
		targets, prompts, err := u.engine.LoadTargets(p)
		u.post(func() {
			u.pending--
			switch {
			case gen != u.gen || u.loads != s:
			case err != nil:
				u.summary = "Couldn't prepare the load test: " + err.Error()
			case len(prompts) > 0:
				u.askPrompts(prompts, func(v map[string]string) {
					s.prompts = v
					u.previewLoad()
				})
			default:
				s.plan, s.targets, s.asking, s.results = p, targets, true, false
			}
		})
	})
}

func (u *UI) startLoad() {
	s := u.loads
	if u.run != nil || s.running || !s.asking {
		return
	}
	s.asking, s.results, s.running = false, true, true
	s.stats, s.points, s.done = runner.LoadStats{}, nil, nil
	s.started, s.env = time.Now(), u.environmentLabel()
	u.runLabel, u.runStart = "load test · "+u.loadTitle(), time.Now()
	done := make(chan struct{})
	u.runDone = done
	gen := u.gen
	u.sse = nil
	u.engine.OnServerEvent(nil)
	u.run = u.engine.RunLoad(s.plan,
		func(st runner.LoadStats) {
			u.post(func() {
				if gen == u.gen && s.running {
					s.points = append(s.points, runner.LoadPoint{T: len(s.points), Requests: st.Requests - s.stats.Requests, Failed: st.Failed - s.stats.Failed})
					s.stats = st
				}
			})
		},
		func(d runner.LoadDone) {
			u.post(func() {
				if gen == u.gen {
					u.loadDone(s, d)
				}
			})
			close(done)
		})
}

func (u *UI) loadDone(s *loadScreen, d runner.LoadDone) {
	if len(d.Prompts) > 0 { // asked for at the preview; a script wants more
		d.Error = "values are needed for " + strings.Join(d.Prompts, ", ")
	}
	s.running, s.done, s.stats, s.points = false, &d, d.Stats, d.Series
	u.run = nil
	switch {
	case d.Error != "":
		u.summary = "Load test: nothing was loaded: " + d.Error
	default:
		u.summary = fmt.Sprintf("Load test: %s requests, %s a second, %s failed", report.Count(d.Stats.Requests),
			report.Count(int(d.Stats.RPS+0.5)), report.FailedShare(d.Stats))
		if d.Cancelled {
			u.summary += " · stopped early"
		}
	}
}

// saveLoadReport asks where the report goes.
func (u *UI) saveLoadReport() {
	s := u.loads
	if s == nil || s.running || s.done == nil || s.done.Error != "" || u.col == nil {
		return
	}
	u.saveReportAs(u.col.Name+" load test "+s.started.Format("2006-01-02 1504"), u.writeLoadReport)
}

func (u *UI) writeLoadReport(path string) {
	u.call("completions", map[string]any{"path": ""}, func(out map[string]any) {
		s := u.loads
		if s == nil || s.done == nil {
			return
		}
		d := *s.done
		info := report.LoadInfo{Targets: s.targets, Info: report.Info{
			Collection: u.col.Name, Environment: s.env, RunBy: report.Who(), Version: update.Current(),
			Started: s.started, Took: d.Stats.Elapsed,
		}}
		if d.Cancelled {
			info.Note = "stopped early"
		}
		root, secrets := u.col.Root, report.Secrets(out)
		u.pending++
		go func() {
			info.Commit, info.Dirty = report.Commit(context.Background(), root)
			var page strings.Builder
			err := report.Load(&page, info, d, secrets)
			if err == nil {
				err = os.WriteFile(path, []byte(page.String()), 0o600)
			}
			u.post(func() {
				u.pending--
				u.reportSaved(path, err)
			})
		}()
	})
}

func (u *UI) loadShortcuts(gtx C) {
	s := u.loads
	filters := []event.Filter{
		key.Filter{Name: key.NameReturn, Required: key.ModShortcut, Optional: key.ModShift},
		key.Filter{Name: key.NameEscape},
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
			if s.asking {
				u.startLoad()
			} else {
				u.previewLoad()
			}
		case key.NameEscape:
			switch {
			case u.popup != nil:
				u.popup = nil
			case u.globalDD.open || u.colDD.open:
				u.globalDD.open, u.colDD.open = false, false
			case s.running:
				if u.run != nil {
					u.run.Cancel()
				}
			case s.asking:
				s.asking = false
			default:
				u.closeLoad()
			}
		}
	}
}

// ---------------------------------------------------------------- drawing

func (u *UI) loadView(gtx C) D {
	s := u.loads
	if s.closeBtn.Clicked(gtx) {
		u.closeLoad()
		gtx.Execute(op.InvalidateCmd{})
		return D{Size: gtx.Constraints.Max}
	}
	if s.startBtn.Clicked(gtx) || s.againBtn.Clicked(gtx) {
		u.previewLoad()
	}
	if s.sendBtn.Clicked(gtx) {
		u.startLoad()
	}
	if s.backBtn.Clicked(gtx) {
		s.asking = false
	}
	if s.configBtn.Clicked(gtx) {
		s.asking, s.results = false, false
	}
	if s.stopBtn.Clicked(gtx) && s.running && u.run != nil {
		u.run.Cancel()
	}
	if s.saveBtn.Clicked(gtx) {
		u.saveLoadReport()
	}
	if s.running {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(250 * time.Millisecond)}) // the clock
	}
	return layout.Inset{Left: 16, Right: 16, Top: 10, Bottom: 8}.Layout(gtx, func(gtx C) D {
		body := u.loadConfig
		switch {
		case s.asking:
			body = u.loadAsk
		case s.results:
			body = u.loadResults
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(u.loadHeader),
			layout.Rigid(vgap(10)),
			layout.Rigid(hline),
			layout.Rigid(vgap(12)),
			layout.Flexed(1, func(gtx C) D {
				gtx.Constraints.Min = image.Point{}
				gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(860))
				return body(gtx)
			}),
		)
	})
}

func (u *UI) loadHeader(gtx C) D {
	s := u.loads
	items := []layout.FlexChild{
		layout.Rigid(u.label(fsTitle, "Load test", colFg, boldFont)),
		layout.Rigid(gap(12)),
		layout.Flexed(1, func(gtx C) D {
			l := material.Label(u.th, fsBody, u.loadTitle())
			l.Color, l.MaxLines = colMuted, 1
			return l.Layout(gtx)
		}),
	}
	add := func(b *widget.Clickable, label string, primary, enabled bool) {
		items = append(items, layout.Rigid(gap(6)), layout.Rigid(u.button(b, label, primary, enabled)))
	}
	switch {
	case s.running:
		add(&s.stopBtn, "Stop", false, true)
	case s.results:
		items = append(items, layout.Rigid(gap(6)), layout.Rigid(u.buttonWith(&s.againBtn, playIcon, "Run again", true, u.run == nil)))
		if s.done != nil && s.done.Error == "" {
			add(&s.saveBtn, "Save report", false, true)
		}
		add(&s.configBtn, "Configure", false, true)
	}
	if !s.running {
		add(&s.closeBtn, "Close", false, true)
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, items...)
}

func (u *UI) loadConfig(gtx C) D {
	s := u.loads
	field := func(label string, e *widget.Editor) layout.Widget {
		return func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(fixedWidth(220, u.label(fsBody, label, colFg, font.Font{}))),
				layout.Rigid(fixedWidth(96, func(gtx C) D { return u.input(gtx, e, "") })),
			)
		}
	}
	what := fmt.Sprintf("%d requests, sent one after another", len(s.paths))
	if len(s.paths) == 1 {
		what = s.paths[0]
	}
	problem := s.invalid()
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(u.para(fsBody, what, colFg, font.Font{})),
		layout.Rigid(vgap(14)),
		layout.Rigid(field("Requests at once", &s.concurrency)),
		layout.Rigid(vgap(8)),
		layout.Rigid(field("Seconds", &s.seconds)),
		layout.Rigid(vgap(14)),
		layout.Rigid(u.para(fsSmall, "Each request is sent once first, with its scripts. Then they are resent as they went out, "+
			"without scripts, as fast as the server answers. Only numbers are kept: no responses, no history. "+
			fmt.Sprintf("At most %d at once, for 30 minutes.", runner.MaxLoadConcurrency), colMuted, font.Font{})),
		layout.Rigid(vgap(14)),
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(u.buttonWith(&s.startBtn, playIcon, "Start…", true, problem == "" && u.run == nil)),
				layout.Rigid(gap(12)),
				layout.Flexed(1, u.para(fsSmall, problem, colFail, font.Font{})),
			)
		}),
	)
}

// spanWords is seconds as people say them: 45 s, 5 min, 1 min 30 s.
func spanWords(d time.Duration) string {
	sec := int(d / time.Second)
	switch {
	case sec < 120:
		return fmt.Sprintf("%d s", sec)
	case sec%60 == 0:
		return fmt.Sprintf("%d min", sec/60)
	}
	return fmt.Sprintf("%d min %d s", sec/60, sec%60)
}

func (u *UI) loadAsk(gtx C) D {
	s := u.loads
	p := s.plan.Limited()
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(u.para(fsBody, fmt.Sprintf("This sends to the addresses below, %d at once for %s, as fast as the server answers.",
			p.Concurrency, spanWords(p.Duration)), colFg, font.Font{})),
		layout.Rigid(vgap(4)),
		layout.Rigid(u.para(fsBody, "Load only servers that are yours to load.", colWarn, boldFont)),
		layout.Rigid(vgap(12)),
		layout.Flexed(1, func(gtx C) D {
			gtx.Constraints.Min = image.Point{}
			return material.List(u.th, &s.targetList).Layout(gtx, len(s.targets), func(gtx C, i int) D {
				t := s.targets[i]
				return layout.Inset{Bottom: 4}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
						layout.Rigid(fixedWidth(70, u.label(fsCaption, t.Method, methodColor(t.Method), boldFont))),
						layout.Flexed(1, u.monoLabel(t.URL, colFg)),
					)
				})
			})
		}),
		layout.Rigid(vgap(12)),
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(u.buttonWith(&s.sendBtn, playIcon, "Send", true, u.run == nil)),
				layout.Rigid(gap(8)),
				layout.Rigid(u.button(&s.backBtn, "Back", false, true)),
			)
		}),
	)
}

func (u *UI) loadResults(gtx C) D {
	s := u.loads
	st := s.stats
	state, stateCol := "", colMuted
	switch d := s.done; {
	case s.running:
		p := s.plan.Limited()
		state = fmt.Sprintf("Running… %s of %s, %d at once", spanWords(time.Since(s.started).Truncate(time.Second)), spanWords(p.Duration), p.Concurrency)
		stateCol = colAccent
	case d == nil:
	case d.Error != "":
		state, stateCol = "Nothing was loaded: "+d.Error, colFail
	case d.Cancelled:
		state, stateCol = fmt.Sprintf("Stopped early after %s, %d at once.", report.Span(st.Elapsed), d.Senders), colWarn
	default:
		state = fmt.Sprintf("Done: %s, %d at once.", report.Span(st.Elapsed), d.Senders)
	}
	rows := []layout.FlexChild{layout.Rigid(u.para(fsBody, state, stateCol, font.Font{}))}
	if s.done != nil && s.done.Error != "" {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	}
	tile := func(label, value string, c color.NRGBA) layout.FlexChild {
		return layout.Rigid(fixedWidth(140, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(u.label(fsCaption, label, colMuted, boldFont)),
				layout.Rigid(vgap(2)),
				layout.Rigid(u.label(fsTitle, value, c, boldFont)),
			)
		}))
	}
	failCol := colFg
	if st.Failed > 0 {
		failCol = colFail
	}
	rows = append(rows,
		layout.Rigid(vgap(14)),
		layout.Rigid(func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				tile("REQUESTS", report.Count(st.Requests), colFg),
				tile("A SECOND", report.Count(int(st.RPS+0.5)), colFg),
				tile("FAILED", report.Count(st.Failed)+" ("+report.FailedShare(st)+")", failCol),
				tile("RECEIVED", report.Bytes(st.Bytes), colFg))
		}),
		layout.Rigid(vgap(12)),
		layout.Rigid(func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				tile("MEDIAN", report.Millis(st.P50), colFg),
				tile("95%", report.Millis(st.P95), colFg),
				tile("99%", report.Millis(st.P99), colFg),
				tile("SLOWEST", report.Millis(st.Max), colFg))
		}),
		layout.Rigid(vgap(16)),
		layout.Rigid(u.label(fsCaption, "REQUESTS EACH SECOND", colMuted, boldFont)),
		layout.Rigid(vgap(4)),
		layout.Rigid(u.loadChart),
	)
	if d := s.done; d != nil {
		codes := make([]int, 0, len(d.Status))
		for c := range d.Status {
			codes = append(codes, c)
		}
		slices.Sort(codes)
		var parts []layout.FlexChild
		for _, c := range codes {
			col := colFg
			if c >= 400 {
				col = colFail
			}
			parts = append(parts, layout.Rigid(func(gtx C) D {
				return layout.Inset{Right: 18}.Layout(gtx, u.label(fsBody, fmt.Sprintf("%d × %s", c, report.Count(d.Status[c])), col, font.Font{}))
			}))
		}
		if len(parts) > 0 {
			rows = append(rows, layout.Rigid(vgap(14)), layout.Rigid(u.label(fsCaption, "RESPONSES", colMuted, boldFont)),
				layout.Rigid(vgap(4)), layout.Rigid(func(gtx C) D { return textRow(gtx, parts...) }))
		}
		for i, e := range d.Errors {
			if i == 5 {
				break
			}
			if i == 0 {
				rows = append(rows, layout.Rigid(vgap(10)))
			}
			rows = append(rows, layout.Rigid(oneLine(u.th, fsSmall, report.Count(e.Count)+" × "+e.Text, colFail)))
		}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

// loadChart is a bar for each second: how many requests were answered, the failed ones in red.
func (u *UI) loadChart(gtx C) D {
	s := u.loads
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(110))
	paint.FillShape(gtx.Ops, colPanel, clip.Rect{Max: size}.Op())
	n := len(s.points)
	if n == 0 {
		return D{Size: size}
	}
	top := 1
	for _, p := range s.points {
		top = max(top, p.Requests)
	}
	slots := max(n, 30) // a short run doesn't get fat bars
	space := 0
	if size.X/slots >= 4 {
		space = 1
	}
	for i, p := range s.points {
		x0, x1 := i*size.X/slots, max((i+1)*size.X/slots-space, i*size.X/slots+1)
		h := p.Requests * (size.Y - 2) / top
		if p.Requests > 0 {
			h = max(h, 1)
		}
		bad := min(p.Failed, p.Requests) * h / max(p.Requests, 1)
		paint.FillShape(gtx.Ops, colAccent, clip.Rect{Min: image.Pt(x0, size.Y-h), Max: image.Pt(x1, size.Y-bad)}.Op())
		if bad > 0 {
			paint.FillShape(gtx.Ops, colFail, clip.Rect{Min: image.Pt(x0, size.Y-bad), Max: image.Pt(x1, size.Y)}.Op())
		}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return D{Size: size} }),
		layout.Rigid(vgap(3)),
		layout.Rigid(u.label(fsSmall, fmt.Sprintf("most %s a second · %s", report.Count(top), spanWords(time.Duration(n)*time.Second)), colMuted, font.Font{})),
	)
}
