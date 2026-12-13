package ui

import (
	"fmt"
	"image"
	"io"
	"os"
	"runtime"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/io/clipboard"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/runner"
)

// The devtools panel: console output, the requests sent this session and memory use.

const (
	devConsole = iota
	devNetwork
	devPerformance
)

var logLevels = []string{"log", "info", "warn", "error", "debug", "engine"}

type devtools struct {
	open  bool
	tab   int
	split split

	tabs                     [3]widget.Clickable
	clearBtn, copyBtn, close widget.Clickable
	filter                   widget.Editor
	levelDD                  dropdown
	level                    int // 1-based index into logLevels, 0 = all

	consoleText textView
	netText     map[int]*textView
	netHold     int // entries there were when one was opened: stay put until more arrive
	lines       []consoleLine
	linesOf     string // what lines was built from

	netList, perfList widget.List
	netOpen           map[int]bool
	netRows           map[int]*widget.Clickable

	sampled   time.Time
	sampling  bool
	own       uint64
	goStats   runtime.MemStats
	routines  int
	engine    runner.Memory
	engineErr string

	// CPU time at the last sample, to tell how busy the processor was since.
	cpuAt      time.Time
	ownCPU     time.Duration
	engineCPU  time.Duration
	enginePID  int
	ownLoad    float64 // percent of the whole machine; negative until there are two samples
	engineLoad float64
}

var started = time.Now()

// totals is what brugo costs the machine. brugo's own engine runs in brugo's process, so only a
// separate engine process (Node) is added to it.
func (d *devtools) totals() (mem uint64, cpu float64, separate bool) {
	mem, cpu = d.own, d.ownLoad
	separate = d.engine.PID != os.Getpid()
	if d.engineErr == "" && separate {
		mem += d.engine.RSS
		if cpu >= 0 && d.engineLoad >= 0 {
			cpu += d.engineLoad
		}
	}
	return mem, cpu, separate
}

// load is the share of all processors that busy time took over wall time, as Task Manager and
// Bruno count it.
func load(busy, wall time.Duration) float64 {
	if busy < 0 || wall <= 0 {
		return -1
	}
	return 100 * float64(busy) / float64(wall) / float64(runtime.NumCPU())
}

// measureCPU turns the CPU times of a new sample into loads.
func (d *devtools) measureCPU(now time.Time, own time.Duration, eng runner.Memory) {
	wall := now.Sub(d.cpuAt)
	engineCPU := time.Duration(eng.CPU) * time.Microsecond
	d.ownLoad, d.engineLoad = -1, -1
	if !d.cpuAt.IsZero() {
		d.ownLoad = load(own-d.ownCPU, wall)
		if eng.PID == d.enginePID {
			d.engineLoad = load(engineCPU-d.engineCPU, wall)
		}
	}
	d.cpuAt, d.ownCPU, d.engineCPU, d.enginePID = now, own, engineCPU, eng.PID
}

type consoleLine struct {
	at          time.Time
	level, text string
	first       bool // of its entry
}

// consoleLines applies the level and text filters and splits entries into lines.
func consoleLines(logs []runner.LogEntry, level, filter string) []consoleLine {
	filter = strings.ToLower(filter)
	var out []consoleLine
	for _, e := range logs {
		if (level != "" && e.Level != level) || !strings.Contains(strings.ToLower(e.Text), filter) {
			continue
		}
		for i, text := range strings.Split(strings.TrimRight(e.Text, "\n"), "\n") {
			out = append(out, consoleLine{at: e.At, level: e.Level, text: text, first: i == 0})
		}
	}
	return out
}

func matchNetwork(e runner.NetworkEntry, filter string) bool {
	s := fmt.Sprintf("%s %s %d %s %s", e.Method, e.URL, e.Status, e.StatusText, e.Rel)
	return strings.Contains(strings.ToLower(s), strings.ToLower(filter))
}

func (u *UI) consoleView() []consoleLine {
	d := &u.tools.dev
	level := ""
	if d.level > 0 {
		level = logLevels[d.level-1]
	}
	key := fmt.Sprintf("%d\x00%s\x00%s", u.engine.ConsoleRev(), level, d.filter.Text())
	if key != d.linesOf {
		logs, _ := u.engine.Console()
		d.lines, d.linesOf = consoleLines(logs, level, d.filter.Text()), key
	}
	return d.lines
}

