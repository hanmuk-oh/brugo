package runner

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestArrange(t *testing.T) {
	in := []string{"a/1", "b/1", "a/2", "r", "b/x/1", "b/2", "b/x/2"}
	for _, c := range []struct {
		parallel []string
		want     string
	}{
		{nil, "a/1 b/1 a/2 r b/x/1 b/2 b/x/2"},
		{[]string{"a"}, "a/1 b/1 a/2 r b/x/1 b/2 b/x/2"}, // nothing above it is parallel
		{[]string{""}, "a/1 a/2 b/1 b/x/1 b/2 b/x/2 r"},  // b keeps its own order
		{[]string{"", "b"}, "a/1 a/2 b/1 b/x/1 b/x/2 b/2 r"},
	} {
		if got := strings.Join(Arrange(in, c.parallel), " "); got != c.want {
			t.Errorf("%q: %s", c.parallel, got)
		}
	}
}

// watch is a server that waits as long as asked (?ms=) and notes who was in flight together.
type watch struct {
	mu        sync.Mutex
	now, most int
	events    []string // "+name" as a request arrives, "-name" as it is answered
}

func (w *watch) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	ms, _ := strconv.Atoi(r.URL.Query().Get("ms"))
	w.mu.Lock()
	w.now++
	w.most = max(w.most, w.now)
	w.events = append(w.events, "+"+name)
	w.mu.Unlock()
	select {
	case <-r.Context().Done():
	case <-time.After(time.Duration(ms) * time.Millisecond):
	}
	w.mu.Lock()
	w.now--
	w.events = append(w.events, "-"+name)
	w.mu.Unlock()
	rw.Header().Set("Content-Type", "application/json")
	_, _ = rw.Write([]byte(`{}`))
}

// take returns what the server saw since the last call.
func (w *watch) take() (most int, events []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	most, events = w.most, w.events
	w.most, w.events = 0, nil
	return
}

type parallelFixture struct {
	t    *testing.T
	e    *Engine
	w    *watch
	url  string
	root string
}

func newParallelFixture(t *testing.T) *parallelFixture {
	t.Helper()
	e, root := planEngine(t)
	f := &parallelFixture{t: t, e: e, w: &watch{}, root: root}
	srv := httptest.NewServer(f.w)
	t.Cleanup(srv.Close)
	f.url = srv.URL
	return f
}

// request writes <rel>.yml, which waits ms at the server. Scripts are keyed by their type.
func (f *parallelFixture) request(rel string, ms int, scripts ...string) string {
	name := rel[strings.LastIndex(rel, "/")+1:]
	body := "info:\n  name: " + name + "\n  type: http\n\nhttp:\n  method: GET\n  url: \"" + f.url + "/" + name + "?ms=" + strconv.Itoa(ms) + "\"\n"
	if len(scripts) > 0 {
		body += "\nruntime:\n  scripts:\n"
		for i := 0; i < len(scripts); i += 2 {
			body += "    - type: " + scripts[i] + "\n      code: |-\n        " + strings.ReplaceAll(scripts[i+1], "\n", "\n        ") + "\n"
		}
	}
	write(f.t, f.root, rel+".yml", body)
	return rel + ".yml"
}

