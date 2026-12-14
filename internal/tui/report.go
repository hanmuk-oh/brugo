package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/hanmuk-oh/brugo/internal/desktop"
	"github.com/hanmuk-oh/brugo/internal/report"
	"github.com/hanmuk-oh/brugo/internal/update"
)

// openReport shows a saved report in the browser; tests replace it.
var openReport = desktop.Open

// saveReport writes the finished run as one HTML file.
func (s *runScreen) saveReport() tea.Cmd {
	m := s.m
	if s.running || !s.results || len(s.rows) == 0 || m.col.Root != s.root {
		return nil
	}
	return m.askReport(m.col.Name+" report "+s.started.Format("2006-01-02 1504"), s.writeReport)
}

// askReport asks where a report goes, writes it there and opens it.
func (m *Model) askReport(name string, save func(path string) error) tea.Cmd {
	dir, def := downloadPath(name, "html")
	return m.ask("Save the report to (relative: Downloads)", def, func(path string) {
		if rest, ok := strings.CutPrefix(path, "~"); ok {
			if home, err := os.UserHomeDir(); err == nil {
				path = filepath.Join(home, rest)
			}
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		write := func() tea.Cmd {
			if err := save(path); err != nil {
				m.status = "Couldn't save the report: " + err.Error()
			} else {
				m.status = "Saved the report to " + path
				if err := openReport(path); err != nil {
					m.status += " · couldn't open it: " + err.Error()
				}
			}
			return nil
		}
		if st, err := os.Stat(path); err == nil && !st.IsDir() {
			m.confirm("Replace "+clean(filepath.Base(path))+"?", write)
			return
		}
		write()
	})
}

func (s *runScreen) writeReport(path string) error {
	known, err := s.m.eng.Call("completions", map[string]any{"path": ""})
	if err != nil {
		return err
	}
	info := report.Info{
		Collection: s.m.col.Name, Environment: s.env, RunBy: report.Who(), Version: update.Current(),
		Started: s.started, Took: s.took, Note: s.note,
	}
	info.Commit, info.Dirty = report.Commit(context.Background(), s.root)
	var items []report.Item
	for _, row := range s.rows {
		items = append(items, report.Item{Name: row.name, Path: row.rel, Method: row.method, Iteration: row.iteration, Result: row.result})
	}
	var page strings.Builder
	if err := report.HTML(&page, info, items, report.Secrets(known)); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(page.String()), 0o600)
}
