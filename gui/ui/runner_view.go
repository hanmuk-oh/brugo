package ui

import (
	"fmt"
	"image"
	"image/color"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

func (u *UI) runnerView(gtx C) D {
	s := u.runs
	if s.col != u.col {
		u.syncPicks()
	}
	if s.closeBtn.Clicked(gtx) {
		u.closeRunner()
		gtx.Execute(op.InvalidateCmd{})
		return D{Size: gtx.Constraints.Max}
	}
	if s.configBtn.Clicked(gtx) {
		s.results = false
		u.loadTags()
	}
	if s.resultsBtn.Clicked(gtx) {
		s.results = true
	}
	if s.cancelBtn.Clicked(gtx) && u.run != nil {
		u.run.Cancel()
	}
	if s.againBtn.Clicked(gtx) {
		u.runAgain()
	}
	if s.saveBtn.Clicked(gtx) {
		u.saveReport()
	}
	if s.runBtn.Clicked(gtx) && s.invalid() == "" {
		u.startPlan(u.screenPlan())
	}
	return layout.Inset{Left: 16, Right: 16, Top: 10, Bottom: 8}.Layout(gtx, func(gtx C) D {
		body := u.runnerConfig
		if s.results {
			body = u.runnerResults
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(u.runnerHeader),
			layout.Rigid(vgap(10)),
			layout.Rigid(hline),
			layout.Flexed(1, body),
		)
	})
}

func (u *UI) runnerHeader(gtx C) D {
	s := u.runs
	items := []layout.FlexChild{
		layout.Rigid(u.label(fsTitle, "Runner", colFg, boldFont)),
		layout.Rigid(gap(12)),
		layout.Flexed(1, func(gtx C) D {
			l := material.Label(u.th, fsBody, u.runnerTitle())
			l.Color, l.MaxLines = colMuted, 1
			return l.Layout(gtx)
		}),
	}
	add := func(b *widget.Clickable, label string, primary, enabled bool) {
		items = append(items, layout.Rigid(gap(6)), layout.Rigid(u.button(b, label, primary, enabled)))
	}
	switch {
	case s.results && s.running:
		add(&s.cancelBtn, "Cancel run", false, true)
	case s.results:
		items = append(items, layout.Rigid(gap(6)), layout.Rigid(u.buttonWith(&s.againBtn, playIcon, "Run again", true, u.run == nil)))
		if s.done != nil {
			add(&s.saveBtn, "Save report", false, true)
		}
		add(&s.configBtn, "Configure", false, true)
	case s.running:
		add(&s.resultsBtn, "Show the run", false, true)
	case s.done != nil:
		add(&s.resultsBtn, "Last results", false, true)
	}
	add(&s.closeBtn, "Close", false, true)
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, items...)
}

// ---------------------------------------------------------------- configuration

func (u *UI) runnerConfig(gtx C) D {
	return layout.Flex{}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			return layout.Inset{Top: 10, Right: 14}.Layout(gtx, u.runnerPicks)
		}),
		layout.Rigid(vline),
		layout.Rigid(func(gtx C) D {
			w := min(gtx.Dp(340), gtx.Constraints.Max.X/2)
			gtx.Constraints = layout.Exact(image.Pt(w, gtx.Constraints.Max.Y))
			return layout.Inset{Top: 12, Left: 16}.Layout(gtx, u.runnerOptions)
		}),
	)
}

