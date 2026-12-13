package ui

import (
	"github.com/hanmuk-oh/brugo/codegen"
	"os"
	"path/filepath"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"github.com/hanmuk-oh/brugo/runner"
)

// liveHarness opens a fresh collection on the real engine.
func liveHarness(t *testing.T) *harness {
	t.Helper()
	if _, err := runner.LocateCLI(runner.BruBin()); err != nil {
		t.Skip("bru CLI not available:", err)
	}
	e := runner.NewEngine(runner.BruBin())
	t.Cleanup(e.Close)
	out, err := e.Call("newCollection", map[string]any{"parent": t.TempDir(), "name": "Live"})
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{u: New(NewTheme(), e, out["root"].(string), nil, nil)}
	h.frame()
	return h
}

func (h *harness) click(x, y float32, b pointer.Buttons) {
	p := f32.Pt(x, y)
	h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: p})
	h.router.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: b, Position: p},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: p})
	h.frame()
	h.frame()
}

func (h *harness) answer(value string) {
	if value != "" {
		h.u.modal.field.SetText(value)
	}
	h.u.submitModal()
	h.u.waitOps()
	h.frame()
}

func TestSidebarCreateRenameCloneDelete(t *testing.T) {
	h := liveHarness(t)
	u := h.u
	u.newFolder("")
	h.answer("Users")
	u.newRequest("Users")
	h.answer("Get user")
	if u.selected != "Users/Get user.yml" {
		t.Fatalf("selected = %q (%s)", u.selected, u.summary)
	}
	u.renameItem("Users")
	h.answer("People")
	if u.node("People/Get user.yml") == nil {
		t.Fatalf("rename: %s", u.summary)
	}
	u.cloneItem("People/Get user.yml")
	u.waitOps()
	if u.selected != "People/Get user copy.yml" {
		t.Fatalf("clone selected = %q", u.selected)
	}
	h.press(key.NameDeleteForward, 0)
	if u.modal == nil || !u.modal.danger {
		t.Fatal("Delete must ask first")
	}
	h.press(key.NameEscape, 0)
	if u.modal != nil || u.node("People/Get user copy.yml") == nil {
		t.Fatal("Esc must cancel without deleting")
	}
	u.deleteItem("People/Get user copy.yml")
	h.answer("")
	if _, err := os.Stat(filepath.Join(u.col.Root, "People", "Get user copy.yml")); !os.IsNotExist(err) {
		t.Fatal("not deleted")
	}

	u.generateCode("People/Get user.yml")
	u.waitOps()
	h.frame()
	if u.modal == nil || u.modal.title != "Generate Code" {
		t.Fatalf("codegen: %s", u.summary)
	}
}

func TestRightClickOpensMenus(t *testing.T) {
	h := newHarness(t)
	h.click(100, 200, pointer.ButtonSecondary) // a row of the sample tree
	if h.u.popup == nil || len(h.u.popup.items) < 5 {
		t.Fatalf("row menu: %+v", h.u.popup)
	}
	if h.u.popup.at.X != 100 || h.u.popup.at.Y != 200 {
		t.Fatalf("menu at %v, want where the pointer is", h.u.popup.at)
	}
	h.press(key.NameEscape, 0)
	h.click(100, 700, pointer.ButtonSecondary) // empty space below the tree
	if h.u.popup == nil || len(h.u.popup.items) != 3 {
		t.Fatalf("empty-area menu: %+v", h.u.popup)
	}
	h.click(900, 500, pointer.ButtonPrimary) // outside
	if h.u.popup != nil {
		t.Fatal("click outside must close the menu")
	}
}

func TestDropTarget(t *testing.T) {
	heights, dirs := []int{20, 20, 20}, []bool{false, true, false}
	for _, c := range []struct{ from, offset, index, where int }{
		{0, 25, 1, -1}, {0, 30, 1, 0}, {0, 39, 1, 1}, {0, 45, 2, -1}, {2, -35, 0, -1}, {0, 500, 2, 1},
	} {
		if i, w := dropTarget(heights, dirs, c.from, c.offset); i != c.index || w != c.where {
			t.Errorf("from %d offset %d: got %d/%d want %d/%d", c.from, c.offset, i, w, c.index, c.where)
		}
	}
}

func TestMoveArgs(t *testing.T) {
	h := newHarness(t)
	for _, c := range []struct {
		rel, target string
		where       int
		dir, before string
		ok          bool
	}{
		{"health.yml", "users", 0, "users", "", true},
		{"health.yml", "users/get-user.yml", -1, "users", "users/get-user.yml", true},
		{"users", "users/get-user.yml", -1, "", "", false},
		{"health.yml", "health.yml", 1, "", "", false},
	} {
		dir, before, ok := h.u.moveArgs(c.rel, c.target, c.where)
		if dir != c.dir || before != c.before || ok != c.ok {
			t.Errorf("%s → %s %d: got %q %q %v", c.rel, c.target, c.where, dir, before, ok)
		}
	}
}

func TestCodeGeneration(t *testing.T) {
	r := codegen.From(map[string]any{"method": "post", "url": "http://x/a?b=1",
		"headers": map[string]any{"content-type": "application/json", "X-A": "it's"},
		"data":    `{"n":1}`})
	want := "curl --request POST \\\n  --url 'http://x/a?b=1' \\\n  --header 'X-A: it'\\''s' \\\n  --header 'content-type: application/json' \\\n  --data-raw '{\"n\":1}'"
	if got := r.Code("curl"); got != want {
		t.Fatalf("curl:\n%s", got)
	}
	for _, lang := range codegen.Langs {
		if r.Code(lang) == "" {
			t.Errorf("no %s", lang)
		}
	}
}

func TestDragReorders(t *testing.T) {
	h := liveHarness(t)
	for _, name := range []string{"a", "b"} {
		h.u.newRequest("")
		h.answer(name)
	}
	at := func(k pointer.Kind, y float32) {
		h.router.Queue(pointer.Event{Kind: k, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(100, y)})
		h.frame()
	}
	at(pointer.Press, 209) // second row
	at(pointer.Move, 194)
	at(pointer.Move, 174) // top half of the first row
	at(pointer.Release, 174)
	h.u.waitOps()
	if got := h.u.col.Nodes[0].Name; got != "b" {
		t.Fatalf("first = %q (%s)", got, h.u.summary)
	}
}
