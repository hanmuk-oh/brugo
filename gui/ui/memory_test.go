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
	got := splitChunked("a\n" + long + "\n\nb\n")
	var rest strings.Builder
	for i := 1; i < got.len()-2; i++ {
		l := got.at(i)
		if len(l) > maxLineBytes || !utf8.ValidString(l) {
			t.Fatalf("a line of %d bytes, valid=%v", len(l), utf8.ValidString(l))
		}
		rest.WriteString(l)
	}
	n := got.len()
	if rest.String() != long || got.at(0) != "a" || got.at(n-2) != "" || got.at(n-1) != "b" {
		t.Fatal("text was lost")
	}
	if got.carries(0) || !got.carries(1) || got.carries(n-3) || got.carries(n-1) {
		t.Fatal("wrong lines marked as broken")
	}
}

func TestFindAcrossABrokenLine(t *testing.T) {
	lines := splitChunked(strings.Repeat("a", maxLineBytes-2) + "needle and needle\nneedle")
	got := findMatches(lines, "needle")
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
	lines := h.u.extra.find.lines.len()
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

// allocated is how many bytes f asks the heap for.
func allocated(f func()) int64 {
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	f()
	runtime.ReadMemStats(&b)
	return int64(b.TotalAlloc - a.TotalAlloc)
}

// The run already indented the JSON; showing it must not do the work, and the copies, again.
func TestShowingIndentedJSONCopiesNothing(t *testing.T) {
	r := received(t, 4<<20)
	var v respView
	n := allocated(func() { v.show(r) })
	if v.lang != langJSON || v.pretty != r.Body {
		t.Fatalf("lang %d, %d bytes shown of %d", v.lang, len(v.pretty), len(r.Body))
	}
	if n > 64<<10 {
		t.Errorf("showing %d MB of indented JSON allocated %d KB", len(r.Body)>>20, n>>10)
	}
}

// A body of a million lines is indexed by where they start, not by a string header each.
func TestLineIndexIsCompact(t *testing.T) {
	const n = 1 << 20
	body := strings.Repeat("ab,\n", n)
	u := &UI{}
	r := &runner.Result{Body: body, Raw: body}
	u.resp.show(r)
	got := allocated(func() { u.bodyLines(r) })
	if got > 6*n {
		t.Errorf("indexing %d lines allocated %d bytes a line", n, got/n)
	}
}

// The shown text of a big formatted response is a second copy of what was received. Only that
// copy stays in memory; the original comes back for whatever asks for it.
func TestShownResponseLeavesTheOriginalOnDisk(t *testing.T) {
	h := historyHarness(t, t.TempDir())
	t.Cleanup(h.u.Close)
	u := h.u
	u.selected, u.tab = login, TabBody
	r := received(t, 2<<20)
	r.Headers = []runner.Header{{Key: "content-type", Value: "application/json"}}
	r.Started = time.Now()
	raw, body := strings.Clone(r.Raw), strings.Clone(r.Body)
	u.gotResult(login, r)
	u.flushHistory()
	u.drain()
	other := fake(200, 1, time.Now())
	away := func() {
		u.resp.raw = false
		u.show(other)
		u.show(r)
		if r.Raw != "" || r.Bytes != nil || r.Body != body {
			t.Fatalf("in memory: %d of original, %d bytes, body intact=%v", len(r.Raw), len(r.Bytes), r.Body == body)
		}
	}

	u.show(r)
	away()
	u.show(other)
	before := liveHeap()
	u.show(r)
	if got := liveHeap() - before; got > int64(len(body)+len(raw)/2) {
		t.Errorf("showing %d KB of text keeps %d KB", len(body)>>10, got>>10)
	}

	away()
	u.resp.raw = true
	if got := u.tabText(r); got != raw {
		t.Errorf("copying the raw body gave %d bytes of %d", len(got), len(raw))
	}
	away()
	u.resp.raw = true
	if got := u.bodyLines(r).text; got != raw {
		t.Errorf("the raw view has %d bytes of %d", len(got), len(raw))
	}

	away()
	to := filepath.Join(t.TempDir(), "saved.json")
	u.download(login)
	h.answer(to)
	if got := read(t, to); got != raw {
		t.Errorf("downloaded %d bytes of %d (%s)", len(got), len(raw), u.summary)
	}

	away()
	var opened string
	was := openFile
	openFile = func(path string) error { opened = path; return nil }
	t.Cleanup(func() { openFile = was })
	u.openBody(r, login)
	if got := read(t, opened); got != raw {
		t.Errorf("opened %d bytes of %d", len(got), len(raw))
	}
	os.RemoveAll(filepath.Dir(opened))

	away()
	u.saveExample(login) // the example is made before the name is asked for
	if r.Raw != raw {
		t.Errorf("the example was made of %d bytes of %d", len(r.Raw), len(raw))
	}
}
