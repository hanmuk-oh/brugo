package ui

import (
	"encoding/json"
	"strings"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/pointer"
)

func mustJSON(t *testing.T, text string, into any) {
	t.Helper()
	if err := json.Unmarshal([]byte(text), into); err != nil {
		t.Fatal(err)
	}
}

func TestTabInsertAndMove(t *testing.T) {
	widths := []int{100, 100, 100}
	for x, want := range map[int]int{-10: 0, 49: 0, 51: 1, 149: 1, 151: 2, 249: 2, 251: 3, 900: 3} {
		if got := tabInsert(widths, x); got != want {
			t.Errorf("x %d: %d, want %d", x, got, want)
		}
	}
	a, b, c := &page{key: "a"}, &page{key: "b"}, &page{key: "c"}
	for _, m := range []struct {
		from, to int
		want     string
	}{{0, 3, "bca"}, {0, 2, "bac"}, {2, 0, "cab"}, {1, 1, "abc"}, {1, 2, "abc"}} {
		got := ""
		for _, p := range moveTab([]*page{a, b, c}, m.from, m.to) {
			got += p.key
		}
		if got != m.want {
			t.Errorf("move %d before %d: %s, want %s", m.from, m.to, got, m.want)
		}
	}
}

func TestDragTabs(t *testing.T) {
	h := newHarness(t)
	u := h.u
	for _, rel := range []string{"auth/login.yml", "health.yml", "users/get-user.yml"} {
		u.selected = rel
		h.frame()
	}
	order := func() string {
		var keys []string
		for _, p := range u.pages {
			keys = append(keys, p.key)
		}
		return strings.Join(keys, " ")
	}
	start := order()
	if len(u.pages) != 3 {
		t.Fatalf("tabs: %s", start)
	}
	const y = 70
	at := func(k pointer.Kind, x float32) {
		h.router.Queue(pointer.Event{Kind: k, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(x, y)})
		h.frame()
	}
	left := float32(333) // the strip starts right of the sidebar
	third := left + float32(u.pages[0].width+u.pages[1].width) + 20

	// A click selects, without moving anything.
	at(pointer.Press, left+20)
	at(pointer.Release, left+20)
	h.frame()
	if u.selected != u.pages[0].key || order() != start {
		t.Fatalf("click: selected %s, order %s", u.selected, order())
	}

	at(pointer.Press, third)
	at(pointer.Move, third-40)
	at(pointer.Move, left+10)
	if !u.tabDrag.active || u.tabDrag.to != 0 {
		t.Fatalf("dragging: %+v", u.tabDrag)
	}
	h.shot(t, "tab-drag")
	at(pointer.Release, left+10)
	h.frame()
	if got, want := order(), "users/get-user.yml auth/login.yml health.yml"; got != want {
		t.Fatalf("order = %s, want %s", got, want)
	}
	if u.selected != "users/get-user.yml" {
		t.Errorf("selected = %s", u.selected)
	}

	// And back to the end.
	at(pointer.Press, left+20)
	at(pointer.Move, left+80)
	at(pointer.Move, 1100)
	at(pointer.Release, 1100)
	h.frame()
	if got := order(); got != start {
		t.Fatalf("order = %s, want %s", got, start)
	}
}
