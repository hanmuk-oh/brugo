package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func withFolder(t *testing.T) (*Model, string) {
	t.Helper()
	m, root := setup(t)
	write(t, root, "api/folder.yml", "info:\n  name: api\n  type: folder\n  seq: 1\n")
	write(t, root, "api/users.yml", "info:\n  name: Users\n  type: http\n  seq: 1\n\nhttp:\n  method: GET\n  url: \"{{base}}/users\"\n")
	m.reloadAll()
	return m, root
}

func rels(m *Model) []string {
	var out []string
	for _, n := range m.col.Nodes {
		out = append(out, n.Rel)
	}
	return out
}

func wantTree(t *testing.T, m *Model, want ...string) {
	t.Helper()
	if got := rels(m); !slices.Equal(got, want) {
		t.Fatalf("tree %v, want %v (%s)", got, want, m.status)
	}
}

func wantSeq(t *testing.T, root, rel, seq string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil || !strings.Contains(string(b), "seq: "+seq+"\n") {
		t.Fatalf("%s: want seq %s: %v\n%s", rel, seq, err, b)
	}
}

func key(m *Model, code rune, mod tea.KeyMod) { m.Update(tea.KeyPressMsg{Code: code, Mod: mod}) }

// zoneXY is where a zone was drawn.
func zoneXY(t *testing.T, m *Model, id string) (int, int) {
	t.Helper()
	m.z.Clear(id)
	m.render()
	for range 200 {
		if z := m.z.Get(id); !z.IsZero() {
			return z.StartX, z.StartY
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("no %q on screen:\n%s", id, shown(m))
	return 0, 0
}

func press1(m *Model, x, y int) { m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft}) }
func motion(m *Model, x, y int) { m.Update(tea.MouseMotionMsg{X: x, Y: y, Button: tea.MouseLeft}) }
func release(m *Model, x, y int) {
	m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
}

func TestReorderByKeyboardRenumbersLikeTheApp(t *testing.T) {
	m, root := withFolder(t)
	m.open("health.yml")
	key(m, tea.KeyDown, tea.ModShift)
	wantTree(t, m, "api", "api/users.yml", "evil.yml", "health.yml")
	wantSeq(t, root, "evil.yml", "1")
	wantSeq(t, root, "health.yml", "2")
	if m.sel != "health.yml" || m.cur != "health.yml" {
		t.Fatalf("sel %q cur %q", m.sel, m.cur)
	}
	press(m, "K")
	wantTree(t, m, "api", "api/users.yml", "health.yml", "evil.yml")
}

func TestMoveIntoAndOutOfFolderByKeyboard(t *testing.T) {
	m, root := withFolder(t)
	m.open("health.yml")
	press(m, "L")
	wantTree(t, m, "api", "api/users.yml", "api/health.yml", "evil.yml")
	wantSeq(t, root, "api/health.yml", "2")
	if m.sel != "api/health.yml" || m.cur != "api/health.yml" {
		t.Fatalf("sel %q cur %q", m.sel, m.cur)
	}
	press(m, "H")
	// Out of the folder, it lands right after it, ahead of the other requests.
	wantTree(t, m, "api", "api/users.yml", "health.yml", "evil.yml")
}

func TestMoveCarriesEditsAndResults(t *testing.T) {
	m, root := withFolder(t)
	m.open("health.yml")
	m.send(nil)
	wait(t, m)
	m.setFocus(focusURL)
	press(m, "?a=1")
	m.setFocus(focusTree)
	press(m, "L")
	d := m.docs["api/health.yml"]
	if d == nil || !d.dirty() || m.results["api/health.yml"] == nil || m.docs["health.yml"] != nil {
		t.Fatalf("doc %v results %v (%s)", d, m.results, m.status)
	}
	wantOnScreen(t, m, "?a=1", "200 OK")
	if !m.save(m.cur) {
		t.Fatal(m.status)
	}
	wantSeq(t, root, "api/health.yml", "2")
}

