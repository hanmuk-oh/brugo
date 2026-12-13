package ui

// The Git screen of a collection that is in no repository: start one, or connect it to a remote.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

type gitSetup struct {
	url                 widget.Editor
	initBtn, connectBtn widget.Clickable
}

// gitSetupRun runs one setup step off the UI goroutine. A network one can be cancelled.
func (u *UI) gitSetupRun(label string, network bool, work func(context.Context, string) (runner.GitSetupDone, error)) {
	g := &u.git
	if g.busy != "" {
		return
	}
	g.busy, g.err, g.notice, g.link = label, "", "", ""
	ctx, cancel := context.WithCancel(context.Background())
	if network {
		g.cancel = cancel
	}
	root, gen := g.root, g.gen
	g.jobs++
	u.inOrder(func() {
		var done runner.GitSetupDone
		err := runner.GitExclusive(ctx, func() (err error) {
			done, err = work(ctx, root)
			return err
		})
		cancel()
		u.post(func() {
			g.jobs--
			if gen != g.gen { // another collection meanwhile; still say what happened
				if err != nil {
					u.summary = "Git: " + err.Error()
				}
				return
			}
			g.busy, g.cancel = "", nil
			u.summary = "Git: " + label + " · done"
			var conflict *runner.GitConflictError
			switch {
			case errors.Is(err, context.Canceled):
				g.notice = "Cancelled. The folder is as it was."
				u.summary = "Git: " + label + " · cancelled"
			case errors.As(err, &conflict):
				g.err = err.Error() + "."
				u.gitConfirm("These files are in the way", "They exist here and on the remote with different contents. "+
					"Move or rename them, or make them the same, then connect again.", conflict.Paths, "", false, nil)
				u.summary = "Git: " + label + " · failed"
			case err != nil:
				g.err = err.Error()
				u.summary = "Git: " + label + " · failed"
			default:
				g.tab = gitChanges
				u.gitTreeChanged()
				switch {
				case network && done.Branch == "":
					g.notice = "Connected. The remote is empty: commit, then push."
				case network:
					g.notice = "Connected, on " + done.Branch + "."
				case done.Branch == "":
					g.notice = "Repository created."
				default:
					g.notice = "Repository created, with a first commit."
				}
				if done.Excluded {
					g.notice += " .env was not ignored, so it was added to .git/info/exclude."
				}
			}
			u.gitRefresh()
		})
	})
}

func (u *UI) gitConnect() {
	g := &u.git
	url := strings.TrimSpace(g.setup.url.Text())
	if err := runner.CheckGitURL(url); err != nil {
		g.err = strings.ToUpper(err.Error()[:1]) + err.Error()[1:] + "."
		return
	}
	u.gitSetupRun("Connecting", true, func(ctx context.Context, dir string) (runner.GitSetupDone, error) {
		return runner.GitConnect(ctx, dir, url)
	})
}

// gitInitDialog works out what initialising would do, and asks.
func (u *UI) gitInitDialog() {
	g := &u.git
	if g.busy != "" {
		return
	}
	root := g.root
	g.busy, g.err, g.notice = "Looking at the folder", "", ""
	u.gitGo(func() func() {
		plan, err := runner.PlanGitInit(context.Background(), root)
		return func() {
			g.busy = ""
			if err != nil {
				g.err = err.Error()
				return
			}
			u.gitInitModal(root, plan)
		}
	})
}

