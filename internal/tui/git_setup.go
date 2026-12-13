package tui

// The Git screen of a collection that is in no repository: start one, or connect it to a
// remote. Mirrors ui/git_setup.go.

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// idle: a repository git refuses to read is still there, so there is nothing to set up then.
func (s *gitScreen) setupIdle() bool {
	return s.probed && s.installed && s.busy == "" && s.probeErr == ""
}

// setupRun runs one setup step off the UI goroutine. A network one can be cancelled.
func (s *gitScreen) setupRun(label string, network bool, work func(context.Context, string) (runner.GitSetupDone, error)) {
	if s.busy != "" {
		return
	}
	s.busy, s.err, s.info = label, "", ""
	s.urlOn = false
	s.url.Blur()
	ctx, cancel := context.WithCancel(context.Background())
	if network {
		s.cancel = cancel
	}
	root := s.root
	s.bg(func() func() {
		var done runner.GitSetupDone
		err := runner.GitExclusive(ctx, func() (err error) {
			done, err = work(ctx, root)
			return err
		})
		cancel()
		return func() {
			s.busy, s.cancel = "", nil
			s.m.status = "Git: " + label + " · done"
			var conflict *runner.GitConflictError
			switch {
			case errors.Is(err, context.Canceled):
				s.info = "Cancelled. The folder is as it was."
				s.m.status = "Git: " + label + " · cancelled"
			case errors.As(err, &conflict):
				s.err = err.Error() + "."
				s.confirm("These files are in the way", "They exist here and on the remote with different contents. "+
					"Move or rename them, or make them the same, then connect again.", conflict.Paths, "OK", func() {})
				s.m.status = "Git: " + label + " · failed"
			case err != nil:
				s.err = err.Error()
				s.m.status = "Git: " + label + " · failed"
			default:
				s.tab = gitChanges
				s.m.gitTreeChanged()
				switch {
				case network && done.Branch == "":
					s.info = "Connected. The remote is empty: commit, then push."
				case network:
					s.info = "Connected, on " + done.Branch + "."
				case done.Branch == "":
					s.info = "Repository created."
				default:
					s.info = "Repository created, with a first commit."
				}
				if done.Excluded {
					s.info += " .env was not ignored, so it was added to .git/info/exclude."
				}
			}
			s.refresh()
		}
	})
}

func (s *gitScreen) connect() {
	if !s.setupIdle() {
		return
	}
	url := strings.TrimSpace(s.url.Value())
	if err := runner.CheckGitURL(url); err != nil {
		s.err = strings.ToUpper(err.Error()[:1]) + err.Error()[1:] + "."
		return
	}
	s.setupRun("Connecting", true, func(ctx context.Context, dir string) (runner.GitSetupDone, error) {
		return runner.GitConnect(ctx, dir, url)
	})
}

// initRepo works out what initialising would do, and asks.
func (s *gitScreen) initRepo() {
	if !s.setupIdle() {
		return
	}
	root := s.root
	s.busy, s.err, s.info = "Looking at the folder", "", ""
	s.bg(func() func() {
		plan, err := runner.PlanGitInit(context.Background(), root)
		return func() {
			s.busy = ""
			if err != nil {
				s.err = err.Error()
				return
			}
			s.askInit(root, plan)
		}
	})
}

