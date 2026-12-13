package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveRunReport(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	m, root := setup(t)
	write(t, root, "sub/bad.yml", request("Bad", "{{base}}/bad", "500"))
	m.reload()
	runTitle(t, m, "Run Collection")
	press(m, "enter")
	waitRun(t, m)
	wantOnScreen(t, m, "Save report s")
	press(m, "s")
	def := m.modalInput.Value()
	if !strings.HasPrefix(def, os.Getenv("HOME")) || !strings.HasSuffix(def, ".html") {
		t.Fatalf("default path %q", def)
	}
	to := filepath.Join(os.Getenv("HOME"), "run.html")
	var opened string
	was := openReport
	openReport = func(path string) error { opened = path; return nil }
	t.Cleanup(func() { openReport = was })
	m.modalInput.SetValue(to)
	press(m, "enter")
	if opened != to {
		t.Errorf("opened %q, want the saved report", opened)
	}
	page, err := os.ReadFile(to)
	if err != nil {
		t.Fatalf("%v:\n%s", err, shown(m))
	}
	for _, want := range []string{"2 passed", "1 failed", "Health", "Bad", "/bad", "status"} {
		if !strings.Contains(string(page), want) {
			t.Errorf("the report lacks %q", want)
		}
	}
	if n := strings.Count(string(page), "<details"); n != 1 {
		t.Errorf("%d requests carry content, want the failed one", n)
	}
}