func (u *UI) devtoolsPanel(gtx C) D {
	d := &u.tools.dev
	d.filter.SingleLine = true
	d.netList.Axis, d.perfList.Axis = layout.Vertical, layout.Vertical
	for i := range d.tabs {
		if d.tabs[i].Clicked(gtx) {
			d.tab = i
		}
	}
	if d.close.Clicked(gtx) {
		d.open = false
		gtx.Execute(invalidate)
	}
	if d.clearBtn.Clicked(gtx) {
		if d.tab == devNetwork {
			u.engine.ClearNetwork()
			d.netOpen, d.netRows = nil, nil
		} else {
			u.engine.ClearConsole()
		}
	}
	if d.copyBtn.Clicked(gtx) {
		var b strings.Builder
		for _, l := range u.consoleView() {
			fmt.Fprintf(&b, "%s %-6s %s\n", l.at.Format("15:04:05"), l.level, l.text)
		}
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(b.String()))})
		u.summary = "Console copied"
	}

	fill(gtx, colBg)
	return layout.Inset{Left: 12, Right: 12, Bottom: 4}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min = gtx.Constraints.Max
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(u.devtoolsBar),
			layout.Rigid(hline),
			layout.Rigid(vgap(4)),
			layout.Flexed(1, func(gtx C) D {
				switch d.tab {
				case devNetwork:
					return u.networkView(gtx)
				case devPerformance:
					return u.performanceView(gtx)
				}
				return u.consoleTab(gtx)
			}),
		)
	})
}

func (u *UI) devtoolsBar(gtx C) D {
	d := &u.tools.dev
	// In a narrow window the filter has a line of its own.
	below := d.tab != devPerformance && narrow(gtx, 640)
	filter := func(gtx C) D {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(360))
		dims := u.input(gtx, &d.filter, "Filter")
		dims.Size.X = gtx.Constraints.Min.X
		return dims
	}
	items := []layout.FlexChild{}
	for i, name := range []string{"Console", "Network", "Performance"} {
		items = append(items, layout.Rigid(u.tabButton(&d.tabs[i], name, d.tab == i)))
	}
	items = append(items, layout.Rigid(gap(14)))
	if d.tab == devPerformance {
		items = append(items, layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }))
	} else {
		if below {
			items = append(items, layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }))
		} else {
			items = append(items, layout.Flexed(1, filter))
		}
		if d.tab == devConsole {
			items = append(items, layout.Rigid(gap(6)), layout.Rigid(func(gtx C) D {
				gtx.Constraints.Min = image.Point{}
				dims, i, ok := u.dropdown(gtx, &d.levelDD, "Level", "All levels", logLevels, d.level-1)
				if ok {
					d.level = i + 1
					gtx.Execute(invalidate)
				}
				return dims
			}), layout.Rigid(gap(6)), layout.Rigid(u.button(&d.copyBtn, "Copy", false, true)))
		}
		items = append(items, layout.Rigid(gap(6)), layout.Rigid(u.button(&d.clearBtn, "Clear", false, true)))
	}
	items = append(items, layout.Rigid(gap(6)), layout.Rigid(u.iconButton(&d.close, closeIcon)))
	return layout.Inset{Bottom: 2, Top: 2}.Layout(gtx, func(gtx C) D {
		row := func(gtx C) D { return layout.Flex{Alignment: layout.Middle}.Layout(gtx, items...) }
		if !below {
			return row(gtx)
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(row), layout.Rigid(vgap(sp1)), layout.Rigid(filter))
	})
}

// column is a width that grows with the code font.
func column(dp float32, w layout.Widget) layout.Widget {
	return fixedWidth(unit.Dp(dp*codeScale*textScale), w)
}

func (u *UI) consoleTab(gtx C) D {
	lines := u.consoleView()
	if len(lines) == 0 {
		return u.para(fsBody, "Nothing logged. console.log in scripts and the engine's output show up here.", colMuted, font.Font{})(gtx)
	}
	d := &u.tools.dev
	build := func() [][]seg {
		shown := lines[max(len(lines)-maxConsoleShown, 0):]
		out := make([][]seg, len(shown))
		for i, l := range shown {
			col := colFg
			switch l.level {
			case "warn":
				col = colWarn
			case "error":
				col = colFail
			case "engine":
				col = colMuted
			}
			at, level := "", ""
			if l.first {
				at, level = l.at.Format("15:04:05"), l.level
			}
			out[i] = []seg{{fmt.Sprintf("%-10s", at), colMuted}, {fmt.Sprintf("%-8s", level), col}, {l.text, col}}
		}
		return out
	}
	return u.textView(gtx, &d.consoleText, d.linesOf, true, build)
}

// maxConsoleShown keeps the console's text within what an editor handles well.
const maxConsoleShown = 3000