func (u *UI) runnerPicks(gtx C) D {
	s := u.runs
	u.modeEvents(gtx)
	listed := s.listed()
	if s.allBtn.Clicked(gtx) {
		for _, p := range listed {
			p.on.Value = true
		}
	}
	if s.noneBtn.Clicked(gtx) {
		for _, p := range listed {
			p.on.Value = false
		}
	}
	if s.orderBtn.Clicked(gtx) {
		u.resetOrder()
		listed = s.listed()
	}
	for _, p := range listed {
		if p.up.Clicked(gtx) {
			s.move(p, -1)
		}
		if p.down.Clicked(gtx) {
			s.move(p, 1)
		}
	}
	listed = s.listed()
	s.folderEvents(gtx, listed)
	rows := append([]pickRow{{top: true}}, s.treeRows(listed)...)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(u.button(&s.allBtn, "Select all", false, true)),
				layout.Rigid(gap(6)),
				layout.Rigid(u.button(&s.noneBtn, "Select none", false, true)),
				layout.Rigid(gap(6)),
				layout.Rigid(u.button(&s.orderBtn, "Reset order", false, s.reordered)),
				layout.Rigid(gap(8)),
				layout.Flexed(1, func(gtx C) D {
					count := fmt.Sprintf("%d/%d selected", len(s.chosen()), len(listed))
					return layout.E.Layout(gtx, oneLine(u.th, fsBody, count, colMuted))
				}),
			)
		}),
		layout.Rigid(vgap(8)),
		layout.Flexed(1, func(gtx C) D {
			if len(listed) == 0 {
				return u.para(fsBody, "No requests here.", colMuted, font.Font{})(gtx)
			}
			return material.List(u.th, &s.pickList).Layout(gtx, len(rows), func(gtx C, i int) D {
				if i >= len(rows) {
					return D{}
				}
				row := rows[i]
				if row.top {
					return u.runnerTop(gtx)
				}
				indent, p := folderIndent(row.depth), row.pick
				if p == nil {
					parent := s.dirOf(parentDir(row.folder))
					return u.railed(gtx, indent, s.parallel[parent], func(gtx C) D { return u.runnerFolder(gtx, listed, row) })
				}
				return u.railed(gtx, indent, s.parallel[parentDir(p.rel)], func(gtx C) D {
					return u.runnerPick(gtx, p, p == listed[0], p == listed[len(listed)-1])
				})
			})
		}),
	)
}

func (u *UI) runnerPick(gtx C, p *runPick, first, last bool) D {
	s := u.runs
	passes := s.passesTags(p.rel)
	arrow := func(b *widget.Clickable, sym glyphFn, off bool) layout.Widget {
		return u.smallIcon(b, sym, &colFg, !off)
	}
	return layout.Inset{Top: 1, Bottom: 1, Right: 8}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Min = image.Point{}
				if !passes {
					gtx = gtx.Disabled()
				}
				return u.checkBox(&p.on, "")(gtx)
			}),
			layout.Rigid(gap(4)),
			layout.Flexed(1, func(gtx C) D {
				name, col := p.name, colFg
				if !p.on.Value || !passes {
					col = colMuted
				}
				return textRow(gtx,
					layout.Rigid(fixedWidth(56, u.label(fsCaption, p.method, methodColor(p.method), font.Font{Typeface: codeFaces, Weight: font.Bold}))),
					layout.Rigid(oneLine(u.th, fsBody, name, col)),
					layout.Rigid(gap(10)),
					layout.Flexed(1, func(gtx C) D {
						note := "" // the folder is in the header above
						if t := s.tags[p.rel]; len(t) > 0 {
							note = strings.TrimSpace(note + "  #" + strings.Join(t, " #"))
						}
						if !passes {
							note = "left out by tags  " + note
						}
						return oneLine(u.th, fsSmall, note, colMuted)(gtx)
					}),
				)
			}),
			layout.Rigid(arrow(&p.up, arrowUp, first)),
			layout.Rigid(arrow(&p.down, arrowDown, last)),
		)
	})
}

func oneLine(th *material.Theme, size unit.Sp, txt string, c color.NRGBA) layout.Widget {
	return func(gtx C) D {
		l := material.Label(th, size, txt)
		l.Color, l.MaxLines = c, 1
		return l.Layout(gtx)
	}
}