func TestMoveDirtySiblingKeepsNewSeq(t *testing.T) {
	m, root := withFolder(t)
	m.open("evil.yml")
	m.setFocus(focusURL)
	press(m, "?z=1")
	m.setFocus(focusTree)
	m.open("health.yml")
	key(m, tea.KeyDown, tea.ModShift)
	m.open("evil.yml")
	m.save("evil.yml")
	wantSeq(t, root, "evil.yml", "1")
}

func TestMoveFolderTakesItsContents(t *testing.T) {
	m, _ := withFolder(t)
	m.create("newFolder", "", "zed")
	m.open("api/users.yml")
	m.setFocus(focusURL)
	press(m, "x")
	m.setFocus(focusTree)
	m.moveItem("api", "zed", "")
	if d := m.docs["zed/api/users.yml"]; d == nil || !d.dirty() || m.cur != "zed/api/users.yml" {
		t.Fatalf("cur %q docs %v (%s)", m.cur, m.docs, m.status)
	}
}

func TestMoveCarriesAnOpenConnection(t *testing.T) {
	m, root := withFolder(t)
	write(t, root, "sock.yml", "info:\n  name: Sock\n  type: websocket\n  seq: 3\n\nwebsocket:\n  url: ws://localhost:1/x\n")
	m.reloadAll()
	m.open("sock.yml")
	l := m.openStream()
	if l == nil {
		t.Fatalf("no stream: %s %v", m.status, rels(m))
	}
	l.compose.SetValue("kept")
	m.closeScreen()
	m.moveItem("sock.yml", "api", "")
	if m.live["api/sock.yml"] != l || l.rel != "api/sock.yml" || len(m.live) != 1 {
		t.Fatalf("live %v (%s)", m.live, m.status)
	}
}

func TestDragToReorderShowsWhereItDrops(t *testing.T) {
	m, _ := withFolder(t)
	// rows: 0 api, 1 users, 2 health, 3 evil
	hx, hy := zoneXY(t, m, "row:2")
	_, ey := zoneXY(t, m, "row:3")
	press1(m, hx+4, hy)
	motion(m, hx+4, ey)
	wantOnScreen(t, m, "▼")
	release(m, hx+4, ey)
	wantTree(t, m, "api", "api/users.yml", "evil.yml", "health.yml")
	if strings.Contains(shown(m), "▼") {
		t.Fatal("indicator stays")
	}
}

func TestDragIntoFolderAndBackToRoot(t *testing.T) {
	m, _ := withFolder(t)
	hx, hy := zoneXY(t, m, "row:2")
	_, ay := zoneXY(t, m, "row:0")
	press1(m, hx+4, hy)
	motion(m, hx+4, ay)
	wantOnScreen(t, m, "into")
	release(m, hx+4, ay)
	wantTree(t, m, "api", "api/users.yml", "api/health.yml", "evil.yml")
	// Onto the collection's name: back to the root, at the end.
	hx, hy = zoneXY(t, m, "row:2")
	nx, ny := zoneXY(t, m, "colname")
	press1(m, hx+4, hy)
	motion(m, nx, ny)
	release(m, nx, ny)
	wantTree(t, m, "api", "api/users.yml", "evil.yml", "health.yml")
}

func TestClickWithoutDraggingMovesNothing(t *testing.T) {
	m, _ := withFolder(t)
	x, y := zoneXY(t, m, "row:2")
	press1(m, x+4, y)
	release(m, x+4, y)
	wantTree(t, m, "api", "api/users.yml", "health.yml", "evil.yml")
}

func TestMoveToFolderFromTheMenu(t *testing.T) {
	m, _ := withFolder(t)
	m.open("health.yml")
	m.moveDrop("health.yml")
	press(m, "down", "enter")
	wantTree(t, m, "api", "api/users.yml", "api/health.yml", "evil.yml")
}