func (u *UI) gitInitModal(root string, plan runner.GitInitPlan) {
	var ignore, commit widget.Bool
	ignore.Value = !plan.HasIgnore
	commit.Value = plan.NoCommit == ""
	list := &widget.List{List: layout.List{Axis: layout.Vertical}}
	files := func() []string {
		if ignore.Value {
			return plan.With
		}
		return plan.Without
	}
	m := &modal{title: "Initialise a Git repository", message: "Branch main. The repository root will be:\n" + root,
		ok: "Create repository", width: 600}
	note := func(text string) layout.FlexChild {
		return layout.Rigid(func(gtx C) D {
			return layout.Inset{Bottom: 6}.Layout(gtx, u.para(fsBody, text, colMuted, font.Font{}))
		})
	}
	m.body = func(gtx C) D {
		if ignore.Update(gtx) {
			list.Position = layout.Position{}
		}
		commit.Update(gtx)
		n := len(files())
		var items []layout.FlexChild
		if plan.HasIgnore {
			items = append(items, note("The .gitignore here is kept as it is."))
		} else {
			items = append(items, layout.Rigid(u.check(&ignore, "Add a .gitignore (.env files, node_modules, .DS_Store, Thumbs.db)")))
		}
		switch {
		case plan.NoCommit != "":
			items = append(items, note("No first commit: "+plan.NoCommit))
		case n == 0:
			items = append(items, note("There is nothing to commit yet."))
		default:
			items = append(items, layout.Rigid(u.check(&commit, fmt.Sprintf("Make a first commit of these %d file(s)", n))),
				layout.Rigid(vgap(4)),
				layout.Rigid(u.gitLines(list, files)))
		}
		if len(plan.LeftOut) > 0 {
			items = append(items, layout.Rigid(vgap(6)), note("Never committed by brugo: "+strings.Join(plan.LeftOut[:min(len(plan.LeftOut), 8)], ", ")))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, items...)
	}
	m.onOK = func(string) {
		add, first := ignore.Value, []string(nil)
		if commit.Value && plan.NoCommit == "" {
			first = slices.Clone(files())
		}
		u.gitSetupRun("Initialising", false, func(ctx context.Context, dir string) (runner.GitSetupDone, error) {
			return runner.GitInit(ctx, dir, add, first)
		})
	}
	u.modal = m
}

func (u *UI) gitSetupScreen(gtx C) D {
	g := &u.git
	s := &g.setup
	// A repository git refuses to read is still there: nothing to set up.
	idle := g.busy == "" && g.probeErr == ""
	for {
		ev, ok := s.url.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok && idle {
			u.gitConnect()
		}
	}
	if s.initBtn.Clicked(gtx) && idle {
		u.gitInitDialog()
	}
	if s.connectBtn.Clicked(gtx) && idle {
		u.gitConnect()
	}
	text := func(size unit.Sp, t string) layout.Widget {
		return func(gtx C) D {
			l := material.Label(u.th, size, t)
			l.Color = colMuted
			return l.Layout(gtx)
		}
	}
	left := func(w layout.Widget) layout.Widget {
		return func(gtx C) D {
			gtx.Constraints.Min.X = 0
			return w(gtx)
		}
	}
	return layout.Inset{Left: 16, Right: 16, Top: 10, Bottom: 8}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(icon(18, gitIcon(colAccent))),
					layout.Rigid(gap(8)),
					layout.Flexed(1, u.label(fsTitle, "Set up Git", colFg, boldFont)),
					layout.Rigid(u.button(&g.closeBtn, "Close", false, true)),
				)
			}),
			layout.Rigid(u.gitBanners),
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(640))
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(vgap(16)),
					layout.Rigid(u.para(fsBody, "This collection is not in a Git repository. A new one will have this folder as its root:", colFg, font.Font{})),
					layout.Rigid(vgap(6)),
					layout.Rigid(u.monoLabel(g.root, colCyan)),
					layout.Rigid(vgap(22)),
					layout.Rigid(u.label(fsCaption, "NEW REPOSITORY", colMuted, boldFont)),
					layout.Rigid(vgap(6)),
					layout.Rigid(text(13, "Runs git init on branch main. You see what would be committed before anything happens.")),
					layout.Rigid(vgap(8)),
					layout.Rigid(left(u.button(&s.initBtn, "Initialise repository…", true, idle))),
					layout.Rigid(vgap(22)),
					layout.Rigid(u.label(fsCaption, "EXISTING REMOTE", colMuted, boldFont)),
					layout.Rigid(vgap(6)),
					layout.Rigid(text(13, "Adds the URL as origin and fetches it. Its files are checked out into this folder without "+
						"overwriting or deleting any: if one differs, nothing changes and you get the list. An empty remote is just kept.")),
					layout.Rigid(vgap(8)),
					layout.Rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx C) D { return u.input(gtx, &s.url, "https://… or git@host:team/repo.git") }),
							layout.Rigid(gap(8)),
							layout.Rigid(u.button(&s.connectBtn, "Connect", false, idle)),
						)
					}),
					layout.Rigid(vgap(6)),
					layout.Rigid(text(12, "git can't ask for a password here: use an SSH key or a credential helper.")),
				)
			}),
		)
	})
}
