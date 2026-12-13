package ui

import (
	"slices"
	"testing"

	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

func TestShotChrome(t *testing.T) {
	h := liveHarness(t)
	h.u.newFolder("")
	h.answer("Users")
	for _, n := range []string{"a", "b"} {
		h.u.newRequest("")
		h.answer(n)
	}
	h.u.summary = ""
	h.shot(t, "main")
	h.cursorAt(321, 400)
	h.shot(t, "divider-hover")
	h.cursorAt(700, 30)
	h.click(1150, 787, pointer.ButtonPrimary)
	h.shot(t, "engine")
}

func TestSidebarPlusButtons(t *testing.T) {
	h := newHarness(t)
	labels := func() (out []string) {
		if h.u.popup != nil {
			for _, it := range h.u.popup.items {
				out = append(out, it.label)
			}
		}
		return out
	}
	h.click(296, 146, pointer.ButtonPrimary) // beside the filter
	if got := labels(); !slices.Equal(got, []string{"New Request", "New Folder"}) {
		t.Fatalf("filter +: %q", got)
	}
	h.press(key.NameEscape, 0)
	h.click(296, 72, pointer.ButtonPrimary) // beside My Collections
	if got := labels(); len(got) != 4 || got[0] != "Open Collection…" {
		t.Fatalf("collections +: %q", got)
	}
	h.press(key.NameEscape, 0)
	h.click(150, 146, pointer.ButtonPrimary) // the box next to the magnifier still takes the keyboard
	if !h.router.Source().Focused(&h.u.filter) {
		t.Error("filter not focused")
	}
}

func TestEngineRestart(t *testing.T) {
	h := liveHarness(t)
	u := h.u
	u.newRequest("")
	h.answer("a")
	before := u.engine.Info()
	if before.State != runner.EngineResident || before.Version == "" {
		t.Fatalf("info = %+v", before)
	}
	u.vars = map[string]any{"token": "x"}
	u.restartEngine()
	if u.modal == nil || !u.modal.danger {
		t.Fatal("restarting a live engine must ask first")
	}
	h.answer("")
	if _, err := u.engine.Call("readItem", map[string]any{"path": "a.yml"}); err != nil {
		t.Fatalf("after restart: %v", err) // the collection is opened again
	}
	after := u.engine.Info()
	if after.State != runner.EngineResident || len(u.vars) != 0 {
		t.Fatalf("after = %+v, vars %v", after, u.vars)
	}
}
