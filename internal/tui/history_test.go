package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

func TestHistoryListsSendsAndOpensAnEarlierOne(t *testing.T) {
	m, _ := setup(t)
	m.setFocus(focusURL)
	press(m, "?n=first", "ctrl+r")
	wait(t, m)
	m.url.SetValue("{{base}}/health?n=second")
	m.commitTyped()
	press(m, "ctrl+r")
	wait(t, m)
	m.Update(tea.KeyPressMsg{Code: tea.KeyF9})
	wantOnScreen(t, m, "History", "200 OK", "latest", "1/1")
	fits80(t, m)
	click(t, m, "sent:1", 3, 0) // the older one
	wantOnScreen(t, m, "n=first")
	press(m, "esc")
	wantOnScreen(t, m, "History")
	press(m, "enter")
	wantOnScreen(t, m, "n=first")
	press(m, "esc", "x", "y")
	wantOnScreen(t, m, "No responses")
}

func TestHistoryIsBoundedAndFollowsTheRequest(t *testing.T) {
	m, _ := setup(t)
	for i := range maxSentPerRequest + 10 {
		m.record("health.yml", &runner.Result{Status: 200 + i, Body: strings.Repeat("x", 2<<20), Raw: "raw", Bytes: []byte("raw")})
	}
	l := m.history("health.yml")
	if len(l) != maxSentPerRequest || l[len(l)-1].r.Status != 200+maxSentPerRequest+9 {
		t.Fatalf("%d kept", len(l))
	}
	total := 0
	for i := range 100 {
		m.record(strings.Repeat("a", i+1), &runner.Result{Status: 200, Body: strings.Repeat("y", 2<<20)})
	}
	for _, l := range m.runState.hist {
		for _, e := range l {
			total += len(e.r.Body)
			if e.r.Bytes != nil || e.r.Raw != "" {
				t.Fatal("bytes kept")
			}
		}
	}
	if total > maxSentBytes {
		t.Fatalf("%d bytes kept", total)
	}
	m.record("health.yml", &runner.Result{Status: 201})
	m.rename("health.yml", "Healthier")
	if len(m.history(m.cur)) == 0 {
		t.Fatalf("lost on rename to %q: %s", m.cur, m.status)
	}
	rel := m.cur
	m.remove(rel)
	if len(m.history(rel)) != 0 {
		t.Fatal("kept after delete")
	}
}