func (u *UI) runnerOptions(gtx C) D {
	s := u.runs
	if s.tags == nil && s.tagsErr == nil {
		u.loadTags() // it couldn't be done while something was running
	}
	resident := u.engine.Resident()
	heading := func(t string) layout.Widget { return u.label(fsCaption, t, colMuted, boldFont) }
	note := func(t string, c color.NRGBA) layout.Widget { return u.para(fsSmall, t, c, font.Font{}) }
	field := func(label string, e *widget.Editor) layout.Widget {
		return func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, u.label(fsBody, label, colFg, font.Font{})),
				layout.Rigid(fixedWidth(96, func(gtx C) D { return u.input(gtx, e, "") })),
			)
		}
	}
	var items []layout.Widget
	space := func(h unit.Dp, w layout.Widget) {
		items = append(items, func(gtx C) D { return layout.Inset{Top: h, Right: 4}.Layout(gtx, w) })
	}

	if s.hasSubfolder() {
		space(0, u.check(&s.subfolders, "Include subfolders"))
	}
	space(6, u.check(&s.bail, "Stop after the first failure"))
	space(12, field("Delay between requests (ms)", &s.delay))
	if resident || u.engine.Status() == "starting engine…" {
		space(8, field("Iterations", &s.iterations))
		space(8, field("Max parallel requests", &s.concurrency))
		space(4, note("Each folder runs in order or in parallel: click the icon beside it. Variables set by requests running in parallel arrive in no particular order.", colMuted))
		if n, ok := number(&s.concurrency, runner.DefaultConcurrency, 1, maxParallel); ok {
			if n == runner.DefaultConcurrency {
				n = 0
			}
			if n != u.cfg.Concurrency {
				u.cfg.Concurrency = n
				u.saveConfig()
			}
		}
	} else {
		space(8, note("Parallel folders, iterations, tag filters and live results need the resident engine. bru runs everything in order.", colWarn))
	}

	if tags := s.allTags(); len(tags) > 0 {
		space(16, heading("TAGS"))
		var chips []layout.Widget
		for _, t := range tags {
			b := s.chips[t]
			if b == nil {
				b = &widget.Clickable{}
				s.chips[t] = b
			}
			if b.Clicked(gtx) {
				s.tagState[t] = (s.tagState[t] + 1) % 3
			}
			chips = append(chips, u.tagChip(b, t, s.tagState[t]))
		}
		space(6, func(gtx C) D { return u.tabRow(gtx, chips) })
		space(4, note("Click a tag to run only requests that have it, again to leave those out, again to ignore it.", colMuted))
	} else if s.tagsErr != nil && resident {
		space(16, note("Can't read tags: "+s.tagsErr.Error(), colFail))
	}

	// The button stays put below the settings, which scroll when the window is short.
	chosen := s.chosen()
	unsaved := 0
	for _, rel := range chosen {
		if p := u.pageFor(rel); p != nil && p.draft != nil {
			if p.draft.refreshDirty(); p.draft.dirty {
				unsaved++
			}
		}
	}
	if unsaved > 0 {
		space(14, note(fmt.Sprintf("Unsaved edits in %d of these: the saved files are run.", unsaved), colWarn))
	}
	bad := s.invalid()
	if bad != "" {
		space(14, note(bad, colFail))
	}
	label := fmt.Sprintf("Run %d requests", len(chosen))
	if len(chosen) == 1 {
		label = "Run 1 request"
	}
	hint := "Ctrl+Enter"
	if u.run != nil {
		hint = "Another run is still going."
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			return material.List(u.th, &s.optionList).Layout(gtx, len(items), func(gtx C, i int) D { return items[i](gtx) })
		}),
		layout.Rigid(vgap(10)),
		layout.Rigid(func(gtx C) D {
			gtx.Constraints.Min = image.Point{}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(u.buttonWith(&s.runBtn, playIcon, label, true, u.run == nil && len(chosen) > 0 && bad == "")),
				layout.Rigid(gap(10)),
				layout.Rigid(u.label(fsSmall, hint, colMuted, font.Font{})),
			)
		}),
	)
}

func (s *runnerScreen) hasSubfolder() bool {
	for _, p := range s.picks {
		if parentDir(p.rel) != s.dir {
			return true
		}
	}
	return false
}

func (u *UI) tagChip(b *widget.Clickable, tag string, state int) layout.Widget {
	return func(gtx C) D {
		return layout.Inset{Right: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
			return b.Layout(gtx, func(gtx C) D {
				bg, fg, txt := colRow, colFg, tag
				switch state {
				case tagInclude:
					bg, fg, txt = colPass, colBg, "+ "+tag
				case tagExclude:
					bg, fg, txt = colFail, colBg, "− "+tag
				}
				return card(gtx, bg, chipH/2, func(gtx C) D {
					return layout.Inset{Top: 3, Bottom: 3, Left: 10, Right: 10}.Layout(gtx, u.label(fsSmall, txt, fg, font.Font{}))
				})
			})
		})
	}
}

// ---------------------------------------------------------------- results

