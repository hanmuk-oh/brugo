package tui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/hanmuk-oh/brugo/internal/config"
	"github.com/hanmuk-oh/brugo/internal/runner"
)

// A response that is a stream of events shows them as they come, not once it is over.
func TestServerSentEventsShowLive(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for i := range 2 {
			fmt.Fprintf(w, "event: tick\ndata: {\"n\": %d}\n\n", i)
			w.(http.Flusher).Flush()
		}
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	root := t.TempDir()
	write(t, root, "opencollection.yml", "opencollection: 1.0.0\n\ninfo:\n  name: T\n")
	write(t, root, "events.yml", "info:\n  name: Events\n  type: http\n  seq: 1\n\nhttp:\n  method: GET\n  url: "+srv.URL+"\n")
	eng := runner.NewEngine()
	t.Cleanup(eng.Close)
	m, err := New(eng, config.Load(""), root)
	if err != nil {
		t.Fatal(err)
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	press(m, "ctrl+r")
	waitFor(t, m, func() bool { return len(m.sse["events.yml"]) == 2 })
	if m.running == "" {
		t.Fatal("the events came only once the run was over")
	}
	wantOnScreen(t, m, `tick  {"n": 0}`, `tick  {"n": 1}`, "Receiving")

	// Stopping keeps what came.
	press(m, "esc")
	wait(t, m)
	wantOnScreen(t, m, `tick  {"n": 1}`, "2 events", "stopped: cancelled")
	if r := m.results["events.yml"]; r == nil || r.Status != 200 {
		t.Fatalf("%+v", r)
	}

	// The next send starts over.
	press(m, "ctrl+r")
	waitFor(t, m, func() bool { return len(m.sse["events.yml"]) >= 1 && m.running != "" })
	if n := len(m.sse["events.yml"]); n > 2 {
		t.Errorf("%d events: the last run's are still there", n)
	}
	press(m, "esc")
	wait(t, m)
	if s := shown(m); strings.Contains(s, "Sending") {
		t.Errorf("still sending:\n%s", s)
	}
}
