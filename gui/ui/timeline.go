package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// The Timeline tab: what was sent for a request since brugo started. Only the request and the
// outcome are kept, not response bodies.

const (
	maxHistory = 100      // sends kept per request
	maxSentLen = 16 << 10 // request body bytes kept per send
	maxSends   = 2000     // sends kept over all requests
)

// capSends drops the oldest sends once there are too many in all.
func (u *UI) capSends() {
	total := 0
	for _, l := range u.extra.history {
		total += len(l)
	}
	for ; total > maxSends; total-- {
		oldest := ""
		for k, l := range u.extra.history {
			if len(l) > 0 && (oldest == "" || l[0].at.Before(u.extra.history[oldest][0].at)) {
				oldest = k
			}
		}
		if l := u.extra.history[oldest]; len(l) > 1 {
			u.extra.history[oldest] = slices.Delete(l, 0, 1)
		} else {
			delete(u.extra.history, oldest)
		}
	}
}

type sendRecord struct {
	at                 time.Time
	method, url        string
	status             int
	statusText, errMsg string
	skipped            bool
	ms                 float64
	size               int
	headers            []runner.Header
	body               string

	open  bool
	click widget.Clickable
	text  textView // the expanded details, selectable
}

func (u *UI) historyKey(rel string) string { return u.col.Root + "\x00" + rel }

// gotResult takes in one finished request of a run.
func (u *UI) gotResult(rel string, r *runner.Result) {
	if !r.Skipped { // a skipped or cancelled request leaves the last response up
		u.results[rel] = r
		at := r.Started
		if at.IsZero() {
			at = u.runStart
		}
		u.keepResponse(rel, r, at)
		if u.bodies.shown != r {
			u.bodies.park(r)
		}
	}
	rec := &sendRecord{
		at: r.Started, method: r.Method, url: r.URL, status: r.Status, statusText: r.StatusText,
		errMsg: r.Error, skipped: r.Skipped, ms: r.DurationMs, size: r.Size,
		headers: r.ReqHeaders, body: r.ReqBody,
	}
	if rec.at.IsZero() {
		rec.at = u.runStart
	}
	if len(rec.body) > maxSentLen {
		cut := strings.ToValidUTF8(rec.body[:maxSentLen], "")
		rec.body = fmt.Sprintf("%s\n… %s more not kept", cut, humanBytes(len(rec.body)-len(cut)))
	}
	if u.extra.history == nil {
		u.extra.history = map[string][]*sendRecord{}
	}
	k := u.historyKey(rel)
	list := append(u.extra.history[k], rec)
	u.extra.history[k] = list[max(len(list)-maxHistory, 0):]
	// The record has its own copy of what it keeps; a large request body is not held twice.
	r.ReqBody = rec.body
	u.capSends()
}

func (u *UI) sends(rel string) []*sendRecord {
	if u.col == nil {
		return nil
	}
	return u.extra.history[u.historyKey(rel)]
}

// moveHistory follows a renamed or moved request or folder.
func (u *UI) moveHistory(from, to string) {
	if u.col == nil {
		return
	}
	moved := renamed(u.extra.history, u.historyKey(from), u.historyKey(to))
	u.extra.history = moved
	u.moveSaved(from, to)
}

// pruneHistory drops requests that are gone, so a new one of the same name starts empty.
func (u *UI) pruneHistory() {
	for k := range u.extra.history {
		if rel, ok := strings.CutPrefix(k, u.col.Root+"\x00"); ok && u.node(rel) == nil {
			delete(u.extra.history, k)
		}
	}
	// Only what is in memory: a file that went away, say with a branch switch, may come back.
	for k := range u.extra.saved.lists {
		if rel, ok := strings.CutPrefix(k, u.col.Root+"\x00"); ok && u.node(rel) == nil {
			delete(u.extra.saved.lists, k)
		}
	}
}

func (s *sendRecord) outcome() string {
	switch {
	case s.status > 0:
		return strings.TrimSpace(fmt.Sprintf("%d %s", s.status, s.statusText))
	case s.skipped && strings.HasSuffix(s.statusText, "-halted"):
		return "Cancelled"
	case s.skipped:
		return "Not sent"
	}
	return "No response"
}

type timelineLine struct {
	rec   *sendRecord
	head  bool // the clickable summary
	title bool // a section heading
	key   string
	text  string
}

