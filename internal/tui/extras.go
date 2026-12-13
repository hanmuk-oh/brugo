package tui

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"

	"github.com/hanmuk-oh/brugo/internal/collection"
)

// ---------------------------------------------------------------- global environment

// loadGlobals re-reads the workspace's environments, keeping the selection by name.
func (m *Model) loadGlobals() {
	ws := os.Getenv("BRUGO_WORKSPACE")
	if ws == "" {
		ws = m.cfg.Workspace
	}
	if ws != "" {
		m.workspace = collection.FindWorkspace(ws, nil)
	} else {
		m.workspace = collection.FindWorkspace(m.col.Root, collection.DefaultWorkspaces())
	}
	m.globals = collection.GlobalEnvs(m.workspace)
	m.global = ""
	if slices.Contains(m.globals, m.cfg.GlobalEnv) {
		m.global = m.cfg.GlobalEnv
	}
	m.eng.SetGlobalEnv(m.workspace, m.global)
}

func (m *Model) setGlobal(name string) {
	m.global, m.cfg.GlobalEnv = name, name
	m.eng.SetGlobalEnv(m.workspace, name)
	m.saveConfig()
}

func (m *Model) globalDrop() {
	m.loadGlobals()
	if m.workspace == "" {
		m.status = "No Bruno workspace (a folder with workspace.yml) found; set BRUGO_WORKSPACE"
		return
	}
	items := append(slices.Clone(m.globals), "no global environment")
	cur := slices.Index(m.globals, m.global)
	if cur < 0 {
		cur = len(items) - 1
	}
	m.openDrop("global", items, cur, func(i int) {
		name := ""
		if i < len(m.globals) {
			name = m.globals[i]
		}
		m.setGlobal(name)
	})
}

// ---------------------------------------------------------------- .env

// dotEnv is the collection's .env file being edited.
type dotEnv struct {
	ta     textarea.Model
	disk   string // the file as last read or written
	shown  string // the editor's text for it
	exists bool
}

func (d *dotEnv) dirty() bool { return d.ta.Value() != d.shown }

func (m *Model) dotEnvPath() string { return filepath.Join(m.col.Root, ".env") }

func (m *Model) openDotEnv() tea.Cmd {
	b, err := os.ReadFile(m.dotEnvPath())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		m.status = err.Error()
		return nil
	}
	m.commit()
	d := &dotEnv{ta: textarea.New(), disk: string(b), exists: err == nil}
	d.ta.Prompt, d.ta.ShowLineNumbers, d.ta.CharLimit, d.ta.MaxHeight, d.ta.MaxWidth = "", false, 0, 0, 0
	s := &dotScreen{m: m, d: d}
	m.show(s)
	d.ta.SetValue(strings.ReplaceAll(d.disk, "\r\n", "\n"))
	d.shown = d.ta.Value()
	d.ta.MoveToBegin()
	return d.ta.Focus()
}

func (m *Model) saveDotEnv(force bool) {
	s, ok := m.screen.(*dotScreen)
	if !ok || (s.d.exists && !s.d.dirty()) {
		return
	}
	d, path := s.d, m.dotEnvPath()
	if b, err := os.ReadFile(path); !force && (string(b) != d.disk || (err == nil) != d.exists) {
		m.confirm(".env was changed by another program. Overwrite it?", func() tea.Cmd { m.saveDotEnv(true); return nil })
		return
	}
	out := d.ta.Value()
	if strings.Contains(d.disk, "\r\n") {
		out = strings.ReplaceAll(out, "\n", "\r\n")
	}
	if err := collection.WriteKeepingMode(path, []byte(out)); err != nil {
		m.status = "Not saved: " + err.Error()
		return
	}
	d.disk, d.shown, d.exists = out, d.ta.Value(), true
	m.status = "Saved .env"
	// The Node engine reads .env only when told to; the Go engine reads it on every run.
	if _, err := m.eng.Call("dotenv", nil); err != nil {
		m.status = err.Error()
	}
}

type dotScreen struct {
	m *Model
	d *dotEnv
}

func (s *dotScreen) dirty() bool { return s.d.dirty() }

func (s *dotScreen) resize(w, h int) {
	s.d.ta.SetWidth(w - 2)
	s.d.ta.SetHeight(max(h-4, 1))
}

func (s *dotScreen) key(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "f6":
		s.m.closeScreen()
	case "ctrl+s":
		s.m.saveDotEnv(false)
	default:
		return s.update(msg)
	}
	return nil
}

func (s *dotScreen) update(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	s.d.ta, cmd = s.d.ta.Update(msg)
	return cmd
}

func (s *dotScreen) click(msg tea.MouseClickMsg) tea.Cmd {
	switch {
	case s.m.in("envsave", msg):
		s.m.saveDotEnv(false)
	case s.m.in("envclose", msg):
		s.m.closeScreen()
	case s.m.in("dotenvtext", msg):
		x, y := s.m.z.Get("dotenvtext").Pos(msg)
		place(&s.d.ta, x, y)
	}
	return nil
}

func (s *dotScreen) wheel(delta int) { scroll(&s.d.ta, delta) }

// scroll moves an editor's cursor, and with it the view.
func scroll(ta *textarea.Model, delta int) {
	for range max(delta, -delta) {
		if delta < 0 {
			ta.CursorUp()
		} else {
			ta.CursorDown()
		}
	}
	*ta, _ = ta.Update(nil)
}

func (s *dotScreen) view(w, h int) string {
	m, d := s.m, s.d
	title := " .env"
	if d.dirty() {
		title += " ●"
	}
	if !d.exists {
		title += muted.Render("  (new file)")
	}
	bar := " " + m.z.Mark("envsave", button.Render("Save ^S")) + " " + m.z.Mark("envclose", button.Render("Close Esc")) +
		muted.Render("  read by {{process.env.NAME}}")
	text := strings.Split(m.z.Mark("dotenvtext", d.ta.View()), "\n")
	return box(append([]string{accent.Render(title), bar}, text...), w, h, true)
}