type netLine struct {
	entry *runner.NetworkEntry
	head  bool
	title bool
	key   string
	text  string
}

func networkDetails(e *runner.NetworkEntry) []netLine {
	var out []netLine
	add := func(l netLine) {
		l.entry = e
		out = append(out, l)
	}
	section := func(name string, headers []runner.Header, body string) {
		if len(headers) == 0 && body == "" {
			return
		}
		add(netLine{title: true, text: name})
		for _, h := range headers {
			add(netLine{key: h.Key, text: h.Value})
		}
		if body != "" {
			if pretty, ok := prettyJSON(body); ok {
				body = pretty
			}
			for _, l := range splitLines(body) {
				add(netLine{text: l})
			}
		}
	}
	if e.Error != "" {
		section("ERROR", nil, e.Error)
	}
	add(netLine{title: true, text: e.Rel})
	add(netLine{text: e.Method + " " + e.URL})
	section("REQUEST", e.ReqHeaders, e.ReqBody)
	section("RESPONSE", e.Headers, e.Body)
	return out
}

func (u *UI) networkView(gtx C) D {
	d := &u.tools.dev
	entries := u.engine.Network()
	if d.netOpen == nil {
		d.netOpen, d.netRows, d.netText = map[int]bool{}, map[int]*widget.Clickable{}, map[int]*textView{}
	}
	// Entries the engine no longer keeps take their rows and views with them.
	if len(entries) > 0 && len(d.netRows) > 2*len(entries) {
		for id := range d.netRows {
			if id < entries[0].ID {
				delete(d.netRows, id)
				delete(d.netOpen, id)
				delete(d.netText, id)
			}
		}
	}
	var lines []netLine
	for i := range entries {
		e := &entries[i]
		if !matchNetwork(*e, d.filter.Text()) {
			continue
		}
		if d.netRows[e.ID] == nil {
			d.netRows[e.ID] = &widget.Clickable{}
		}
		if d.netRows[e.ID].Clicked(gtx) {
			d.netOpen[e.ID] = !d.netOpen[e.ID]
			d.netHold = len(entries)
		}
		lines = append(lines, netLine{entry: e, head: true})
		if d.netOpen[e.ID] {
			lines = append(lines, netLine{entry: e})
		}
	}
	if len(lines) == 0 {
		msg := "No requests sent yet in this session."
		if len(entries) > 0 {
			msg = "No request matches the filter."
		}
		return u.para(fsBody, msg, colMuted, font.Font{})(gtx)
	}
	list := func(gtx C, i int) D {
		l := lines[i]
		if l.head {
			return u.networkHead(gtx, l.entry, d.netRows[l.entry.ID], d.netOpen[l.entry.ID])
		}
		id := l.entry.ID
		if d.netText[id] == nil {
			d.netText[id] = &textView{}
		}
		return layout.Inset{Left: 18, Top: 4, Bottom: 8, Right: 12}.Layout(gtx, func(gtx C) D {
			return u.textBlock(gtx, d.netText[id], fmt.Sprint(id), func() [][]seg {
				var out [][]seg
				for _, n := range networkDetails(l.entry) {
					switch {
					case n.title:
						out = append(out, []seg{{n.text, colMuted}})
					case n.key != "":
						out = append(out, []seg{{n.key + ": ", colCyan}, {n.text, colFg}})
					default:
						out = append(out, []seg{{n.text, colFg}})
					}
				}
				return out
			})
		})
	}
	if len(entries) == d.netHold {
		d.netList.ScrollToEnd = false
		return material.List(u.th, &d.netList).Layout(gtx, len(lines), list)
	}
	return u.followList(gtx, &d.netList, len(lines), list)
}

func (u *UI) networkHead(gtx C, e *runner.NetworkEntry, c *widget.Clickable, open bool) D {
	mark := chevronRight
	if open {
		mark = chevronDown
	}
	status, col := fmt.Sprint(e.Status), statusColor(e.Status)
	if e.Status == 0 {
		status = "failed"
	}
	return c.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Inset{Top: 2, Bottom: 2}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
				layout.Rigid(fixedWidth(18, icon(9, mark(colMuted)))),
				layout.Rigid(column(76, u.monoLabel(e.At.Format("15:04:05"), colMuted))),
				layout.Rigid(column(64, u.monoLabel(e.Method, methodColor(e.Method)))),
				layout.Rigid(column(56, u.monoLabel(status, col))),
				layout.Rigid(column(76, u.monoLabel(fmt.Sprintf("%.0f ms", e.DurationMs), colMuted))),
				layout.Rigid(column(80, u.monoLabel(humanBytes(e.Size), colMuted))),
				layout.Flexed(1, func(gtx C) D {
					l := material.Label(u.th, codeSp(13), e.URL)
					l.Font, l.MaxLines = monoFont, 1
					return l.Layout(gtx)
				}),
			)
		})
	})
}