func (u *UI) runnerResults(gtx C) D {
	s := u.runs
	for i := range s.filters {
		if s.filters[i].Clicked(gtx) {
			s.filter = i
			s.rowList.Position = layout.Position{}
		}
	}
	for _, row := range s.rows {
		if row.click.Clicked(gtx) {
			s.selected = row
		}
	}
	c := s.count()
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(vgap(10)),
		layout.Rigid(func(gtx C) D { return u.runSummary(gtx, c) }),
		layout.Rigid(vgap(6)),
		layout.Rigid(func(gtx C) D {
			names := []string{"All", "Passed", "Failed", "Skipped"}
			counts := []int{c.total(), c.passed, c.failed, c.skipped}
			var tabs []layout.FlexChild
			for i, name := range names {
				tabs = append(tabs, layout.Rigid(u.tabButton(&s.filters[i], fmt.Sprintf("%s (%d)", name, counts[i]), s.filter == i)))
			}
			return layout.Flex{}.Layout(gtx, tabs...)
		}),
		layout.Rigid(hline),
		layout.Flexed(1, func(gtx C) D {
			return s.split.layout(gtx, false,
				func(gtx C) D {
					return layout.Inset{Top: 6, Right: 4}.Layout(gtx, u.runRows)
				},
				func(gtx C) D {
					return layout.Inset{Top: 10, Left: 8}.Layout(gtx, u.runDetail)
				})
		}),
	)
}

func (u *UI) runSummary(gtx C, c runCount) D {
	s := u.runs
	took := s.took
	if s.running {
		took = time.Since(u.runStart)
	}
	part := func(txt string, col color.NRGBA, f font.Font) layout.FlexChild {
		return layout.Rigid(func(gtx C) D {
			return layout.Inset{Right: 16}.Layout(gtx, u.label(fsBody, txt, col, f))
		})
	}
	tone := func(n int, col color.NRGBA) color.NRGBA {
		if n == 0 {
			return colMuted
		}
		return col
	}
	items := []layout.FlexChild{
		part(fmt.Sprintf("%d passed", c.passed), tone(c.passed, colPass), boldFont),
		part(fmt.Sprintf("%d failed", c.failed), tone(c.failed, colFail), boldFont),
		part(fmt.Sprintf("%d skipped", c.skipped), tone(c.skipped, colWarn), boldFont),
	}
	planned := len(s.plan.Paths) * s.plan.Iterations
	progress := fmt.Sprintf("%d requests", c.total())
	if s.running {
		progress = fmt.Sprintf("%d of %d done", c.total()-c.running, planned)
		if c.running > 1 {
			progress += fmt.Sprintf(" · %d running", c.running)
		}
	}
	items = append(items, part(progress, colFg, font.Font{}))
	if c.tests > 0 {
		items = append(items, part(fmt.Sprintf("Tests %d/%d", c.testsOK, c.tests), colFg, font.Font{}))
	}
	if c.asserts > 0 {
		items = append(items, part(fmt.Sprintf("Assertions %d/%d", c.assertsOK, c.asserts), colFg, font.Font{}))
	}
	items = append(items, part(seconds(took), colMuted, font.Font{}))

	msg, col := "", colWarn
	if d := s.done; d != nil && !s.running {
		switch {
		case d.Error != "":
			msg, col = "The run failed: "+d.Error+" (see the Log tab of a result)", colFail
			if len(s.rows) == 0 || c.passed+c.failed == 0 {
				msg = "The run failed: " + d.Error
			}
		case d.Halt == runner.HaltCancelled:
			msg = "Cancelled."
		case d.Halt == runner.HaltFailure:
			msg = "Stopped after the first failure."
		case d.Halt == runner.HaltScript:
			msg = "Stopped by a script (bru.runner.stopExecution)."
		}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return textRow(gtx, items...) }),
		layout.Rigid(func(gtx C) D {
			if msg == "" {
				return D{}
			}
			return layout.Inset{Top: 4}.Layout(gtx, u.para(fsBody, msg, col, font.Font{}))
		}),
	)
}

func seconds(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%d ms", d.Milliseconds())
	}
	return fmt.Sprintf("%.1f s", d.Seconds())
}

// outcome is a row's mark, its colour and the word for its status.
func (row *runRow) outcome() (mark glyphFn, col color.NRGBA, status string, statusCol color.NRGBA) {
	r := row.result
	switch {
	case r == nil:
		return smallDot, colAccent, "running", colAccent
	case r.Skipped:
		return minusIcon, colMuted, "skipped", colMuted
	}
	mark, col = checkIcon, colPass
	if !r.Passed {
		mark, col = closeIcon, colFail
	}
	if r.Status == 0 {
		return mark, col, "error", colFail
	}
	return mark, col, fmt.Sprint(r.Status), statusColor(r.Status)
}

