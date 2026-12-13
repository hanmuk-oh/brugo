package ui

import (
	"os"
	"path/filepath"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/pointer"
)

func TestFindVarRefs(t *testing.T) {
	got := findVarRefs("é{{a}} x {{ b.c }}\n{{}}{{d")
	want := []varRef{{1, 6, "a"}, {9, 18, "b.c"}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("%+v", got)
	}
}

// move puts the mouse somewhere.
func (h *harness) move(x, y float32) {
	h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(x, y)})
	h.frame()
	h.frame()
}

// hoverRow sweeps the mouse along a line and collects the tooltips it brings up.
func (h *harness) hoverRow(y float32) (map[string][2]string, map[string]float32) {
	tips, xs := map[string][2]string{}, map[string]float32{}
	for x := float32(330); x < 1190; x += 6 {
		h.u.tip = [3]string{}
		h.move(x, y)
		if n := h.u.tip[0]; n != "" {
			tips[n], xs[n] = [2]string{h.u.tip[1], h.u.tip[2]}, x
		}
	}
	return tips, xs
}

// urlRow is the y of the URL bar in the harness window.
const urlRow = 108

func TestVariableTooltips(t *testing.T) {
	h, p := newLiveRequest(t)
	u := h.u
	write := func(name, text string) {
		path := filepath.Join(u.col.Root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("environments/local.yml", "name: local\nvariables:\n  - name: host\n    value: http://127.0.0.1:1\n  - name: base\n    value: \"{{host}}/v1\"\n  - name: pin\n    secret: true\n")
	write(".env", "API_SECRET=very-hidden\n")
	u.reload()
	h.frame()
	u.setEnv(0)
	h.frame()
	d := p.draft
	d.preVars = append(d.preVars, newRow("who", "Ada", true, nil))
	d.url.SetText("{{base}}/{{who}}/{{nope}}/{{pin}}?k={{process.env.API_SECRET}}")
	h.frame()
	h.frame()
	u.waitOps()
	h.frame()
	if !u.complete.loaded {
		t.Fatalf("variables not fetched: %s", u.summary)
	}

	tips, xs := h.hoverRow(urlRow)
	check := func(name, value, source string) {
		t.Helper()
		if got := tips[name]; got != [2]string{value, source} {
			t.Errorf("%s: %q", name, got)
		}
	}
	check("base", "http://127.0.0.1:1/v1", "Environment · local")
	check("who", "Ada", "Request variable")
	check("nope", "Not defined", "No environment, collection, folder, request or runtime variable has this name")
	check("pin", "(empty)", "Environment · local")
	check("process.env.API_SECRET", masked, ".env file · secret")
	if t.Failed() {
		t.Logf("tips: %v vars: %v", tips, u.allVariables())
	}

	h.move(xs["base"], urlRow)
	h.shot(t, "vars-tooltip")
	h.move(xs["nope"], urlRow)
	h.shot(t, "vars-undefined")
	h.move(10, 600)

	// The same in a header value and the body.
	p.section = 2
	d.headers = append(d.headers, newRow("X-Who", "Bearer {{who}} {{missing}}", true, nil))
	h.frame()
	h.shot(t, "vars-headers")
	p.section = 1
	d.setBodyMode("json")
	d.body.SetText("{\n  \"who\": \"{{who}}\",\n  \"other\": {{missing}},\n  \"key\": \"{{process.env.API_SECRET}}\"\n}")
	h.frame()
	h.shot(t, "vars-body")
	u.cfg.Prefs.Theme = "light"
	u.applyPrefs()
	h.frame()
	h.move(xs["base"], urlRow)
	h.shot(t, "vars-light")
	u.cfg.Prefs.Theme = ""
	u.applyPrefs()
}
