package ui

import (
	"strings"
	"testing"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
)

func TestCompletionAt(t *testing.T) {
	for _, c := range []struct {
		text   string
		forced bool
		prefix string
		braces bool
		ok     bool
	}{
		{"http://{{ho", false, "ho", true, true},
		{"{{", false, "", true, true},
		{"{{a}} x", false, "", false, false},
		{"{{a}} ran", true, "ran", false, true},
		{`{"a": "b"`, false, "", false, false},
		{"{{\nabc", false, "", false, false},
		{"", true, "", false, true},
	} {
		r := []rune(c.text)
		start, braces, ok := completionAt(r, len(r), c.forced)
		if ok != c.ok || braces != c.braces || (ok && string(r[start:]) != c.prefix) {
			t.Errorf("%q: start %d braces %v ok %v", c.text, start, braces, ok)
		}
	}
}

func TestSuggestions(t *testing.T) {
	vars := []variable{{"baseUrl", "http://x", "env"}, {"token", "abc", "runtime"}}
	got := suggestions(vars, []string{"randomUUID", "timestamp"}, langNone, true, "u")
	if len(got) != 2 || got[0].Label != "baseUrl" && got[0].Label != "$randomUUID" {
		t.Errorf("%+v", got)
	}
	if got = suggestions(vars, []string{"randomUUID"}, langNone, false, "rand"); len(got) != 1 || got[0].Insert != "{{$randomUUID}}" {
		t.Errorf("forced: %+v", got)
	}
	if got = suggestions(vars, nil, langJS, false, "token"); got[0].Insert != `bru.getVar("token")` || got[0].Detail != "••••••" {
		t.Errorf("script: %+v", got)
	}
}

// typeText types into the focused editor.
func (h *harness) typeText(s string) {
	h.u.complete.target.Insert(s)
	h.frame()
	h.u.waitOps()
	h.frame()
}

func TestAutocompleteInEditors(t *testing.T) {
	h, p := newLiveRequest(t)
	u, d := h.u, p.draft
	d.preVars = append(d.preVars, newRow("myVar", "hello", true, nil))
	d.url.SetText("http://x/")
	h.frame()
	d.url.SetCaret(d.url.Len(), d.url.Len())
	h.router.Source().Execute(key.FocusCmd{Tag: &d.url})
	h.frame()
	h.frame()
	if u.complete.target != &d.url || u.complete.open {
		t.Fatalf("focused URL: target %v open %v", u.complete.target == &d.url, u.complete.open)
	}
	d.url.Insert("{{myV")
	h.frame()
	u.waitOps()
	h.frame()
	if !u.complete.open || len(u.complete.items) == 0 || u.complete.items[0].Label != "myVar" {
		t.Fatalf("after {{: %+v", u.complete.items)
	}
	h.shot(t, "complete-braces")
	h.press(key.NameReturn, 0)
	if got := d.url.Text(); got != "http://x/{{myVar}}" || u.complete.open || u.Running() {
		t.Fatalf("accept: %q open=%v", got, u.complete.open)
	}

	p.section = 1 // body
	d.setBodyMode("json")
	h.frame()
	h.router.Source().Execute(key.FocusCmd{Tag: &d.body})
	h.frame()
	h.frame()
	d.body.Insert(`{"id": "`)
	h.frame()
	h.press(key.NameSpace, key.ModShortcut)
	u.waitOps()
	h.typeText(" ") // what Windows sends along with Ctrl+Space
	if d.body.Text() != `{"id": "` {
		t.Fatalf("Ctrl+Space typed a space: %q", d.body.Text())
	}
	if !u.complete.open || len(u.complete.items) < 20 {
		t.Fatalf("Ctrl+Space: open=%v %d items, %d funcs", u.complete.open, len(u.complete.items), len(u.complete.funcs))
	}
	d.body.Insert("randomUU")
	h.frame()
	h.shot(t, "complete-func")
	h.press(key.NameTab, 0)
	if got := d.body.Text(); got != `{"id": "{{$randomUUID}}` {
		t.Fatalf("function: %q", got)
	}

	d.body.Insert(" {{")
	h.frame()
	h.press(key.NameEscape, 0)
	h.frame()
	if u.complete.open || !strings.HasSuffix(d.body.Text(), "{{") {
		t.Fatal("Esc must close the list and keep the text")
	}
}

func TestAutocompleteClick(t *testing.T) {
	h, p := newLiveRequest(t)
	u, d := h.u, p.draft
	d.preVars = append(d.preVars, newRow("myVar", "hello", true, nil))
	d.url.SetText("http://x/")
	h.frame()
	d.url.SetCaret(d.url.Len(), d.url.Len())
	h.router.Source().Execute(key.FocusCmd{Tag: &d.url})
	h.frame()
	h.frame()
	d.url.Insert("{{myV")
	h.frame()
	u.waitOps()
	h.frame()
	list, _ := h.popup(t)
	h.click(float32(list.Min.X+20), float32(list.Min.Y+12), pointer.ButtonPrimary) // the first row
	h.frame()
	if got := d.url.Text(); got != "http://x/{{myVar}}" || u.complete.open {
		t.Fatalf("click: %q open=%v", got, u.complete.open)
	}
}
