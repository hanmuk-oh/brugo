package ui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
	"weak"

	"gioui.org/widget"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// received is a response as the engine reports it, with a JSON body of about size bytes.
func received(t testing.TB, size int) *runner.Result {
	t.Helper()
	body, err := json.Marshal(map[string]string{"data": strings.Repeat("x", size)})
	if err != nil {
		t.Fatal(err)
	}
	report, err := json.Marshal(map[string]any{
		"test": map[string]any{"filename": login}, "status": "pass",
		"request":  map[string]any{"method": "GET", "url": "http://x/"},
		"response": map[string]any{"status": 200, "data": json.RawMessage(body), "size": len(body), "bodyBase64": body},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, r, err := runner.ParseResult(report)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func liveHeap() int64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc)
}

// Response bodies are on disk; only the one on screen is in memory. Nothing that grows with
// use may be left behind by a send.
func TestSendsDoNotAccumulate(t *testing.T) {
	const n, size = 40, 200 << 10
	h := historyHarness(t, t.TempDir())
	t.Cleanup(h.u.Close)
	var all []*runner.Result
	var before int64
	for i := range n + 10 {
		if i == 10 { // past what only the first ones set up
			before = liveHeap()
		}
		rel := fmt.Sprintf("auth/login-%d.yml", i)
		r := received(t, size)
		r.Started = time.Now()
		h.u.gotResult(rel, r)
		h.u.flushHistory()
		all = append(all, r)
	}
	h.u.drain()
	each := (liveHeap() - before) / n
	t.Logf("a %d KB response keeps %d KB", size>>10, each>>10)
	// A kept body or copy would show as 200 KB or more; other tests' leftovers move the
	// figure by some tens.
	if each > 64<<10 {
		t.Errorf("a %d KB response keeps %d KB in memory", size>>10, each>>10)
	}
	for i, r := range all {
		if !r.Away || r.Body != "" || r.Raw != "" || r.Bytes != nil {
			t.Fatalf("response %d was not put away", i)
		}
	}

	// Showing one brings it back whole, and only it.
	h.u.show(all[3])
	first := all[3].Body
	if !strings.Contains(first, "xxxx") || string(all[3].Bytes) != all[3].Raw {
		t.Fatalf("read back %d bytes of body, %d of %d", len(all[3].Body), len(all[3].Raw), len(all[3].Bytes))
	}
	h.u.show(all[4])
	if !all[3].Away || all[4].Away {
		t.Fatal("only the shown response should be in memory")
	}
	h.u.show(all[3])
	if all[3].Body != first {
		t.Fatal("the body changed on its way to disk and back")
	}

	if runtime.GOOS != "windows" {
		for path, want := range map[string]os.FileMode{h.u.bodies.dir: 0o700, all[4].Parked: 0o600} {
			if st, err := os.Stat(path); err != nil || st.Mode().Perm() != want {
				t.Errorf("%s: %v %v, want %v", path, st.Mode(), err, want)
			}
		}
	}
	dir := h.u.bodies.dir
	h.u.Close()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("the files outlived the session")
	}
	runtime.KeepAlive(h)
}

func TestStaleBodiesAreRemoved(t *testing.T) {
	dir := t.TempDir()
	stale := filepath.Join(dir, spillPrefix+"999999999-1")
	mine := filepath.Join(dir, spillPrefix+strconv.Itoa(os.Getpid())+"-1")
	for _, d := range []string{stale, mine} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	removeStaleBodies(dir)
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("what a dead brugo left is still there")
	}
	if _, err := os.Stat(mine); err != nil {
		t.Error("a running brugo's files were removed:", err)
	}
}

func TestClosedEditorsAndOldSendsAreDropped(t *testing.T) {
	h := newHarness(t)
	for range 100 {
		ed := &widget.Editor{}
		h.u.spans[weak.Make(ed)] = &highlighted{}
	}
	runtime.GC()
	h.u.spans.sweep()
	if n := len(h.u.spans); n > 10 {
		t.Errorf("%d entries kept for editors that are gone", n)
	}
	for i := range maxSends + 500 {
		h.u.gotResult(fmt.Sprintf("r%d.yml", i%40), &runner.Result{Status: 200, Started: time.Now()})
	}
	total := 0
	for _, l := range h.u.extra.history {
		total += len(l)
	}
	if total > maxSends {
		t.Errorf("%d sends kept, want at most %d", total, maxSends)
	}
}

// A minified document is one line, and shaping it as one takes hundreds of times its size.
func TestLongLinesAreBroken(t *testing.T) {
	long := strings.Repeat("한", 5000)
	got, cont := chunkLines([]string{"a", long})
	if strings.Join(got[1:], "") != long || got[0] != "a" || len(cont) != len(got) || cont[0] || cont[len(cont)-1] {
		t.Fatal("text was lost")
	}
	for _, l := range got {
		if len(l) > maxLineBytes || !utf8.ValidString(l) {
			t.Fatalf("a line of %d bytes, valid=%v", len(l), utf8.ValidString(l))
		}
	}
}

func TestFindAcrossABrokenLine(t *testing.T) {
	lines, cont := chunkLines([]string{strings.Repeat("a", maxLineBytes-2) + "needle and needle", "needle"})
	got := findMatches(lines, "needle", cont...)
	want := []match{{0, maxLineBytes - 2, maxLineBytes + 4}, {1, 9, 15}, {2, 0, 6}}
	if !slices.Equal(got, want) {
		t.Errorf("matches %v, want %v", got, want)
	}
}

// Scrolling through a minified body hands the shaper new text without end; what it keeps of it
// has to stay bounded.
func TestScrollingALargeBodyStaysBounded(t *testing.T) {
	h := historyHarness(t, t.TempDir())
	t.Cleanup(h.u.Close)
	h.u.selected = login
	var body strings.Builder
	for i := 0; body.Len() < 2<<20; i++ {
		fmt.Fprintf(&body, "%d,", i) // no two lines alike
	}
	r := &runner.Result{Status: 200, Started: time.Now(), Body: body.String(), Raw: body.String()}
	h.u.gotResult(login, r)
	h.u.tab = TabBody
	h.u.resp.raw = true
	h.frame()
	before := liveHeap()
	var most int64
	lines := len(h.u.extra.find.lines)
	if lines < 1000 {
		t.Fatalf("%d lines: the body is not shown line by line", lines)
	}
	for at := 0; at < lines; at += 3 {
		h.u.content.Position.First, h.u.content.Position.BeforeEnd = at, true
		h.frame()
		if at%300 == 0 {
			most = max(most, liveHeap()-before)
		}
	}
	t.Logf("scrolling %d lines kept at most %d MB", lines, most>>20)
	if most > 48<<20 {
		t.Errorf("scrolling kept %d MB", most>>20)
	}
}
