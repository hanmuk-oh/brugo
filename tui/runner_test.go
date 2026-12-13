package tui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// waitRun feeds the model its messages until the run is over.
func waitRun(t *testing.T, m *Model) {
	t.Helper()
	for m.runState.running() {
		select {
		case msg := <-m.events:
			m.Update(msg)
		case <-time.After(10 * time.Second):
			t.Fatalf("run not over:\n%s", shown(m))
		}
	}
}

// command runs the palette entry with this title.
func runTitle(t *testing.T, m *Model, title string) {
	t.Helper()
	for _, c := range m.commands() {
		if c.title == title {
			c.do()
			return
		}
	}
	t.Fatalf("no command %q", title)
}

func request(name, url, expect string) string {
	return "info:\n  name: " + name + "\n  type: http\n  seq: 3\n\nhttp:\n  method: GET\n  url: \"" + url + "\"\n\n" +
		"runtime:\n  scripts:\n    - type: tests\n      code: |-\n        test(\"status\", function () { expect(res.getStatus()).to.equal(" + expect + "); });\n"
}

func fits80(t *testing.T, m *Model) {
	t.Helper()
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	lines := strings.Split(m.render(), "\n")
	if len(lines) > 24 {
		t.Errorf("%d lines:\n%s", len(lines), shown(m))
	}
	for i, l := range lines {
		if w := lipgloss.Width(l); w > 80 {
			t.Errorf("line %d is %d wide: %q", i, w, ansi.Strip(l))
		}
	}
}

func TestRunCollectionShowsResultsAndRerunsFailed(t *testing.T) {
	m, root := setup(t)
	write(t, root, "sub/bad.yml", request("Bad", "{{base}}/bad", "500"))
	m.reload()
	runTitle(t, m, "Run Collection")
	wantOnScreen(t, m, "Run 3 requests", "Delay", "Iterations", "Stop on the first failure")
	press(m, "enter")
	waitRun(t, m)
	wantOnScreen(t, m, "3 requests: 2 passed, 1 failed", "tests 1/2", "Health", "Evil", "Bad", "200", "1/1", "0/1")
	fits80(t, m)

	click(t, m, "runrow:0", 3, 0) // folders run first
	wantOnScreen(t, m, "Bad", "200 OK", "0/1 passed")
	click(t, m, "resp:tab:2", 1, 0)
	wantOnScreen(t, m, "✗ status")
	fits80(t, m)
	press(m, "esc")
	wantOnScreen(t, m, "3 requests: 2 passed, 1 failed")

	press(m, "v") // only the failed ones are listed
	if s := shown(m); strings.Contains(s, "Health  ") {
		t.Fatalf("still listed:\n%s", s)
	}
	press(m, "v", "x") // run only the failed ones
	waitRun(t, m)
	wantOnScreen(t, m, "1 requests: 0 passed, 1 failed")
	press(m, "r")
	waitRun(t, m)
	wantOnScreen(t, m, "1 requests: 0 passed, 1 failed")
	press(m, "esc")
	if m.screen != nil {
		t.Fatal("still open")
	}
	// The run's responses are the requests' latest.
	m.open("sub/bad.yml")
	wantOnScreen(t, m, "200 OK", "0/1 passed")
}

func TestRunFolderFromTreeMenuWithOptions(t *testing.T) {
	m, root := setup(t)
	write(t, root, "sub/a.yml", request("A", "{{base}}/a", "500"))
	write(t, root, "sub/deep/b.yml", request("B", "{{base}}/b", "200"))
	m.reload()
	m.menu("sub", 4, 3)
	i := slices.Index(m.drop.items, "Run folder")
	if i < 0 {
		t.Fatalf("menu %v", m.drop.items)
	}
	pickItem(t, m, i)
	wantOnScreen(t, m, "Run 2 requests")
	click(t, m, "runopt:4", 2, 0) // subfolders off
	wantOnScreen(t, m, "Run 1 request")
	click(t, m, "runopt:4", 2, 0)
	click(t, m, "runopt:3", 2, 0) // stop on failure
	click(t, m, "runopt:2", 2, 0)
	m.modalInput.SetValue("2")
	press(m, "enter")
	wantOnScreen(t, m, "Iterations: 2", "[x] Stop on the first failure")
	click(t, m, "runopt:0", 2, 0)
	waitRun(t, m)
	wantOnScreen(t, m, "1 passed, 1 failed, 2 skipped", "stopped after the first", "failure")
}

func TestRunTagFilter(t *testing.T) {
	m, root := setup(t)
	write(t, root, "tagged.yml", "info:\n  name: Tagged\n  type: http\n  seq: 3\n  tags:\n    - smoke\n\nhttp:\n  method: GET\n  url: \"{{base}}/t\"\n")
	m.reload()
	runTitle(t, m, "Run Collection")
	wantOnScreen(t, m, "Run 3 requests", "tag smoke")
	click(t, m, "runopt:5", 2, 0) // include
	wantOnScreen(t, m, "Run 1 request")
	click(t, m, "runopt:5", 2, 0) // exclude
	wantOnScreen(t, m, "Run 2 requests")
}

func TestCancelRun(t *testing.T) {
	m, root := setup(t)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	os.Remove(root + "/health.yml")
	os.Remove(root + "/evil.yml")
	write(t, root, "slow1.yml", request("Slow1", srv.URL, "200"))
	write(t, root, "slow2.yml", request("Slow2", srv.URL, "200"))
	m.reload()
	runTitle(t, m, "Run Collection")
	press(m, "enter")
	wantOnScreen(t, m, "Running")
	m.send(nil)
	if m.running != "" {
		t.Fatal("sent during a run")
	}
	press(m, "esc")
	waitRun(t, m)
	wantOnScreen(t, m, "Cancelled")
}
