package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// Server-sent events: a response of type text/event-stream is shown event by event while it
// arrives. Scripts and tests still see the whole body, once it is over.

// maxEvents bounds the events kept of one response; the oldest go first.
const maxEvents = 1000

type sseMsg struct {
	rel string
	ev  runner.ServerEvent
}

func (m *Model) gotEvent(msg sseMsg) {
	if m.sse == nil {
		m.sse = map[string][]runner.ServerEvent{}
	}
	list := append(m.sse[msg.rel], msg.ev)
	if n := len(list) - maxEvents; n > 0 {
		list = list[n:]
	}
	m.sse[msg.rel] = list
	if msg.rel == m.cur {
		m.resp.SetContent(m.resultText())
		m.resp.GotoBottom()
	}
}

// eventsText is the Body tab of a response that came as events.
func (m *Model) eventsText(rel string) string {
	var b strings.Builder
	for _, ev := range m.sse[rel] {
		data := clean(strings.ReplaceAll(ev.Data, "\n", "⏎"))
		if ev.Truncated {
			data += "…"
		}
		name := ""
		if ev.Event != "" {
			name = accent.Render(clean(ev.Event)) + "  "
		}
		b.WriteString(muted.Render(time.UnixMilli(ev.At).Format("15:04:05.000")) + "  " + name + data + "\n")
	}
	note := fmt.Sprintf("%d events", len(m.sse[rel]))
	switch r := m.results[rel]; {
	case m.running == rel:
		note = "Receiving… (Esc stops and keeps these)"
	case r != nil && r.Stopped != "":
		note += " · stopped: " + r.Stopped
	}
	return limit(b.String()) + muted.Render(note)
}
