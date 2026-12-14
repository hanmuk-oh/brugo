package ui

import (
	"path/filepath"
	"strings"
	"testing"

	"gioui.org/io/key"
)

// A load test of one request: nothing goes out until the address has been shown and agreed to.
func TestLoadTestScreen(t *testing.T) {
	opened := stubOpen(t)
	h := runnerHarness(t)
	u := h.u
	u.openLoad("health.yml")
	h.frame()
	s := u.loads
	if !u.loadShown() || len(s.paths) != 1 || s.concurrency.Text() != "10" || s.seconds.Text() != "30" {
		t.Fatalf("%+v", s)
	}
	s.concurrency.SetText("3")
	s.seconds.SetText("1")
	s.startBtn.Click()
	h.frame()
	u.waitOps()
	h.frame()
	if u.Running() || !s.asking || len(s.targets) != 1 || s.targets[0].Method != "GET" || !strings.HasSuffix(s.targets[0].URL, "/health") {
		t.Fatalf("the addresses come first: asking %v, %+v (%s)", s.asking, s.targets, u.summary)
	}
	h.shot(t, "load-ask")
	s.backBtn.Click()
	h.frame()
	if s.asking || u.Running() {
		t.Fatal("Back must not send")
	}
	s.startBtn.Click()
	h.frame()
	u.waitOps()
	h.frame()
	s.sendBtn.Click()
	h.frame()
	if !u.Running() || !s.running {
		t.Fatalf("not running: %s", u.summary)
	}
	h.finishRun()
	d := s.done
	if d == nil || d.Error != "" || d.Stats.Requests < 10 || d.Stats.Failed != 0 || d.Status[200] != d.Stats.Requests || d.Senders != 3 {
		t.Fatalf("%+v (%s)", d, u.summary)
	}
	if u.Running() || !strings.Contains(u.summary, "requests") {
		t.Fatalf("over: %q", u.summary)
	}
	h.shot(t, "load-done")

	to := filepath.Join(t.TempDir(), "load.html")
	u.writeLoadReport(to)
	for u.pending > 0 {
		(<-u.events)()
	}
	if page := read(t, to); !strings.Contains(page, "load test") || !strings.Contains(page, "/health") || *opened != to {
		t.Fatalf("report opened %q: %s", *opened, u.summary)
	}

	h.press(key.NameEscape, 0)
	if u.loadShown() {
		t.Error("Esc must close it")
	}
}

func TestLoadTestOfAFolderStopsOnEsc(t *testing.T) {
	h := runnerHarness(t)
	u := h.u
	u.openLoad("users")
	h.frame()
	s := u.loads
	if len(s.paths) != 3 {
		t.Fatalf("requests: %v", s.paths)
	}
	s.concurrency.SetText("2")
	s.seconds.SetText("600")
	s.startBtn.Click()
	h.frame()
	u.waitOps()
	h.frame()
	s.sendBtn.Click()
	h.frame()
	h.wait(t, "the first numbers", func() bool { return s.stats.Requests > 0 })
	h.press(key.NameEscape, 0)
	h.finishRun()
	if s.done == nil || !s.done.Cancelled || s.done.Stats.Requests == 0 || !u.loadShown() {
		t.Fatalf("%+v", s.done)
	}
	// The 404s of one of the three count as failures.
	if s.done.Stats.Failed == 0 || s.done.Status[404] == 0 {
		t.Errorf("failed: %+v %v", s.done.Stats, s.done.Status)
	}
}

func TestLoadTestLimits(t *testing.T) {
	h := runnerHarness(t)
	u := h.u
	u.openLoad("")
	h.frame()
	s := u.loads
	for _, bad := range [][2]string{{"201", "30"}, {"0", "30"}, {"10", "1801"}, {"10", "0"}} {
		s.concurrency.SetText(bad[0])
		s.seconds.SetText(bad[1])
		s.startBtn.Click()
		h.frame()
		u.waitOps()
		if s.invalid() == "" || s.asking || u.Running() {
			t.Errorf("%v: %q", bad, s.invalid())
		}
	}
}
