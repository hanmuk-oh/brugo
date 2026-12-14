package tui

import (
	"os"
	"strings"
	"testing"
	"time"
)

func loadScreenOf(t *testing.T, m *Model) *loadScreen {
	t.Helper()
	s, ok := m.screen.(*loadScreen)
	if !ok {
		t.Fatalf("the load test is not open:\n%s", shown(m))
	}
	return s
}

// A load test of the open request: how hard and how long, where it will go, then numbers.
func TestLoadTestFromThePalette(t *testing.T) {
	m, _ := setup(t)
	var opened string
	was := openReport
	openReport = func(path string) error { opened = path; return nil }
	t.Cleanup(func() { openReport = was })

	m.open("health.yml")
	runTitle(t, m, "Load Test…")
	s := loadScreenOf(t, m)
	wantOnScreen(t, m, "Load test · Health", "At once", "10", "For", "30 s")
	s.concurrency, s.seconds = 3, 1

	// Nothing is sent before the addresses have been seen and agreed to.
	press(m, "enter")
	wantOnScreen(t, m, "GET", "/health", "3 at once for 1 s", "as fast as")
	if s.running {
		t.Fatal("it started without asking")
	}
	press(m, "esc")
	wantOnScreen(t, m, "At once")
	press(m, "enter", "y")
	if !s.running {
		t.Fatalf("not running:\n%s", shown(m))
	}
	wantOnScreen(t, m, "Running", "Esc")
	for s.running {
		select {
		case msg := <-m.events:
			m.Update(msg)
		case <-time.After(20 * time.Second):
			t.Fatalf("not over:\n%s", shown(m))
		}
	}
	if s.done.Error != "" || s.done.Stats.Requests < 10 || s.done.Stats.Failed != 0 {
		t.Fatalf("%+v", s.done)
	}
	wantOnScreen(t, m, "Requests", "A second", "Failed", "0.0%", "Median", "95%", "99%", "200")

	// The report.
	path := t.TempDir() + "/load.html"
	press(m, "s")
	m.modalInput.SetValue(path)
	press(m, "enter")
	page, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(page), "load test") || !strings.Contains(string(page), "/health") || opened != path {
		t.Fatalf("report: %v, opened %q\n%s", err, opened, shown(m))
	}
	press(m, "esc")
	if m.screen != nil {
		t.Error("still open")
	}
}

func TestLoadTestOfAFolderStopsOnEsc(t *testing.T) {
	m, _ := setup(t)
	s := m.openLoad("")
	if len(s.paths) != 2 {
		t.Fatalf("requests: %v", s.paths)
	}
	s.concurrency, s.seconds = 2, 600
	press(m, "enter", "y")
	waitFor(t, m, func() bool { return s.stats.Requests > 0 })
	press(m, "esc")
	waitFor(t, m, func() bool { return !s.running })
	if !s.done.Cancelled || s.done.Stats.Requests == 0 {
		t.Fatalf("%+v", s.done)
	}
	wantOnScreen(t, m, "Stopped early")
}

func TestLoadTestLimits(t *testing.T) {
	m, _ := setup(t)
	s := m.openLoad("health.yml")
	press(m, "c")
	m.modalInput.SetValue("5000")
	press(m, "enter")
	press(m, "d")
	m.modalInput.SetValue("99999")
	press(m, "enter")
	if s.concurrency != 200 || s.seconds != 1800 {
		t.Errorf("%d at once for %d s", s.concurrency, s.seconds)
	}
	wantOnScreen(t, m, "200", "30 min")
}