// details is the expanded part of a send.
func (s *sendRecord) details() []timelineLine {
	var out []timelineLine
	add := func(l timelineLine) {
		l.rec = s
		out = append(out, l)
	}
	if s.errMsg != "" {
		add(timelineLine{title: true, text: "ERROR"})
		add(timelineLine{text: s.errMsg})
	}
	if s.skipped && s.statusText != "" {
		add(timelineLine{text: s.statusText})
	}
	add(timelineLine{title: true, text: "REQUEST"})
	add(timelineLine{text: strings.TrimSpace(s.method + " " + s.url)})
	if len(s.headers) > 0 {
		add(timelineLine{title: true, text: "HEADERS"})
		for _, h := range s.headers {
			add(timelineLine{key: h.Key, text: h.Value})
		}
	}
	if s.body != "" {
		add(timelineLine{title: true, text: "BODY"})
		body := s.body
		if pretty, ok := prettyJSON(body); ok {
			body = pretty
		}
		for _, l := range splitLines(body) {
			add(timelineLine{text: l})
		}
	}
	return out
}

// lines lists the sends, newest first, with the open ones expanded.
func timelineLines(sends []*sendRecord) []timelineLine {
	var out []timelineLine
	for i := len(sends) - 1; i >= 0; i-- {
		out = append(out, timelineLine{rec: sends[i], head: true})
		if sends[i].open {
			out = append(out, sends[i].details()...)
		}
	}
	return out
}

// timelineText is what Copy puts on the clipboard: the open sends, or all summaries.
func (u *UI) timelineText(rel string) string {
	var b strings.Builder
	for _, l := range timelineLines(u.sends(rel)) {
		switch {
		case l.head:
			s := l.rec
			fmt.Fprintf(&b, "%s  %s  %.0f ms  %s  %s %s\n", s.at.Format("15:04:05"), s.outcome(), s.ms, humanBytes(s.size), s.method, s.url)
		case l.key != "":
			fmt.Fprintf(&b, "  %s: %s\n", l.key, l.text)
		default:
			fmt.Fprintf(&b, "  %s\n", l.text)
		}
	}
	return b.String()
}

func (u *UI) timelineView(gtx C, rel string) D {
	sends := u.sends(rel)
	for _, s := range sends {
		if s.click.Clicked(gtx) {
			s.open = !s.open
		}
	}
	var lines []timelineLine
	for i := len(sends) - 1; i >= 0; i-- {
		lines = append(lines, timelineLine{rec: sends[i], head: true})
		if sends[i].open {
			lines = append(lines, timelineLine{rec: sends[i]})
		}
	}
	list := &u.extra.timeline
	list.Axis = layout.Vertical
	return boxed(gtx, func(gtx C) D {
		if len(lines) == 0 {
			return u.label(fsBody, "Nothing sent yet in this session", colMuted, font.Font{})(gtx)
		}
		return material.List(u.th, list).Layout(gtx, len(lines), func(gtx C, i int) D {
			l := lines[i]
			if l.head {
				return u.timelineHead(gtx, l.rec)
			}
			return layout.Inset{Left: 18, Top: 4, Bottom: 8}.Layout(gtx, func(gtx C) D {
				return u.textBlock(gtx, &l.rec.text, "details", func() [][]seg {
					var out [][]seg
					for _, d := range l.rec.details() {
						switch {
						case d.title:
							out = append(out, []seg{{d.text, colMuted}})
						case d.key != "":
							out = append(out, []seg{{d.key + ": ", colCyan}, {d.text, colFg}})
						default:
							out = append(out, []seg{{d.text, colFg}})
						}
					}
					return out
				})
			})
		})
	})
}

func (u *UI) timelineHead(gtx C, s *sendRecord) D {
	mark := chevronRight
	if s.open {
		mark = chevronDown
	}
	col := statusColor(s.status)
	if s.skipped {
		col = colMuted
	}
	return s.click.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Inset{Top: 4, Bottom: 4}.Layout(gtx, func(gtx C) D {
			items := []layout.FlexChild{
				layout.Rigid(fixedWidth(18, icon(9, mark(colMuted)))),
				layout.Rigid(u.label(fsBody, s.at.Format("15:04:05"), colMuted, monoFont)),
				layout.Rigid(gap(12)),
				layout.Flexed(1, func(gtx C) D {
					l := material.Label(u.th, fsBody, s.outcome())
					l.Color, l.Font, l.MaxLines = col, boldFont, 1
					return l.Layout(gtx)
				}),
				layout.Rigid(u.label(fsSmall, fmt.Sprintf("%.0f ms", s.ms), colMuted, font.Font{})),
			}
			if s.status > 0 {
				items = append(items, layout.Rigid(gap(12)), layout.Rigid(u.label(fsSmall, humanBytes(s.size), colMuted, font.Font{})))
			}
			return layout.Flex{Alignment: layout.Baseline}.Layout(gtx, items...)
		})
	})
}
