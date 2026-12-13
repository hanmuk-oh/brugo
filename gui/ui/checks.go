package ui

import (
	"fmt"
	"strconv"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// Test and assertion results: a summary in the response header, the list in the Tests tab.

func failedChecks(checks []runner.Check) int {
	n := 0
	for _, c := range checks {
		if !c.Pass {
			n++
		}
	}
	return n
}

// summarizeChecks says how the checks went; the mark before it is drawn.
func summarizeChecks(checks []runner.Check) string {
	if bad := failedChecks(checks); bad > 0 {
		return fmt.Sprintf("%d of %d tests failed", bad, len(checks))
	}
	return fmt.Sprintf("%d/%d tests passed", len(checks), len(checks))
}

func checksText(checks []runner.Check) string {
	var b strings.Builder
	for _, c := range checks {
		sym := "✓"
		if !c.Pass {
			sym = "×"
		}
		b.WriteString(sym + " " + c.Msg + "\n")
	}
	return b.String()
}

// checkSummary is the pass/fail line in the header; clicking it opens the Tests tab.
func (u *UI) checkSummary(checks []runner.Check) layout.Widget {
	return func(gtx C) D {
		b := &u.extra.checksBtn
		if b.Clicked(gtx) {
			u.tab = TabTests
		}
		col := colPass
		if failedChecks(checks) > 0 {
			col = colFail
		}
		mark := checkIcon
		if failedChecks(checks) > 0 {
			mark = closeIcon
		}
		return b.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(icon(10, mark(col))),
				layout.Rigid(gap(5)),
				layout.Rigid(u.label(fsBody, summarizeChecks(checks), col, boldFont)),
			)
		})
	}
}

// tabs is the row that picks what the response pane shows.
func (u *UI) tabs(r *runner.Result, key string) layout.Widget {
	return func(gtx C) D {
		for i := range u.tabBtns {
			if u.tabBtns[i].Clicked(gtx) {
				u.tab = Tab(i)
			}
		}
		headers, badge := "Headers", ""
		if r != nil {
			headers = fmt.Sprintf("Headers (%d)", len(r.Headers))
			if bad := failedChecks(r.Checks); bad > 0 {
				badge = strconv.Itoa(bad)
			}
		}
		names := map[Tab]string{
			TabBody: "Body", TabHeaders: headers, TabTests: "Tests", TabHistory: "History",
			TabLog: "Log", TabVars: fmt.Sprintf("Variables (%d)", len(u.vars)), TabTimeline: "Timeline",
		}
		var items []layout.Widget
		current := -1
		for _, t := range []Tab{TabBody, TabHeaders, TabTests, TabHistory, TabLog, TabVars, TabTimeline} {
			if t == TabHistory && u.runnerShown() {
				continue
			}
			if u.tab == t {
				current = len(items)
			}
			if t == TabTests {
				items = append(items, u.badgeTab(&u.tabBtns[t], names[t], badge, u.tab == t))
				continue
			}
			items = append(items, u.tabButton(&u.tabBtns[t], names[t], u.tab == t))
		}
		return u.respStrip.layout(u, gtx, items, current)
	}
}

func (u *UI) testsView(gtx C, r *runner.Result) D {
	if u.extra.checksOf != r { // another response: start at the top
		u.extra.checksOf, u.checks.Position = r, layout.Position{}
	}
	return boxed(gtx, func(gtx C) D {
		if r == nil || len(r.Checks) == 0 {
			return u.para(fsBody, "No tests or assertions for this response", colMuted, font.Font{})(gtx)
		}
		return material.List(u.th, &u.checks).Layout(gtx, len(r.Checks), func(gtx C, i int) D {
			c := r.Checks[i]
			sym, col := checkIcon, colPass
			if !c.Pass {
				sym, col = closeIcon, colFail
			}
			return layout.Inset{Top: 2, Bottom: 2}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(fixedWidth(18, icon(10, sym(col)))),
					layout.Flexed(1, u.para(fsBody, c.Msg, colFg, font.Font{})),
				)
			})
		})
	})
}
