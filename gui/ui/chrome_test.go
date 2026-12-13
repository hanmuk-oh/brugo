package ui

import (
	"slices"
	"testing"

	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"github.com/hanmuk-oh/brugo/runner"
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

func TestEnginePopup(t *testing.T) {
	if runner.Native() {
		t.Skip("the Go engine has no per-run fallback")
	}
	h := newHarness(t)
	h.u.engine.Call("ping", nil) // waits for the start to give up
	h.frame()
	open := func() {
		t.Helper()
		h.click(1150, 787, pointer.ButtonPrimary)
		if !h.u.engineInfo.open {
			t.Fatal("clicking the engine status did not open the popup")
		}
	}
	open()
	in := h.u.engine.Info()
	if in.State != runner.EnginePerRun || in.Error == "" {
		t.Fatalf("info = %+v", in)
	}
	h.shot(t, "engine-fallback")
	h.click(912, 486, pointer.ButtonPrimary) // the Engine dropdown
	if !h.u.engineInfo.dd.open {
		t.Fatal("the engine dropdown did not open")
	}
	h.shot(t, "engine-dropdown")
	h.press(key.NameEscape, 0)
	if h.u.engineInfo.dd.open || !h.u.engineInfo.open {
		t.Fatal("Esc closes the list first")
	}
	h.press(key.NameEscape, 0)
	if h.u.engineInfo.open {
		t.Fatal("Esc did not close it")
	}
	open()
	h.click(500, 300, pointer.ButtonPrimary)
	if h.u.engineInfo.open {
		t.Fatal("a click outside did not close it")
	}
}

func TestEngineRestart(t *testing.T) {
	h := liveHarness(t)
	u := h.u
	u.newRequest("")
	h.answer("a")
	before := u.engine.Info()
	if before.State != runner.EngineResident || before.PID == 0 || before.CLIVersion == "" || before.NodeVersion == "" && !runner.Native() {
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
	if after.State != runner.EngineResident || (after.PID == before.PID && !runner.Native()) || len(u.vars) != 0 {
		t.Fatalf("after = %+v, vars %v", after, u.vars)
	}
}
