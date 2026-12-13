package tui

// Handing things to the system: a response body to the program it has for it, a file of the
// collection to the file manager.

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"

	tea "charm.land/bubbletea/v2"

	"github.com/hanmuk-oh/brugo/internal/desktop"
	"github.com/hanmuk-oh/brugo/internal/runner"
)

// openFile and showPath are replaced by tests.
var openFile = func(path string) error {
	cmd, err := desktop.OpenCommand(path)
	if err != nil {
		return err
	}
	return quietly(cmd)
}

var showPath = func(path string, isDir bool) error {
	cmds, err := desktop.RevealCommands(path, isDir)
	if err != nil {
		return err
	}
	return desktop.StartFirst(cmds)
}

// quietly starts cmd without waiting for it; it gets none of the terminal.
func quietly(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() // explorer.exe reports failure even when it worked
	return nil
}

func openLabel() string {
	if desktop.OnWSL() {
		return "Open in Windows o"
	}
	return "Open in app o"
}

// openBody writes the body to a temporary file and opens that.
func (m *Model) openBody(rel string, r *runner.Result) {
	if r == nil || r.Status == 0 {
		m.status = "No response to open"
		return
	}
	data, note, err := m.content(r)
	if err == nil {
		name := "response"
		if n := m.node(rel); n != nil {
			_, file := downloadPath(n.Name, "x")
			name = filepath.Base(file[:len(file)-2])
		}
		var dir string
		if dir, err = os.MkdirTemp("", "brugo-open-"); err == nil {
			path := filepath.Join(dir, name+"."+desktop.Extension(mediaType(r, data), m.binary(r)))
			if err = os.WriteFile(path, data, 0o600); err == nil {
				if err = openFile(path); err == nil {
					m.status = "Opened " + path + note
					return
				}
				err = errors.New(err.Error() + " · the file is at " + path)
			}
		}
	}
	m.status = "Couldn't open: " + err.Error()
}

// revealPath shows a file selected in its folder, or opens a folder.
func (m *Model) revealPath(path string) {
	path, err := filepath.Abs(path)
	var info os.FileInfo
	if err == nil {
		info, err = os.Stat(path)
	}
	if err == nil {
		err = showPath(path, info.IsDir())
	}
	if err != nil {
		m.status = "Couldn't show it: " + err.Error()
		return
	}
	m.status = "Showing " + path
}

// revealItem shows a tree item's file; "" is the collection's folder.
func (m *Model) revealItem(rel string) tea.Cmd {
	m.revealPath(filepath.Join(m.col.Root, filepath.FromSlash(rel)))
	return nil
}

func init() {
	register(func(m *Model) []command {
		out := []command{{title: "Show Collection in File Manager", do: func() tea.Cmd { return m.revealItem("") }}}
		if rel := m.sel; m.node(rel) != nil {
			out = append(out, command{title: "Show in File Manager", detail: clean(rel), do: func() tea.Cmd { return m.revealItem(rel) }})
		}
		if rel, r := m.cur, m.results[m.cur]; r != nil {
			out = append(out, command{title: "Open Response in External Program", do: func() tea.Cmd { m.openBody(rel, r); return nil }})
		}
		return out
	})
}
