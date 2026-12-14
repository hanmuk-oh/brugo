package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/hanmuk-oh/brugo/internal/report"
	"github.com/hanmuk-oh/brugo/internal/runner"
	"github.com/hanmuk-oh/brugo/internal/update"
)

// The HTML report of a run on the Runner screen.

// saveReport asks where the report goes.
func (u *UI) saveReport() {
	s := u.runs
	if s == nil || s.running || s.done == nil || u.col == nil {
		return
	}
	u.saveReportAs(u.col.Name+" report "+s.started.Format("2006-01-02 1504"), u.writeReport)
}

// saveReportAs asks where a report goes, in the system's own dialog where there is one, and
// has write put it there.
func (u *UI) saveReportAs(name string, write func(path string)) {
	dir := downloadDir()
	def := freePath(dir, fileName(name), "html")
	if saveDialog == nil {
		u.askReportPath(dir, def, write)
		return
	}
	if u.picking {
		return
	}
	u.picking = true
	owner := u.hwnd
	go func() {
		path, ok, err := saveDialog(owner, "Save report", def)
		u.post(func() {
			u.picking = false
			switch {
			case err != nil:
				u.summary = "Save dialog failed: " + err.Error()
				u.askReportPath(dir, def, write)
			case ok: // the dialog has asked about replacing already
				write(path)
			}
		})
	}()
}

// askReportPath is for where there is no save dialog: the path is typed.
func (u *UI) askReportPath(dir, def string, write func(path string)) {
	u.prompt("Save report", def, "Save", func(path string) {
		if rest, ok := strings.CutPrefix(path, "~"); ok {
			if home, err := os.UserHomeDir(); err == nil {
				path = filepath.Join(home, rest)
			}
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		if st, err := os.Stat(path); err == nil && !st.IsDir() {
			u.confirm("Replace file?", path+" already exists.", "Replace", true, func() { write(path) })
			return
		}
		write(path)
	})
	u.modal.width = 620
}

// reportSaved says how saving went and opens the page.
func (u *UI) reportSaved(path string, err error) {
	if err != nil {
		u.summary = "Couldn't save the report: " + err.Error()
		return
	}
	u.summary = "Saved the report to " + path
	if err := openFile(path); err != nil {
		u.summary += " · couldn't open it: " + err.Error()
	}
}

// writeReport asks the engine what is secret, then writes the run to path.
func (u *UI) writeReport(path string) {
	u.call("completions", map[string]any{"path": ""}, func(out map[string]any) {
		s := u.runs
		if s == nil || s.done == nil {
			return
		}
		info := report.Info{
			Collection: u.col.Name, Environment: s.env, RunBy: report.Who(), Version: update.Current(),
			Started: s.started, Took: s.took, Note: s.haltReason(),
		}
		var items []report.Item
		for _, row := range s.rows {
			r := row.result
			if r == nil {
				continue
			}
			// A failed request's body is in the report: borrow it from disk for that.
			borrowed := r.Away && !r.Skipped && !r.Passed
			if borrowed {
				u.bodies.load(r)
			}
			c := *r
			if borrowed {
				u.bodies.park(r)
			}
			items = append(items, report.Item{Name: row.name, Path: row.rel, Method: row.method, Iteration: row.iteration, Result: &c})
		}
		root, secrets := u.col.Root, report.Secrets(out)
		u.pending++
		go func() {
			info.Commit, info.Dirty = report.Commit(context.Background(), root)
			err := writeHTML(path, info, items, secrets)
			u.post(func() {
				u.pending--
				u.reportSaved(path, err)
			})
		}()
	})
}

func writeHTML(path string, info report.Info, items []report.Item, secrets []string) error {
	var page strings.Builder
	if err := report.HTML(&page, info, items, secrets); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(page.String()), 0o600)
}

// haltReason says why a run ended before its last request, "" if it didn't.
func (s *runnerScreen) haltReason() string {
	switch {
	case s.done.Error != "":
		return "The run failed: " + s.done.Error
	case s.done.Halt == runner.HaltCancelled:
		return "The run was cancelled."
	case s.done.Halt == runner.HaltFailure:
		return "The run stopped after the first failure."
	case s.done.Halt == runner.HaltScript:
		return "A script stopped the run."
	}
	return ""
}

// environmentLabel names what a run takes its variables from.
func (u *UI) environmentLabel() string {
	env, global := u.env(), u.globalEnv()
	if global == "" {
		return env
	}
	return strings.TrimPrefix(env+" + global "+global, " + ")
}
