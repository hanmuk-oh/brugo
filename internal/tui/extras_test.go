package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/bubbles/v2/cursor"

	tea "charm.land/bubbletea/v2"
)

func TestGlobalEnvironment(t *testing.T) {
	ws := t.TempDir()
	write(t, ws, "workspace.yml", "opencollection: 1.0.0\ninfo:\n  name: ws\n  type: workspace\n")
	write(t, ws, "environments/shared.yml", "name: shared\nvariables:\n  - name: who\n    value: globe\n")
	t.Setenv("BRUGO_WORKSPACE", ws)
	m, _ := setup(t)
	press(m, "f3")
	wantOnScreen(t, m, "shared", "no global environment")
	press(m, "up", "enter")
	if m.global != "shared" || m.cfg.GlobalEnv != "shared" {
		t.Fatalf("global %q, saved %q", m.global, m.cfg.GlobalEnv)
	}
	m.setFocus(focusURL)
	press(m, "?w={{who}}", "ctrl+r")
	wait(t, m)
	wantOnScreen(t, m, `"q": "w=globe"`)
}

func TestDotEnvEditor(t *testing.T) {
	m, root := setup(t)
	write(t, root, ".env", "# keys\nWHO=old\n")
	os.Chmod(filepath.Join(root, ".env"), 0o600)
	click(t, m, "dotenv", 1, 0)
	wantOnScreen(t, m, "WHO=old", "# keys")
	m.screen.(*dotScreen).d.ta.SetValue("# keys\nWHO=fresh\n")
	press(m, "ctrl+s", "esc")
	if m.screen != nil {
		t.Fatal("still open")
	}
	b, _ := os.ReadFile(filepath.Join(root, ".env"))
	st, _ := os.Stat(filepath.Join(root, ".env"))
	if string(b) != "# keys\nWHO=fresh\n" || st.Mode().Perm() != 0o600 {
		t.Fatalf("%q %v", b, st.Mode())
	}
	m.setFocus(focusURL)
	press(m, "?w={{process.env.WHO}}", "ctrl+r")
	wait(t, m)
	wantOnScreen(t, m, `"q": "w=fresh"`)
}

func TestDotEnvDoesNotLoseChanges(t *testing.T) {
	m, root := setup(t)
	press(m, "f6")
	press(m, "A=1")
	press(m, "esc")
	wantOnScreen(t, m, "Discard")
	press(m, "n")
	if m.screen == nil {
		t.Fatal("closed")
	}
	write(t, root, ".env", "B=2\n") // another program wrote it meanwhile
	press(m, "ctrl+s")
	wantOnScreen(t, m, "changed by another program")
	press(m, "n")
	b, _ := os.ReadFile(filepath.Join(root, ".env"))
	if string(b) != "B=2\n" {
		t.Fatalf("%q", b)
	}
}

func TestCommandPalette(t *testing.T) {
	m, _ := setup(t)
	m.openPalette("")
	wantOnScreen(t, m, "Send Request", "Edit .env", "Environment: local", "Health")
	press(m, "evil", "enter")
	if m.pal != nil || m.cur != "evil.yml" {
		t.Fatalf("cur %q", m.cur)
	}
	press(m, "ctrl+p", ">env none", "enter")
	if m.env() != "" {
		t.Fatalf("env %q", m.env())
	}
	m.openPalette("")
	press(m, "zzzz")
	wantOnScreen(t, m, "Nothing matches")
	press(m, "enter", "esc")
	if m.pal != nil {
		t.Fatal("open")
	}
}

func TestPaletteClickAndFit(t *testing.T) {
	m, _ := setup(t)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.openPalette("")
	lines := strings.Split(m.render(), "\n")
	if len(lines) > 24 {
		t.Fatalf("%d lines", len(lines))
	}
	press(m, "evil")
	m.render()
	m.Update(tea.MouseClickMsg{X: m.pal.x + 3, Y: m.pal.y + 3, Button: tea.MouseLeft})
	if m.pal != nil || m.cur != "evil.yml" {
		t.Fatalf("cur %q", m.cur)
	}
}

// A blinking cursor must not move the selection back to the top.
func TestPaletteKeepsSelectionWhileBlinking(t *testing.T) {
	m, _ := setup(t)
	press(m, "ctrl+p", "down", "down")
	m.Update(cursor.BlinkMsg{})
	if m.pal.at != 2 {
		t.Fatalf("selection = %d, want 2", m.pal.at)
	}
}
