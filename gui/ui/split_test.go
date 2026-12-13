package ui

import (
	"path/filepath"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"github.com/hanmuk-oh/brugo/config"
	"github.com/hanmuk-oh/brugo/runner"
)

func (h *harness) mouse(kind pointer.Kind, x, y float32) {
	e := pointer.Event{Kind: kind, Source: pointer.Mouse, Position: f32.Pt(x, y)}
	if kind != pointer.Move || h.held {
		e.Buttons = pointer.ButtonPrimary
	}
	h.router.Queue(e)
}

func (h *harness) cursorAt(x, y float32) pointer.Cursor {
	h.mouse(pointer.Move, x, y)
	h.frame()
	return h.router.Cursor()
}

// divider scans a line across the window for the resize cursor. upright dividers are found
// along y = across, the others along x = across. It returns the first and last pixel.
func (h *harness) divider(t *testing.T, upright bool, across float32, from, to int) (lo, hi int) {
	t.Helper()
	want := pointer.CursorRowResize
	if upright {
		want = pointer.CursorColResize
	}
	lo, hi = -1, -1
	for i := from; i < to; i++ {
		x, y := float32(i), across
		if !upright {
			x, y = across, float32(i)
		}
		if h.cursorAt(x, y) == want {
			if lo < 0 {
				lo = i
			}
			hi = i
		} else if lo >= 0 {
			break
		}
	}
	if lo < 0 {
		t.Fatalf("no divider between %d and %d", from, to)
	}
	return lo, hi
}

// drag pulls the pointer by (dx, dy) as a real mouse does: several moves between two frames.
func (h *harness) drag(x, y, dx, dy float32) {
	const frames, perFrame = 5, 6
	h.mouse(pointer.Move, x, y)
	h.frame()
	h.held = true
	h.mouse(pointer.Press, x, y)
	h.frame()
	for i := 1; i <= frames*perFrame; i++ {
		f := float32(i) / (frames * perFrame)
		h.mouse(pointer.Move, x+dx*f, y+dy*f)
		if i%perFrame == 0 {
			h.frame()
		}
	}
	h.held = false
	h.mouse(pointer.Release, x+dx, y+dy)
	h.frame()
	h.frame()
}

// follows drags the divider found on a line by delta and checks it ends up under the pointer.
func (h *harness) follows(t *testing.T, name string, upright bool, across float32, from, to int, delta float32) {
	t.Helper()
	lo, hi := h.divider(t, upright, across, from, to)
	if hi-lo+1 < 8 {
		t.Errorf("%s: hit area is %dpx", name, hi-lo+1)
	}
	mid := float32(lo+hi+1) / 2
	for _, d := range []float32{delta, -delta} {
		x, y, dx, dy := mid, across, d, float32(0)
		if !upright {
			x, y, dx, dy = across, mid, 0, d
		}
		h.drag(x, y, dx, dy)
		mid += d
		got, gotHi := h.divider(t, upright, across, from, to)
		if m := float32(got+gotHi+1) / 2; m < mid-2 || m > mid+2 {
			t.Errorf("%s: dragged by %v, divider at %v, pointer at %v", name, d, m, mid)
		}
		mid = float32(got+gotHi+1) / 2
	}
}

func TestDividersFollowThePointer(t *testing.T) {
	t.Run("sidebar", func(t *testing.T) {
		h := newHarness(t)
		h.follows(t, "sidebar", true, 400, 200, 600, 90)
	})
	t.Run("sidebar zoomed", func(t *testing.T) {
		h := newHarness(t)
		h.u.cfg.Zoom = 1.5
		h.follows(t, "sidebar at 150%", true, 500, 350, 750, 90)
	})
	t.Run("beside", func(t *testing.T) {
		h := liveHarness(t)
		h.u.newRequest("")
		h.answer("a")
		h.follows(t, "request/response beside", true, 500, 400, 1200, 90)
	})
	t.Run("below", func(t *testing.T) {
		h := liveHarness(t)
		h.u.newRequest("")
		h.answer("a")
		h.u.cfg.Stacked = true
		h.follows(t, "request/response below", false, 700, 120, 780, 60)
	})
	t.Run("devtools", func(t *testing.T) {
		h := newHarness(t)
		h.u.toggleDevtools()
		h.follows(t, "devtools", false, 100, 100, 780, 90)
	})
	t.Run("git", func(t *testing.T) {
		h := newGitHarness(t)
		h.u.openGit(gitChanges)
		h.settle()
		h.follows(t, "git changes", true, 500, 200, 900, 90)
		h.u.gitSetTab(gitHistory)
		h.settle()
		h.follows(t, "git history", true, 500, 200, 900, 90)
	})
	t.Run("runner", func(t *testing.T) {
		h := runnerHarness(t)
		h.openRun("")
		h.press(key.NameReturn, key.ModShortcut)
		h.finishRun()
		h.follows(t, "runner", true, 600, 200, 1100, 90)
	})
	t.Run("graphql", func(t *testing.T) {
		h := liveHarness(t)
		h.u.newRequest("")
		h.u.create.typ, h.u.create.method = "graphql-request", "POST"
		h.answer("Gql")
		h.open(t, "Gql.yml")
		h.follows(t, "graphql query/variables", false, 450, 200, 780, 60)
	})
}

func TestDividerSizesAreKeptAndBounded(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BRU_NODE", "/nonexistent/node")
	e := runner.NewEngine("/nonexistent/bru")
	t.Cleanup(e.Close)
	sample := filepath.Join("..", "..", "examples", "sample-api")
	open := func() *harness {
		h := &harness{u: New(NewTheme(), e, sample, nil, config.Load(dir))}
		h.frame()
		return h
	}
	h := open()
	h.drag(321, 400, -500, 0) // far past the narrowest
	if got := config.Load(dir).Sidebar; got != 220 {
		t.Fatalf("narrowest sidebar = %d", got)
	}
	h.drag(221, 400, 900, 0)
	if got := config.Load(dir).Sidebar; got != 640 {
		t.Fatalf("widest sidebar = %d", got)
	}
	h.drag(641, 400, -240, 0)
	h.u.toggleDevtools()
	h.frame()
	lo, hi := h.divider(t, false, 100, 100, 780)
	h.drag(100, float32(lo+hi+1)/2, 0, -100)
	share := config.Load(dir).Splits["devtools"]
	if share <= 0 || share >= 0.62 {
		t.Fatalf("devtools share = %v", share)
	}

	again := open()
	if again.u.side.width != 400 {
		t.Errorf("sidebar width = %v, want 400", again.u.side.width)
	}
	again.u.toggleDevtools()
	again.frame()
	if again.u.tools.dev.split.ratio != share {
		t.Errorf("devtools share = %v, want %v", again.u.tools.dev.split.ratio, share)
	}
}
