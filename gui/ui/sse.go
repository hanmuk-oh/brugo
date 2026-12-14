package ui

import (
	"fmt"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// Server-sent events: a response of type text/event-stream is shown event by event while it
// arrives. Scripts and tests still see the whole body, once it is over.

type sseUI struct {
	sse       map[string]*liveStream // by request, the events of its last send
	sseRaw    bool                   // the body is shown in their place
	sseEvents widget.Clickable
	sseBody   widget.Clickable
}

// gotEvent records one event of a response that is still arriving.
func (u *UI) gotEvent(rel string, ev runner.ServerEvent) {
	l := u.sse[rel]
	if l == nil {
		if u.sse == nil {
			u.sse = map[string]*liveStream{}
		}
		l = newLiveStream()
		u.sse[rel] = l
	}
	l.add(runner.StreamEvent{Type: "in", At: ev.At, Text: ev.Data, Name: ev.Event, Size: len(ev.Data), Truncated: ev.Truncated})
	if ev.Event != "" {
		e := l.log[len(l.log)-1]
		e.preview = ev.Event + "  " + e.preview
	}
}

// eventsShown reports whether the Body tab of a request shows its events.
func (u *UI) eventsShown(key string) bool {
	l := u.sse[key]
	return l != nil && len(l.log) > 0 && !u.sseRaw
}

// eventsOrBody is the Body tab of a response that came as events: the events, or the body
// they were read from.
func (u *UI) eventsOrBody(gtx C, key string, body layout.Widget) D {
	l := u.sse[key]
	if u.sseEvents.Clicked(gtx) {
		u.sseRaw = false
	}
	if u.sseBody.Clicked(gtx) {
		u.sseRaw = true
	}
	content := body
	if !u.sseRaw {
		content = func(gtx C) D {
			gtx.Constraints.Min = gtx.Constraints.Max
			return border(gtx, func(gtx C) D {
				return layout.UniformInset(4).Layout(gtx, func(gtx C) D {
					gtx.Constraints.Min = gtx.Constraints.Max
					return material.List(u.th, &l.list).Layout(gtx, len(l.log), func(gtx C, i int) D {
						if i >= len(l.log) {
							return D{}
						}
						return u.logRow(gtx, l.log[i])
					})
				})
			})
		}
	}
	note := ""
	if len(l.log) == maxLogEntries {
		note = fmt.Sprintf("the last %d", maxLogEntries)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(u.chip(&u.sseEvents, fmt.Sprintf("Events %d", l.received), !u.sseRaw)),
				layout.Rigid(u.chip(&u.sseBody, "Body", u.sseRaw)),
				layout.Rigid(gap(8)),
				layout.Rigid(u.para(fsBody, note, colMuted, font.Font{})))
		}),
		layout.Rigid(vgap(6)),
		layout.Flexed(1, content))
}