// sample reads the memory figures off the UI goroutine.
func (u *UI) sample() {
	d := &u.tools.dev
	d.sampling = true
	go func() {
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		own, routines := runner.ResidentMemory(), runtime.NumGoroutine()
		eng, err := u.engine.EngineMemory()
		cpu, at := runner.CPUTime(), time.Now()
		u.post(func() {
			d.sampling, d.sampled = false, time.Now()
			d.measureCPU(at, cpu, eng)
			d.goStats, d.own, d.routines, d.engine, d.engineErr = m, own, routines, eng, ""
			if err != nil {
				d.engineErr = "no resident engine: bru is started for each run"
			}
		})
	}()
}

func (u *UI) performanceView(gtx C) D {
	d := &u.tools.dev
	if !d.sampling {
		if gtx.Now.Sub(d.sampled) >= time.Second {
			u.sample()
		} else {
			gtx.Execute(op.InvalidateCmd{At: d.sampled.Add(time.Second)})
		}
	}
	if d.sampled.IsZero() {
		return u.para(fsBody, "Measuring…", colMuted, font.Font{})(gtx)
	}
	mb := func(n uint64) string {
		if n == 0 {
			return "not measured on this system"
		}
		return humanBytes(int(n))
	}
	percent := func(v float64) string {
		if v < 0 {
			return "…"
		}
		return fmt.Sprintf("%.1f %%", v)
	}
	line := func(name, value string) layout.FlexChild {
		return u.field(name, u.label(fsBody, value, colFg, font.Font{}))
	}
	head := func(s string) layout.FlexChild {
		return layout.Rigid(func(gtx C) D {
			return layout.Inset{Bottom: 8, Top: 4}.Layout(gtx, u.label(fsSmall, s, colMuted, boldFont))
		})
	}
	column := func(rows ...layout.FlexChild) layout.Widget {
		return func(gtx C) D { return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...) }
	}
	total, busy, separate := d.totals()
	summary := column(head("TOTAL"),
		line("Memory", mb(total)),
		line("CPU", percent(busy)),
		line("Uptime", gtx.Now.Sub(started).Truncate(time.Second).String()),
	)
	engine := column(head("ENGINE (NODE)"), line("Status", d.engineErr))
	if d.engineErr == "" {
		engine = column(head("ENGINE (NODE)"),
			line("Resident memory", mb(d.engine.RSS)),
			line("CPU", percent(d.engineLoad)),
			line("JS heap in use", mb(d.engine.HeapUsed)),
			line("JS heap reserved", mb(d.engine.HeapTotal)),
			line("Process ID", fmt.Sprint(d.engine.PID)),
		)
	}
	return material.List(u.th, &d.perfList).Layout(gtx, 1, func(gtx C, _ int) D {
		app := column(head("BRUGO"),
			line("Resident memory", mb(d.own)),
			line("CPU", percent(d.ownLoad)),
			line("Go heap in use", mb(d.goStats.HeapAlloc)),
			line("Obtained by Go", mb(d.goStats.Sys)),
			line("Goroutines", fmt.Sprint(d.routines)),
		)
		columns := []layout.Widget{summary, app}
		if separate || d.engineErr != "" {
			columns = append(columns, engine)
		}
		stacked := narrow(gtx, 720)
		children := make([]layout.FlexChild, len(columns))
		for i, c := range columns {
			if stacked {
				children[i] = layout.Rigid(c)
			} else {
				children[i] = layout.Flexed([]float32{0.3, 0.35, 0.35}[i], c)
			}
		}
		if stacked {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		}
		return layout.Flex{}.Layout(gtx, children...)
	})
}

// followList is a log: entries stack from the top, and once they overflow the view stays on the
// newest unless it was scrolled away. (ScrollToEnd alone would hang a short log from the bottom.)
func (u *UI) followList(gtx C, l *widget.List, n int, row func(gtx C, i int) D) D {
	dims := material.List(u.th, l).Layout(gtx, n, row)
	p := l.Position
	overflows := p.Count < n || p.First > 0 || p.Offset > 0 || p.OffsetLast < 0
	if overflows != l.ScrollToEnd {
		l.ScrollToEnd = overflows
		l.Position.BeforeEnd = false
		gtx.Execute(op.InvalidateCmd{})
	}
	return dims
}
