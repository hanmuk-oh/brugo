package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hanmuk-oh/brugo/internal/engine/httpx"
	"github.com/hanmuk-oh/brugo/internal/engine/model"
	"github.com/hanmuk-oh/brugo/internal/engine/script"
)

// rnFake stands in for httpx and script. A script is words: next=<name>, set=<var>, stop, skip.
func rnFake(t *testing.T) {
	build, send, run := rnBuild, rnSend, rnScript
	t.Cleanup(func() { rnBuild, rnSend, rnScript = build, send, run })
	rnBuild = func(r *model.Request, _ *model.Scopes, _ string) (*model.HTTPRequest, error) {
		return &model.HTTPRequest{Method: r.Method, URL: r.URL, Headers: r.Headers}, nil
	}
	rnSend = func(ctx context.Context, r *model.HTTPRequest, _ httpx.Options) (*model.HTTPResponse, error) {
		if strings.Contains(r.URL, "hang") {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return &model.HTTPResponse{Status: 200, StatusText: "OK", Body: []byte(`{"b":1,"a":9007199254740993}`)}, nil
	}
	rnScript = func(_ context.Context, code string, c *script.Context) (out script.Outcome) {
		for _, word := range strings.Fields(code) {
			k, v, _ := strings.Cut(word, "=")
			switch k {
			case "next":
				out.NextRequest = &v
			case "stop":
				out.StopExecution = true
			case "skip":
				out.SkipRequest = true
			case "set":
				c.Vars.Runtime[v] = true
			}
		}
		return
	}
}

type rnBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *rnBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

// events are what was sent with the given event name.
func (b *rnBuffer) events(name string) (out []map[string]any) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, line := range strings.Split(b.b.String(), "\n") {
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) == nil && m["event"] == name {
			r, _ := m["result"].(map[string]any)
			out = append(out, r)
		}
	}
	return
}

func rnTestRun(t *testing.T, ctx context.Context) (*rnRun, *rnBuffer) {
	rnFake(t)
	out := &rnBuffer{}
	s := &Session{Runtime: map[string]any{}, State: map[string]any{}}
	return &rnRun{
		s: s, st: rnStateOf(s), ctx: ctx, call: &Call{ID: 1, s: &server{out: out}},
		col: &rnCollection{dir: t.TempDir(), root: &model.Root{}},
	}, out
}

func rnTestItem(r *rnRun, rel, url, after string) *rnMerged {
	parts := strings.Split(rel, "/")
	item := &model.Item{Name: parts[len(parts)-1], Request: model.Request{Method: "GET", URL: url}}
	if after != "" {
		item.Request.Script.Res = &after
	}
	return rnMergeItem(r.col, &rnNode{rel: rel, name: parts[len(parts)-1], item: item, parent: &rnNode{}}, item)
}

func rnStarted(out *rnBuffer) (rels []string) {
	for _, e := range out.events("start") {
		rels = append(rels, e["rel"].(string))
	}
	return
}

func TestPlanOrderJumpsAndParallel(t *testing.T) {
	r, out := rnTestRun(t, context.Background())
	items := []*rnMerged{
		rnTestItem(r, "p/a", "x", "set=a next=after"),
		rnTestItem(r, "p/b", "x", "set=b"),
		rnTestItem(r, "one", "x", "next=three"),
		rnTestItem(r, "two", "x", ""),
		rnTestItem(r, "three", "x", "next="),
		rnTestItem(r, "after", "x", ""),
	}
	halt, err := r.runPlan(rnPlan{Parallel: []string{"p"}}, items)
	if err != nil || halt != "" {
		t.Fatal(halt, err)
	}
	if got := strings.Join(rnStarted(out), " "); got != "p/a p/b one three" {
		t.Errorf("started %s", got)
	}
	if r.s.Runtime["a"] != true || r.s.Runtime["b"] != true {
		t.Errorf("variables: %v", r.s.Runtime)
	}
	if !strings.Contains(strings.Join(r.log, "\n"), "is ignored") {
		t.Errorf("log: %v", r.log)
	}
	res := out.events("result")[0]
	if res["response"].(map[string]any)["bodyBase64"] == nil || res["status"] != "pass" {
		t.Errorf("result: %v", res)
	}
}

func TestPlanStopAndCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	r, out := rnTestRun(t, ctx)
	halt, _ := r.runPlan(rnPlan{Iterations: 3}, []*rnMerged{rnTestItem(r, "s", "x", "stop"), rnTestItem(r, "n", "x", "")})
	if halt != "script" || len(out.events("start")) != 1 {
		t.Fatalf("stop: %q %v", halt, rnStarted(out))
	}
	time.AfterFunc(50*time.Millisecond, cancel)
	_, _ = r.runPlan(rnPlan{}, []*rnMerged{rnTestItem(r, "h", "hang", ""), rnTestItem(r, "n", "x", "")})
	res := out.events("result")
	if len(res) != 2 || res[1]["status"] != "skipped" {
		t.Fatalf("cancel: %v", res)
	}
}

func TestInheritance(t *testing.T) {
	s := func(v string) *string { return &v }
	root, folder := &model.Root{}, &model.Root{}
	root.Request.Headers = []model.KV{{Name: "h", Value: "c", Enabled: true}, {Name: "i", Value: "c", Enabled: true}}
	root.Request.Auth = model.Auth{Mode: "bearer"}
	root.Request.Script.Req, root.Request.Script.Res = s("cp"), s("cr")
	folder.Request.Headers = []model.KV{{Name: "h", Value: "f", Enabled: true}}
	folder.Request.Auth = model.Auth{Mode: "basic"}
	folder.Request.Script.Req, folder.Request.Script.Res = s("fp"), s("fr")
	item := &model.Item{Request: model.Request{Auth: model.Auth{Mode: "inherit"}, Script: model.Script{Req: s("rp"), Res: s("rr")}}}
	tree := &rnNode{folder: true}
	f := &rnNode{folder: true, root: folder, parent: tree}
	col := &rnCollection{root: root}
	m := rnMergeItem(col, &rnNode{name: "r.yml", parent: f}, item)
	if m.req.Auth.Mode != "basic" || len(m.req.Headers) != 2 || m.req.Headers[0].Value != "f" || m.name != "r" {
		t.Errorf("merged: %+v", m.req)
	}
	if got := strings.Join(append(m.preScripts, m.postScripts...), " "); got != "cp fp rp rr fr cr" {
		t.Errorf("scripts: %s", got)
	}
}

func TestFolderOrder(t *testing.T) {
	var got []string
	for _, n := range rnByNameThenSeq([]*rnNode{{name: "c"}, {name: "a", seq: 3}, {name: "b"}, {name: "d", seq: 1}}) {
		got = append(got, n.name)
	}
	if !slices.Equal(got, []string{"d", "b", "a", "c"}) {
		t.Error(got)
	}
}

func TestEditVars(t *testing.T) {
	list := []model.KV{{Name: "a", Value: "1", Enabled: true}, {Name: "s", Enabled: true, Secret: true}, {Name: "d", Value: "1", Enabled: true}}
	got, changed := rnEditVars(list, map[string]any{"a": "2", "s": "hidden", "n": "3"}, []string{"d"}, nil, nil)
	b, _ := json.Marshal(got)
	if !changed || len(got) != 3 || got[0].Value != "2" || got[1].Value != "" || strings.Contains(string(b), "hidden") {
		t.Error(string(b))
	}
}

// The whole run through the real parser, builder and scripts, once they exist.
func TestRunCommand(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("hi")) }))
	defer srv.Close()
	root := t.TempDir()
	for name, body := range map[string]string{
		"opencollection.yml": "opencollection: 1.0.0\n\ninfo:\n  name: T\n",
		"get.yml":            "info:\n  name: get\n  type: http\n  seq: 1\n\nhttp:\n  method: GET\n  url: " + srv.URL + "\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out := &rnBuffer{}
	s := &Session{Root: root, Runtime: map[string]any{}, State: map[string]any{}}
	got, err := rnDoRun(s, &Call{ID: 2, Raw: json.RawMessage(`{"target":"get.yml"}`), s: &server{out: out}})
	if err != nil && strings.Contains(err.Error(), "not implemented") {
		t.Skip(err)
	}
	res := out.events("result")
	if err != nil || len(res) != 1 {
		t.Fatal(got, err, res)
	}
	if e, _ := res[0]["error"].(string); strings.Contains(e, "not implemented") {
		t.Skip(e)
	}
	if res[0]["response"].(map[string]any)["data"] != "hi" {
		t.Error(res[0])
	}
}