func (s *gitScreen) askInit(root string, plan runner.GitInitPlan) {
	ignore, commit := !plan.HasIgnore, plan.NoCommit == ""
	files := func() []string {
		if ignore {
			return plan.With
		}
		return plan.Without
	}
	a := &gitAsk{title: "Initialise a Git repository",
		message: func() string {
			text := "Branch main. The repository root will be:\n" + root
			if plan.HasIgnore {
				text += "\nThe .gitignore here is kept as it is."
			}
			switch {
			case plan.NoCommit != "":
				text += "\nNo first commit: " + plan.NoCommit
			case len(files()) == 0:
				text += "\nThere is nothing to commit yet."
			}
			return text
		},
		lines: func() []string {
			var out []string
			if plan.NoCommit == "" {
				out = slices.Clone(files())
			}
			if len(plan.LeftOut) > 0 {
				out = append(out, "Never committed by brugo: "+strings.Join(plan.LeftOut[:min(len(plan.LeftOut), 8)], ", "))
			}
			return out
		}}
	tick := func(v bool) string {
		if v {
			return "[x] "
		}
		return "[ ] "
	}
	if !plan.HasIgnore {
		a.choices = append(a.choices, gitAskButton{id: "ignore", key: "g",
			text: func() string { return tick(ignore) + "Add a .gitignore (.env, node_modules…) g" },
			do:   func() { ignore, a.top = !ignore, 0 }})
	}
	if plan.NoCommit == "" {
		a.choices = append(a.choices, gitAskButton{id: "first", key: "c",
			text: func() string {
				return tick(commit) + "Make a first commit of " + strconv.Itoa(len(files())) + " file(s) c"
			},
			do: func() { commit = !commit }})
	}
	a.buttons = []gitAskButton{{id: "ok", label: "Create repository ⏎", do: func() {
		add := ignore
		var first []string
		if commit && plan.NoCommit == "" {
			first = slices.Clone(files())
		}
		s.setupRun("Initialising", false, func(ctx context.Context, dir string) (runner.GitSetupDone, error) {
			return runner.GitInit(ctx, dir, add, first)
		})
	}}}
	s.ask = a
}

func (s *gitScreen) setupKey(msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	if s.urlOn {
		switch k {
		case "esc", "tab", "shift+tab":
			s.urlOn = false
			s.url.Blur()
		case "enter":
			s.connect()
		default:
			return s.update(msg)
		}
		return nil
	}
	switch k {
	case "i":
		s.initRepo()
	case "u", "tab", "enter":
		if s.setupIdle() {
			s.urlOn = true
			return s.url.Focus()
		}
	case "r", "f5":
		s.err, s.info = "", ""
		s.refresh()
	case "esc", "q":
		if s.cancel != nil {
			s.cancel()
		} else {
			s.m.closeScreen()
		}
	}
	return nil
}

func (s *gitScreen) setupClick(msg tea.MouseClickMsg) tea.Cmd {
	m := s.m
	switch {
	case m.in("gits:init", msg):
		s.initRepo()
	case m.in("gits:connect", msg):
		s.connect()
	case m.in("gits:url", msg):
		if s.setupIdle() {
			s.urlOn = true
			return s.url.Focus()
		}
	case m.in("gits:cancel", msg):
		if s.cancel != nil {
			s.cancel()
		}
	case m.in("gitb:close", msg):
		m.closeScreen()
	}
	return nil
}

func (s *gitScreen) setupView(w, h int) []string {
	m := s.m
	close := m.z.Mark("gitb:close", button.Render("Close Esc"))
	out := []string{" " + accent.Render("Set up Git") + "  " + close, ""}
	text := func(t string, n int) {
		for _, l := range wrapped(t, w-2, n) {
			out = append(out, " "+l)
		}
	}
	switch {
	case !s.probed:
		text("Reading the repository…", 1)
		return out
	case !s.installed:
		text("Git is not installed.", 1)
		return out
	}
	if s.probeErr != "" {
		text(s.probeErr, 6)
		return out
	}
	text("This collection is not in a Git repository. A new one will have this folder as its root:", 2)
	text(gitLine(s.root), 2)
	out = append(out, "", " "+muted.Render("NEW REPOSITORY"))
	text("Runs git init on branch main. You see what would be committed first.", 2)
	out = append(out, " "+m.z.Mark("gits:init", button.Render("Initialise repository… i")), "", " "+muted.Render("EXISTING REMOTE"))
	text("Adds the URL as origin and fetches it. No file here is overwritten or deleted: if one differs, nothing changes and you get the list.", 3)
	s.url.SetWidth(w - 20)
	out = append(out, " "+m.z.Mark("gits:url", pad(s.url.View(), w-16))+" "+m.z.Mark("gits:connect", button.Render("Connect ⏎")))
	out = append(out, " "+muted.Render(cut("u types the URL · git can't ask for a password here", w-2)))
	if s.busy != "" {
		l := " " + accent.Render(s.busy+"…")
		if s.cancel != nil {
			l += " " + m.z.Mark("gits:cancel", button.Render("Cancel Esc"))
		}
		out = append(out, l)
	}
	if s.err != "" {
		text(s.err, max(h-len(out), 2))
	} else if s.info != "" {
		text(s.info, 3)
	}
	return out
}