func (u *UI) runRows(gtx C) D {
	s := u.runs
	rows := s.filtered()
	if len(rows) == 0 {
		msg := "Nothing here."
		if s.running {
			msg = "Waiting for results…"
		}
		return u.para(fsBody, msg, colMuted, font.Font{})(gtx)
	}
	return material.List(u.th, &s.rowList).Layout(gtx, len(rows), func(gtx C, i int) D {
		if i >= len(rows) {
			return D{}
		}
		line := func(gtx C) D { return u.runLine(gtx, rows[i]) }
		if s.plan.Iterations < 2 || i > 0 && rows[i-1].iteration == rows[i].iteration {
			return line(gtx)
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 8, Bottom: 2, Left: 10}.Layout(gtx,
					u.label(fsCaption, fmt.Sprintf("ITERATION %d", rows[i].iteration+1), colMuted, boldFont))
			}),
			layout.Rigid(line),
		)
	})
}

func (u *UI) runLine(gtx C, rr *runRow) D {
	s := u.runs
	mark, markCol, status, statusCol := rr.outcome()
	r := rr.result
	ms, checks, checksCol, errMsg := "", "", colMuted, ""
	if r != nil && !r.Skipped {
		ms = fmt.Sprintf("%.0f ms", r.DurationMs)
		errMsg = r.Error
		if len(r.Checks) > 0 {
			pass := 0
			for _, c := range r.Checks {
				if c.Pass {
					pass++
				}
			}
			checks, checksCol = fmt.Sprintf("%d/%d", pass, len(r.Checks)), colPass
			if pass < len(r.Checks) {
				checksCol = colFail
			}
		}
	}
	right := func(w unit.Dp, txt string, col color.NRGBA) layout.Widget {
		return fixedWidth(w, func(gtx C) D {
			return layout.E.Layout(gtx, oneLine(u.th, fsSmall, txt, col))
		})
	}
	return row(gtx, &rr.click, s.selected == rr, 5, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				cells := []layout.FlexChild{
					layout.Rigid(fixedWidth(16, icon(9, mark(markCol)))),
					layout.Rigid(fixedWidth(50, u.label(fsCaption, rr.method, methodColor(rr.method), font.Font{Typeface: codeFaces, Weight: font.Bold}))),
					layout.Flexed(1, oneLine(u.th, fsBody, rr.name, colFg)),
				}
				if !narrow(gtx, 240) {
					cells = append(cells, layout.Rigid(right(34, checks, checksCol)))
				}
				cells = append(cells, layout.Rigid(right(52, status, statusCol)))
				if !narrow(gtx, 300) {
					cells = append(cells, layout.Rigid(right(58, ms, colMuted)))
				}
				return layout.Flex{Alignment: layout.Baseline}.Layout(gtx, cells...)
			}),
			layout.Rigid(func(gtx C) D {
				note, col := parentDir(rr.rel), colMuted
				if errMsg != "" {
					note, col = errMsg, colFail
				}
				if note == "" {
					return D{}
				}
				return layout.Inset{Left: 66}.Layout(gtx, oneLine(u.th, fsCaption, note, col))
			}),
		)
	})
}

func (u *UI) runDetail(gtx C) D {
	s := u.runs
	row := s.selected
	hint := func(t string) D { return u.para(fsBody, t, colMuted, font.Font{})(gtx) }
	if row == nil {
		return hint("Select a result to see its response, headers and tests.")
	}
	title := row.name
	if s.plan.Iterations > 1 {
		title += fmt.Sprintf("  ·  iteration %d", row.iteration+1)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
				layout.Flexed(1, oneLine(u.th, fsTitle, title, colFg)),
				layout.Rigid(u.label(fsSmall, row.rel, colMuted, font.Font{})),
			)
		}),
		layout.Rigid(vgap(8)),
		layout.Flexed(1, func(gtx C) D {
			gtx.Constraints.Min = image.Point{}
			switch r := row.result; {
			case r == nil:
				return u.para(fsBody, "Running…", colMuted, font.Font{})(gtx)
			case r.Skipped:
				why := r.StatusText
				if strings.HasSuffix(why, "-halted") {
					why = "Cancelled while the request was in flight"
				}
				return u.para(fsBody, "Skipped. "+why, colMuted, font.Font{})(gtx)
			default:
				gtx.Constraints.Min = gtx.Constraints.Max
				return u.resultPane(gtx, r, row.rel)
			}
		}),
	)
}

func folderIndent(depth int) unit.Dp { return unit.Dp(22 * depth) }
