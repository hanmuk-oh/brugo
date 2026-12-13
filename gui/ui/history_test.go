package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"

	"github.com/hanmuk-oh/brugo/config"
	"github.com/hanmuk-oh/brugo/runner"
)

func historyHarness(t *testing.T, dir string) *harness {
	t.Helper()
	t.Setenv("BRU_NODE", "/nonexistent/node")
	e := runner.NewEngine("/nonexistent/bru")
	t.Cleanup(e.Close)
	h := &harness{u: New(NewTheme(), e, filepath.Join("..", "..", "examples", "sample-api"), nil, config.Load(dir))}
	t.Cleanup(h.u.flushHistory)
	h.drawSaved()
	return h
}

// drawSaved draws until the history has been read and written.
func (h *harness) drawSaved() {
	for range 3 {
		h.frame()
		h.u.flushHistory()
		h.u.drain()
	}
	h.frame()
}

func fake(status, n int, at time.Time) *runner.Result {
	body := fmt.Sprintf(`{"n":%d}`, n)
	return &runner.Result{
		Passed: status < 400, Status: status, StatusText: "OK", DurationMs: float64(n), URL: "http://x/login", Method: "POST",
		Headers: []runner.Header{{Key: "content-type", Value: "application/json"}},
		Raw:     body, Body: "{\n  \"n\": " + fmt.Sprint(n) + "\n}", Bytes: []byte(body), Size: len(body), Started: at,
	}
}

const login = "auth/login.yml"

func TestHistorySurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	h := historyHarness(t, dir)
	start := time.Now().Add(-time.Hour)
	for i := 1; i <= 25; i++ {
		h.u.gotResult(login, fake(200, i, start.Add(time.Duration(i)*time.Second)))
	}
	h.drawSaved()

	folder := historyDir(filepath.Join(dir, "history"), h.u.col.Root, login)
	names := savedNames(folder)
	if len(names) != defaultHistoryLimit {
		t.Fatalf("%d files kept", len(names))
	}
	if runtime.GOOS != "windows" {
		for p, want := range map[string]os.FileMode{folder: 0o700, filepath.Dir(folder): 0o700, filepath.Join(folder, names[0]): 0o600} {
			st, err := os.Stat(p)
			if err != nil || st.Mode().Perm() != want {
				t.Errorf("%s: %v %v, want %v", p, st.Mode().Perm(), err, want)
			}
		}
	}
	// Damaged files are passed over, the newest one included.
	for _, bad := range []string{"0-first.json", "9999999999999999999-last.json"} {
		if err := os.WriteFile(filepath.Join(folder, bad), []byte("{not json"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	h = historyHarness(t, dir)
	u := h.u
	if u.selected != login || u.results[login] != nil {
		t.Fatalf("selected %q", u.selected)
	}
	r := u.shownResult(login)
	if r == nil || r.DurationMs != 25 || r.Raw != `{"n":25}` || string(r.Bytes) != r.Raw || r.Body != "{\n  \"n\": 25\n}" {
		t.Fatalf("restored %+v", r)
	}
	l := u.savedFor(login)
	if n := len(l.items); n < 18 || n > 20 {
		t.Fatalf("%d listed", n)
	}
	h.shot(t, "history-restored")

	// Look at an older one, then go back.
	u.SetTab(TabHistory)
	h.drawSaved()
	h.shot(t, "history-tab")
	l.items[len(l.items)-3].click.Click()
	h.drawSaved()
	if u.tab != TabBody || l.view == nil || u.shownResult(login).DurationMs != 23 {
		t.Fatalf("old view: tab %v %+v", u.tab, u.shownResult(login))
	}
	h.shot(t, "history-old")
	u.cfg.Stacked = true
	h.shot(t, "history-old-stacked")
	u.cfg.Stacked = false
	u.extra.saved.latestBtn.Click()
	h.drawSaved()
	if l.view != nil || u.shownResult(login).DurationMs != 25 {
		t.Fatal("not back at the latest")
	}

	// A new send is shown even while an old one was open.
	l.view = l.items[0]
	u.gotResult(login, fake(500, 26, time.Now()))
	h.drawSaved()
	if l.view != nil || u.shownResult(login).DurationMs != 26 || len(l.items) != 20 {
		t.Fatalf("after send: %d listed", len(l.items))
	}

	u.clearHistory(login)
	u.submitModal()
	h.drawSaved()
	if _, err := os.Stat(folder); !os.IsNotExist(err) || len(u.savedFor(login).items) != 0 {
		t.Fatalf("not cleared: %v", err)
	}
}

func TestHistoryRenameDeleteAndLargeBody(t *testing.T) {
	dir := t.TempDir()
	h := historyHarness(t, dir)
	u := h.u
	big := fake(200, 1, time.Now())
	big.Raw = strings.Repeat("x", maxSavedBody+1)
	big.Bytes, big.Body, big.Size = []byte(big.Raw), big.Raw, len(big.Raw)
	u.gotResult(login, big)
	u.gotResult("users/list.yml", fake(200, 2, time.Now()))
	h.drawSaved()

	// This session still has the whole body; the next one is told it wasn't kept.
	if r := u.shownResult(login); r.BodyDropped || r.Body == "" {
		t.Fatal("current response lost its body")
	}
	h = historyHarness(t, dir)
	u = h.u
	if r := u.shownResult(login); r == nil || !r.BodyDropped || r.Body != "" || r.Bytes != nil || r.Size != maxSavedBody+1 {
		t.Fatalf("large: %+v", r)
	}
	h.shot(t, "history-too-large")

	// Renaming a folder takes its requests' history along; the old names have none.
	u.results["users/list.yml"] = fake(200, 2, time.Now())
	u.results = renamed(u.results, "users", "people")
	u.moveSaved("users", "people")
	h.drawSaved()
	read := func(rel string) int {
		u.savedFor(rel)
		u.flushHistory()
		u.drain()
		return len(u.savedFor(rel).items)
	}
	if read("people/list.yml") != 1 || read("users/list.yml") != 0 {
		t.Fatal("history must follow the folder")
	}
	// What is left at a destination belonged to something else.
	u.moveSaved("nothing.yml", login)
	if read(login) != 0 {
		t.Fatal("stale history shown under a taken-over name")
	}
	u.forgetItem("people")
	if read("people/list.yml") != 0 || u.results["people/list.yml"] != nil {
		t.Fatal("deleted folder kept its responses")
	}
	for _, rel := range []string{"", "..", "../x.yml", "/etc/passwd"} {
		if d := historyDir("base", "root", rel); rel != "" && d != "" {
			t.Errorf("%q -> %q", rel, d)
		}
	}
}

func TestHistoryInMemoryWritesNothing(t *testing.T) {
	cfgDir := t.TempDir()
	t.Setenv("BRUGO_CONFIG_DIR", cfgDir)
	h := newHarness(t)
	h.u.gotResult(login, fake(200, 1, time.Now()))
	h.drawSaved()
	if entries, _ := os.ReadDir(cfgDir); len(entries) != 0 || len(h.u.savedFor(login).items) != 1 {
		t.Fatalf("%v", entries)
	}
}

func TestChecksHaveTheirOwnTab(t *testing.T) {
	h := newHarness(t)
	u := h.u
	r := fake(200, 1, time.Now())
	for i := range 400 {
		r.Checks = append(r.Checks, runner.Check{Pass: i%50 != 7, Msg: fmt.Sprintf("check number %d", i)})
	}
	u.gotResult(login, r)
	h.drawSaved()
	h.shot(t, "checks-body")
	if u.tab != TabBody || u.checks.Position.Count != 0 {
		t.Fatal("the checks must not be on the Body tab")
	}
	u.extra.checksBtn.Click()
	h.drawSaved()
	if u.tab != TabTests || u.checks.Position.Count == 0 || u.checks.Position.Count >= 400 {
		t.Fatalf("tab %v, %d rows drawn", u.tab, u.checks.Position.Count)
	}
	h.shot(t, "checks-tab")
	at := f32.Pt(900, 600)
	h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: at},
		pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: at, Scroll: f32.Pt(0, 1e6)})
	h.drawSaved()
	if p := u.checks.Position; p.First+p.Count != 400 {
		t.Fatalf("didn't scroll to the end: %+v", p)
	}
	if failedChecks(r.Checks) != 8 || !strings.HasPrefix(u.tabText(r), "✓ check number 0\n") {
		t.Fatal(summarizeChecks(r.Checks))
	}
}

// Real sends through the engine, then rename and delete from the sidebar.
func TestHistoryFollowsRealRequests(t *testing.T) {
	srv := responseServer(t)
	h, p := newLiveRequest(t)
	u := h.u
	dir := t.TempDir()
	u.cfg = config.Load(dir)
	t.Cleanup(u.flushHistory)
	sent := h.send(t, p, srv.URL+"/png")
	h.send(t, p, srv.URL+"/json")

	kept := func(rel string) []string {
		u.flushHistory()
		return savedNames(historyDir(filepath.Join(dir, "history"), u.col.Root, rel))
	}
	names := kept("Ping.yml")
	if len(names) != 2 {
		t.Fatalf("kept %v", names)
	}
	png, err := readSaved(filepath.Join(historyDir(filepath.Join(dir, "history"), u.col.Root, "Ping.yml"), names[0]))
	if err != nil || string(png.Bytes) != string(sent.Bytes) || !isBinary(png) {
		t.Fatalf("image not restored: %v", err)
	}
	u.renameItem("Ping.yml")
	h.answer("Pong")
	if len(kept("Pong.yml")) != 2 || len(kept("Ping.yml")) != 0 {
		t.Fatal("history must follow a rename")
	}
	u.deleteItem("Pong.yml")
	h.answer("")
	if len(kept("Pong.yml")) != 0 || u.results["Pong.yml"] != nil {
		t.Fatal("a deleted request kept its responses")
	}
}