func TestPlanParallelOverlapsAndSequentialDoesNot(t *testing.T) {
	f := newParallelFixture(t)
	// The first of each folder is the slowest, so completion order is the reverse of tree order.
	paths := []string{f.request("a/a1", 900), f.request("a/a2", 600), f.request("a/a3", 300), f.request("b/b1", 300), f.request("b/b2", 100)}
	starts := func(events []string) (out []string) {
		for _, e := range events {
			if e[0] == '+' {
				out = append(out, e[1:])
			}
		}
		return
	}

	got := runPlanSync(t, f.e, Plan{Paths: paths}, nil)
	most, events := f.w.take()
	if most != 1 || strings.Join(events, " ") != "+a1 -a1 +a2 -a2 +a3 -a3 +b1 -b1 +b2 -b2" || len(got.steps) != 5 {
		t.Fatalf("in order: %d %v %v", most, events, got.steps)
	}

	// Folders in order, the requests in a together.
	runPlanSync(t, f.e, Plan{Paths: paths, Parallel: []string{"a"}}, nil)
	most, events = f.w.take()
	first := slices.Clone(events[:3])
	slices.Sort(first)
	if most != 3 || !slices.Equal(first, []string{"+a1", "+a2", "+a3"}) || strings.Join(events[6:], " ") != "+b1 -b1 +b2 -b2" {
		t.Fatalf("a in parallel: %d %v", most, events)
	}

	// Folders together, each in order.
	runPlanSync(t, f.e, Plan{Paths: paths, Parallel: []string{""}}, nil)
	most, events = f.w.take()
	if most != 2 || slices.Index(events, "+a2") < slices.Index(events, "-a1") || slices.Index(events, "+b2") < slices.Index(events, "-b1") ||
		slices.Index(events, "+b1") > slices.Index(events, "-a1") {
		t.Fatalf("folders in parallel: %d %v", most, events)
	}

	// Everything at once, held to two at a time, started in tree order.
	all := Plan{Paths: paths, Parallel: []string{"", "a", "b"}, Concurrency: 2}
	runPlanSync(t, f.e, all, nil)
	most, events = f.w.take()
	if s := starts(events); most != 2 || len(s) != 5 || !slices.Contains(s[:2], "a1") || !slices.Contains(s[:2], "a2") {
		t.Fatalf("limit: %d %v", most, events)
	}
	all.Concurrency = 0
	var orders []string
	ch := make(chan PlanDone, 1)
	f.e.RunPlan(all, func(s Step) {
		if s.Result != nil {
			orders = append(orders, s.Rel)
		}
	}, func(d PlanDone) { ch <- d })
	<-ch
	if most, _ = f.w.take(); most != 5 || orders[len(orders)-1] != "a/a1.yml" {
		t.Fatalf("default limit: %d %v", most, orders)
	}
}

func TestPlanParallelSharedState(t *testing.T) {
	f := newParallelFixture(t)
	var paths, names []string
	for i := range 12 {
		n := "p" + strconv.Itoa(i)
		names = append(names, n)
		// Every script writes each kind of variable on both sides of a wait.
		set := func(when string) string {
			k := n + when
			return "bru.setVar('r" + k + "', 1);\nbru.setEnvVar('e" + k + "', 'x');\nbru.setCollectionVar('c" + k + "', 'x');"
		}
		paths = append(paths, f.request("p/"+n, 20*(i%4),
			"before-request", set("a")+"\nawait bru.sleep("+strconv.Itoa(10*(i%3))+");\nconsole.log('mine', '"+n+"', 'before');",
			"after-response", set("b")+"\nawait bru.sleep(5);\nconsole.log('mine', '"+n+"', 'after');",
			"tests", "test('own url', () => expect(req.getUrl()).to.contain('/"+n+"?'));"))
	}
	// The next step in order sees everything the group set.
	check := "const missing = [];\nfor (const n of " + `"` + strings.Join(names, ",") + `"` + ".split(',')) for (const w of ['a', 'b']) {\n" +
		"  if (!bru.getVar('r' + n + w)) missing.push('r' + n + w);\n  if (!bru.getEnvVar('e' + n + w)) missing.push('e' + n + w);\n" +
		"  if (!bru.getCollectionVar('c' + n + w)) missing.push('c' + n + w);\n}\nbru.setVar('missing', missing.join(' '));"
	paths = append(paths, f.request("check", 0, "after-response", check))

	got := runPlanSync(t, f.e, Plan{Paths: paths, Parallel: []string{"p"}, Concurrency: 12}, nil)
	// How many overlap depends on the machine; two already share the state.
	if most, _ := f.w.take(); most < 2 || len(got.steps) != 13 || got.done.Error != "" {
		t.Fatalf("%d %v %+v", most, got.steps, got.done)
	}
	for _, r := range got.res {
		if !r.Passed {
			t.Errorf("%s: %s %+v", r.URL, r.Error, r.Checks)
		}
	}
	if got.done.Vars["missing"] != "" {
		t.Errorf("lost variables: %v", got.done.Vars["missing"])
	}
	for file, prefix := range map[string]string{"environments/local.yml": "e", "opencollection.yml": "c"} {
		b, err := os.ReadFile(filepath.Join(f.root, file))
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range names {
			for _, w := range []string{"a", "b"} {
				if !strings.Contains(string(b), prefix+n+w) {
					t.Errorf("%s lost %s", file, prefix+n+w)
				}
			}
		}
	}
	// What a script printed carries the name of the request it ran in.
	lines, _ := f.e.Console()
	seen := 0
	for _, l := range lines {
		if _, rest, ok := strings.Cut(l.Text, "] mine "); ok {
			seen++
			n, _, _ := strings.Cut(rest, " ")
			if !strings.HasPrefix(l.Text, "["+n+"] ") {
				t.Errorf("attributed wrongly: %q", l.Text)
			}
		}
	}
	if seen != 24 {
		t.Errorf("%d console lines, log:\n%s", seen, got.done.Log)
	}
}

func TestPlanParallelSteering(t *testing.T) {
	f := newParallelFixture(t)
	jump := f.request("p/jump", 0, "after-response", "bru.setNextRequest('after');")
	skip := f.request("p/skip", 0, "before-request", "bru.runner.skipRequest();")
	stop := f.request("p/stop", 0, "after-response", "bru.runner.stopExecution();")
	slow := f.request("p/slow", 700)
	next := f.request("p/next", 0)
	after := f.request("after", 0)
	par := []string{"p"}

	// setNextRequest from a member of a parallel folder does nothing.
	got := runPlanSync(t, f.e, Plan{Paths: []string{jump, skip, next, after}, Parallel: par}, nil)
	slices.Sort(got.steps)
	want := []string{"after.yml#0 passed", "p/jump.yml#0 passed", "p/next.yml#0 passed", "p/skip.yml#0 skipped"}
	if !slices.Equal(got.steps, want) || got.done.Halt != "" || !strings.Contains(got.done.Log, "is ignored") {
		t.Fatalf("jump: %v %+v", got.steps, got.done)
	}

	// Stopping starts nothing new; what is in flight finishes.
	f.w.take()
	got = runPlanSync(t, f.e, Plan{Paths: []string{stop, slow, next, after}, Parallel: par, Concurrency: 2, Iterations: 2}, nil)
	slices.Sort(got.steps)
	if !slices.Equal(got.steps, []string{"p/slow.yml#0 passed", "p/stop.yml#0 passed"}) || got.done.Halt != HaltScript {
		t.Fatalf("stopExecution: %v %+v", got.steps, got.done)
	}
	fail := f.request("p/fail", 0, "tests", "test('no', () => expect(1).to.equal(2));")
	got = runPlanSync(t, f.e, Plan{Paths: []string{fail, slow, next, after}, Parallel: par, Concurrency: 2, StopOnFail: true}, nil)
	slices.Sort(got.steps)
	if !slices.Equal(got.steps, []string{"p/fail.yml#0 failed", "p/slow.yml#0 passed"}) || got.done.Halt != HaltFailure {
		t.Fatalf("bail: %v %+v", got.steps, got.done)
	}

	// A folder that runs in order inside a parallel one keeps its jumps.
	one := f.request("q/in/one", 0, "after-response", "bru.setNextRequest('three');")
	two := f.request("q/in/two", 0)
	three := f.request("q/in/three", 0, "after-response", "bru.setNextRequest(null);")
	four := f.request("q/in/four", 0)
	got = runPlanSync(t, f.e, Plan{Paths: []string{one, two, three, four, after}, Parallel: []string{"q"}}, nil)
	want = []string{"q/in/one.yml#0 passed", "q/in/three.yml#0 passed", "after.yml#0 passed"}
	if !slices.Equal(got.steps, want) {
		t.Fatalf("jumps inside: %v %+v", got.steps, got.done)
	}

	// The delay is between steps in order, not between members of a group.
	t0 := time.Now()
	runPlanSync(t, f.e, Plan{Paths: []string{next, two, after}, Parallel: []string{"", "p", "q"}, Delay: 5 * time.Second}, nil)
	if d := time.Since(t0); d > 9*time.Second { // only q/in, which runs in order, could wait
		t.Fatalf("delay: %v", d)
	}
}

func TestPlanParallelCancel(t *testing.T) {
	f := newParallelFixture(t)
	paths := []string{f.request("p/a", 20000), f.request("p/b", 20000), f.request("p/c", 20000), f.request("after", 0)}
	t0 := time.Now()
	starts := 0
	got := runPlanSync(t, f.e, Plan{Paths: paths, Parallel: []string{"p"}, Concurrency: 2}, func(c Canceler) {
		if starts++; starts == 2 {
			time.AfterFunc(500*time.Millisecond, c.Cancel)
		}
	})
	slices.Sort(got.steps)
	if starts != 2 || got.done.Halt != HaltCancelled || time.Since(t0) > 15*time.Second ||
		!slices.Equal(got.steps, []string{"p/a.yml#0 skipped", "p/b.yml#0 skipped"}) {
		t.Fatalf("starts %d, %v, %+v after %v", starts, got.steps, got.done, time.Since(t0))
	}
}
