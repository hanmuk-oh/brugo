package ui

// What the Git screen does: one operation at a time, off the UI goroutine, asking first
// whenever something would be lost or end up somewhere unexpected.

import (
	"context"
	"errors"
	"fmt"
	"image"
	"slices"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/collection"
	"github.com/hanmuk-oh/brugo/internal/gitdiff"
	"github.com/hanmuk-oh/brugo/internal/runner"
)

type gitOpts struct {
	tree    bool // rewrites files of the working tree: the collection is re-read after it
	ordered bool // reads what brugo writes: waits for saves in flight, as tree operations do
	network bool // talks to a remote: can be cancelled
}

// gitOp runs a changing operation. then, on the UI goroutine, gets the outcome and returns
// true if it has dealt with an error itself.
func (u *UI) gitOp(label string, o gitOpts, work func(context.Context, *runner.GitRepo) error, then func(error) bool) {
	g := &u.git
	if g.repo == nil {
		return
	}
	if g.busy != "" {
		u.summary = "Git is still busy: " + g.busy
		return
	}
	g.busy, g.err, g.notice, g.link = label, "", "", ""
	ctx, cancel := context.WithCancel(context.Background())
	if o.network {
		g.cancel = cancel
	}
	repo, gen := g.repo, g.gen
	g.jobs++
	run := func() {
		err := runner.GitExclusive(ctx, func() error { return work(ctx, repo) })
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
			if o.tree {
				u.gitTreeChanged()
			}
			if (then == nil || !then(err)) && err != nil {
				g.err = err.Error()
			}
			u.summary = "Git: " + label + " · done"
			if err != nil {
				u.summary = "Git: " + label + " · failed"
			}
			u.gitRefresh()
		})
	}
	if o.tree || o.ordered {
		u.inOrder(run)
	} else {
		go run()
	}
}

// gitTreeChanged re-reads the collection after git rewrote files under it.
func (u *UI) gitTreeChanged() {
	if u.col == nil {
		return
	}
	env, root := u.env(), u.col.Root
	if r, f, ok := collection.FindRoot(root); ok && r == root && f != u.col.Format {
		u.col = collection.Load(root, f) // the branch has it in the other format
	}
	u.reload()
	if u.envIdx = slices.Index(u.col.Envs, env); u.envIdx < 0 && env != "" {
		u.envIdx = defaultEnv(u.col.Envs)
	}
	u.engine.SetEnv(u.env())
	u.git.selected = u.selected
}

// gitConfirm asks before an action, listing exactly what it concerns.
func (u *UI) gitConfirm(title, message string, lines []string, ok string, danger bool, onOK func()) {
	u.confirm(title, message, ok, danger, onOK)
	u.modal.width = 560
	if len(lines) == 0 {
		return
	}
	list := &widget.List{List: layout.List{Axis: layout.Vertical}}
	u.modal.body = u.gitLines(list, func() []string { return lines })
}

func (u *UI) gitLines(list *widget.List, lines func() []string) layout.Widget {
	return func(gtx C) D {
		all := lines()
		return area(gtx, func(gtx C) D {
			gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
			gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(220))
			return material.List(u.th, list).Layout(gtx, len(all), func(gtx C, i int) D {
				return u.monoLabel(all[i], colFg)(gtx)
			})
		})
	}
}

// ---------------------------------------------------------------- index and commit

func gitPaths(files []runner.GitFile) []string {
	var out []string
	for _, f := range files {
		out = append(out, f.Path)
		if f.Orig != "" {
			out = append(out, f.Orig)
		}
	}
	return out
}

func (u *UI) gitStage(files []runner.GitFile) {
	var paths []string
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	u.gitOp("Staging", gitOpts{ordered: true}, func(ctx context.Context, r *runner.GitRepo) error {
		return r.Stage(ctx, paths)
	}, nil)
}

func (u *UI) gitUnstage(files []runner.GitFile) {
	u.gitOp("Unstaging", gitOpts{ordered: true}, func(ctx context.Context, r *runner.GitRepo) error {
		return r.Unstage(ctx, gitPaths(files))
	}, nil)
}

func (u *UI) gitDiscard(files []runner.GitFile) {
	var tracked, untracked, lines []string
	for _, f := range files {
		switch {
		case f.Conflict || strings.HasSuffix(f.Path, "/"): // a nested repository is not ours to delete
		case f.Untracked:
			untracked = append(untracked, f.Path)
			lines = append(lines, "delete   "+u.gitLineName(f.Path, u.git.names[gitSel{false, f.Path}])+"   (untracked: the whole file)")
		case f.Unstaged():
			tracked = append(tracked, f.Path)
			what := "revert   " + u.gitLineName(f.Path, u.git.names[gitSel{false, f.Path}])
			if f.Staged() {
				what += "   (back to the staged version)"
			}
			lines = append(lines, what)
		}
	}
	if len(lines) == 0 {
		return
	}
	title := "Discard changes"
	msg := "These uncommitted changes will be lost. This can't be undone."
	u.gitConfirm(title, msg, lines, "Discard", true, func() {
		u.gitOp("Discarding", gitOpts{tree: true}, func(ctx context.Context, r *runner.GitRepo) error {
			return r.Discard(ctx, tracked, untracked)
		}, nil)
	})
}

func (u *UI) gitCommit() { u.gitCommitChecked(false) }

func (u *UI) gitCommitChecked(onMainOK bool) {
	g := &u.git
	message := strings.TrimSpace(g.msg.Text())
	conflicts, staged, unstaged := u.gitFiles()
	switch {
	case g.busy != "":
		return
	case len(conflicts) > 0:
		g.err = "Resolve the conflicts and stage the files first."
		return
	case message == "":
		g.err = "Enter a commit message."
		return
	}
	stageFirst := []string{}
	if len(staged) == 0 && g.status.State != "merge" {
		for _, f := range unstaged {
			if u.gitInside(f) {
				stageFirst = append(stageFirst, f.Path)
			}
		}
		if len(stageFirst) == 0 {
			g.err = "Nothing is staged."
			return
		}
	}
	commit := func() {
		u.gitOp("Committing", gitOpts{tree: true}, func(ctx context.Context, r *runner.GitRepo) error {
			if err := r.Stage(ctx, stageFirst); err != nil {
				return err
			}
			return r.Commit(ctx, message)
		}, func(err error) bool {
			if err == nil {
				g.msg.SetText("")
				g.notice = "Committed."
			}
			return false
		})
	}
	ask := func() {
		if len(stageFirst) == 0 {
			commit()
			return
		}
		var lines []string
		for _, p := range stageFirst {
			lines = append(lines, u.gitRel(p))
		}
		u.gitConfirm("Nothing is staged", "Stage all changes of the collection and commit them?", lines, "Stage and commit", false, commit)
	}
	if !onMainOK && u.gitOnMain() && g.status.State == "" {
		u.gitMainWarning("Commit to "+g.status.Branch+"?", "It's usual to work on a branch and merge it through a pull request.",
			"Commit to "+g.status.Branch, ask)
		return
	}
	ask()
}

// gitMainWarning offers a new branch before doing something on main or master.
func (u *UI) gitMainWarning(title, message, ok string, anyway func()) {
	u.confirm(title, message, ok, false, anyway)
	var newBranch widget.Clickable
	m := u.modal
	m.width = 520
	m.body = func(gtx C) D {
		if newBranch.Clicked(gtx) {
			u.modal = nil
			u.gitNewBranch("")
		}
		gtx.Constraints.Min.X = 0
		return u.button(&newBranch, "Create a branch instead…", true, true)(gtx)
	}
}

// ---------------------------------------------------------------- remotes

func (u *UI) gitFetch() {
	u.gitOp("Fetching", gitOpts{network: true}, func(ctx context.Context, r *runner.GitRepo) error {
		return r.Fetch(ctx)
	}, func(err error) bool {
		if err == nil {
			u.git.notice = "Fetched."
		}
		return false
	})
}

// gitPull fetches, then fast-forwards: it never merges or rebases.
func (u *UI) gitPull() {
	g := &u.git
	switch {
	case g.status.Detached():
		g.err = "HEAD is detached: switch to a branch to pull."
		return
	case g.status.Upstream == "":
		g.err = "This branch has no upstream yet, so there is nothing to pull. Push sets one."
		return
	}
	u.gitOp("Pulling", gitOpts{network: true}, func(ctx context.Context, r *runner.GitRepo) error {
		return r.Fetch(ctx)
	}, func(err error) bool {
		if err != nil {
			return false
		}
		u.gitOp("Pulling", gitOpts{tree: true}, func(ctx context.Context, r *runner.GitRepo) error {
			return r.FastForward(ctx)
		}, func(err error) bool {
			switch {
			case err == nil:
				g.notice = "Up to date with " + g.status.Upstream + "."
			case strings.Contains(err.Error(), "fast-forward") || strings.Contains(err.Error(), "iverg"):
				g.err = "Your branch and " + g.status.Upstream + " have both moved. brugo only fast-forwards: merge or rebase in a terminal.\n" + err.Error()
				return true
			}
			return false
		})
		return true
	})
}

func (u *UI) gitPush() {
	g := &u.git
	if g.repo == nil || g.busy != "" {
		return
	}
	branch, repo := g.status.Branch, g.repo
	u.gitGo(func() func() {
		remote, target, _, err := repo.PushTarget(context.Background(), branch)
		return func() {
			if err != nil {
				g.err = err.Error()
				return
			}
			push := func() { u.gitDoPush(branch, nil) }
			if branch == "main" || branch == "master" {
				u.gitMainWarning("Push "+branch+"?", "This sends your commits straight to "+remote+"/"+target+".",
					"Push "+branch, push)
				return
			}
			push()
		}
	})
}

func (u *UI) gitDoPush(branch string, after func()) {
	u.gitOp("Pushing", gitOpts{network: true}, func(ctx context.Context, r *runner.GitRepo) error {
		return r.Push(ctx, branch)
	}, func(err error) bool {
		if err == nil {
			u.git.notice = "Pushed " + branch + "."
			if after != nil {
				after()
			}
		}
		return false
	})
}

// ---------------------------------------------------------------- pull requests

// gitBrowse opens a web page; tests replace it.
var gitBrowse = openBrowser

type gitPR struct {
	web        runner.GitWeb
	remote     string
	base, head string
	needPush   bool
	noCommits  bool
}

// gitPullRequest pushes if needed, then opens the pull request page.
func (u *UI) gitPullRequest() {
	g := &u.git
	if g.repo == nil || g.busy != "" {
		return
	}
	st, repo := g.status, g.repo
	if st.Branch == "" {
		g.err = "HEAD is detached: create a branch first."
		return
	}
	g.err, g.notice = "", "Preparing the pull request…"
	u.gitGo(func() func() {
		ctx := context.Background()
		pr, err := prepareGitPR(ctx, repo, st)
		return func() {
			g.notice = ""
			switch {
			case err != nil:
				g.err = err.Error()
			case pr.head == pr.base:
				u.gitMainWarning("You're on "+pr.base, "A pull request goes from another branch into "+pr.base+". Create one, commit there, then try again.",
					"OK", func() {})
			case pr.noCommits:
				g.err = "There is nothing on " + pr.head + " that " + pr.remote + "/" + pr.base + " doesn't have. Commit something first."
			case pr.needPush:
				u.confirm("Push first?", "\""+pr.head+"\" has to be on "+pr.remote+" before a pull request can be opened.", "Push and continue", false,
					func() { u.gitDoPush(pr.head, func() { u.gitOpenPR(pr) }) })
			default:
				u.gitOpenPR(pr)
			}
		}
	})
}

func prepareGitPR(ctx context.Context, repo *runner.GitRepo, st runner.GitStatus) (gitPR, error) {
	pr := gitPR{head: st.Branch}
	var err error
	if pr.remote, err = repo.Remote(ctx, st.Branch); err != nil {
		return pr, err
	}
	url := ""
	for _, r := range st.Remotes {
		if r.Name == pr.remote {
			url = r.URL
		}
	}
	web, ok := runner.ParseRemote(url)
	if !ok {
		return pr, errors.New("the remote " + pr.remote + " (" + url + ") has no web address to open a pull request at")
	}
	pr.web, pr.base = web, repo.DefaultBranch(ctx, pr.remote)
	if n, err := repo.Ahead(ctx, pr.remote, pr.base); err == nil && n == 0 {
		pr.noCommits = true
	}
	pr.needPush = st.Upstream != pr.remote+"/"+st.Branch || st.UpstreamGone || st.Ahead > 0
	return pr, nil
}

// gitOpenPR sends the browser to the host's page for a new pull request.
func (u *UI) gitOpenPR(pr gitPR) {
	g := &u.git
	link := pr.web.CompareURL(pr.base, pr.head)
	if link == "" {
		g.err = "brugo doesn't know " + pr.web.Host + "'s pull request page. Open it on the web yourself."
		return
	}
	g.link, g.notice = link, "Finish the pull request in your browser: "+link
	if err := gitBrowse(link); err != nil {
		g.notice = "Couldn't open a browser. The pull request page is " + link
	}
}

// ---------------------------------------------------------------- branches and history

// gitNewBranch asks for a name and creates the branch at from ("" = HEAD).
func (u *UI) gitNewBranch(from string) {
	title := "New branch"
	if from != "" {
		title = "New branch at " + from[:min(len(from), 8)]
	}
	u.prompt(title, "", "Create and switch", func(name string) {
		u.gitOp("Creating "+name, gitOpts{tree: true}, func(ctx context.Context, r *runner.GitRepo) error {
			return r.CreateBranch(ctx, name, from)
		}, func(err error) bool {
			if err == nil {
				u.git.notice = "You're now on " + name + ". Push publishes it."
			}
			return false
		})
	})
	u.modal.hint = "feature/short-name"
	if from == "" {
		u.modal.message = "Uncommitted changes come with you."
	}
}

// gitCheckout switches branches or detaches, offering to stash when local changes are in the way.
func (u *UI) gitCheckout(what string, run func(context.Context, *runner.GitRepo) error) {
	u.gitOp("Switching to "+what, gitOpts{tree: true}, run, func(err error) bool {
		if !runner.InTheWay(err) {
			if err == nil {
				u.git.notice = "Switched to " + what + "."
			}
			return false
		}
		u.gitConfirm("Local changes are in the way", "Stash them (untracked files too) and switch? They stay in Stashes until you pop them.",
			gitdiff.TextLines(err.Error()), "Stash and switch", false, func() {
				u.gitOp("Switching to "+what, gitOpts{tree: true}, func(ctx context.Context, r *runner.GitRepo) error {
					if err := r.StashPush(ctx, "brugo: before switching to "+what); err != nil {
						return err
					}
					if err := run(ctx, r); err != nil {
						return fmt.Errorf("%w\nYour changes are in the stash.", err)
					}
					return nil
				}, func(err error) bool {
					if err == nil {
						u.git.notice = "Switched to " + what + ". Your changes are in Stashes."
					}
					return false
				})
			})
		return true
	})
}

func (u *UI) gitSwitch(b runner.GitBranch) {
	u.gitCheckout(b.Name, func(ctx context.Context, r *runner.GitRepo) error {
		if b.Remote {
			return r.SwitchRemote(ctx, b.Name)
		}
		return r.Switch(ctx, b.Name)
	})
}

func (u *UI) gitCheckoutCommit(c runner.GitCommit) {
	u.confirm("Check out "+c.Short+"?", "HEAD will be detached: you'll be looking at this commit, on no branch. "+
		"Switch back to a branch when done; create a branch first if you want to commit here.", "Check out", false,
		func() {
			u.gitCheckout(c.Short, func(ctx context.Context, r *runner.GitRepo) error { return r.Detach(ctx, c.ID) })
		})
}

func (u *UI) gitDeleteBranch(name string) {
	g := &u.git
	repo := g.repo
	u.gitGo(func() func() {
		lost, err := repo.LostWithBranch(context.Background(), name)
		return func() {
			if err != nil {
				g.err = err.Error()
				return
			}
			msg := "Its commits are all reachable from elsewhere, so nothing is lost."
			if len(lost) > 0 {
				msg = fmt.Sprintf("%d commit(s) exist only on this branch and will be lost:", len(lost))
			}
			u.gitConfirm("Delete branch "+name+"?", msg, lost, "Delete branch", true, func() {
				u.gitOp("Deleting "+name, gitOpts{}, func(ctx context.Context, r *runner.GitRepo) error {
					return r.DeleteBranch(ctx, name)
				}, nil)
			})
		}
	})
}

var resetModes = []string{"soft", "mixed", "hard"}

// gitReset shows what each kind of reset would lose before doing one.
func (u *UI) gitReset(c runner.GitCommit) {
	g := &u.git
	repo, branch := g.repo, g.status.Branch
	u.gitGo(func() func() {
		loss, err := repo.WouldReset(context.Background(), c.ID, branch)
		return func() {
			if err != nil {
				g.err = err.Error()
				return
			}
			u.gitResetDialog(c, branch, loss)
		}
	})
}

func resetSummary(mode, branch string, loss runner.ResetLoss, rel func(string) string) []string {
	var out []string
	head := func(s string) { out = append(out, s) }
	if len(loss.Leaving) == 0 {
		head("No commits leave " + branch + ".")
	} else {
		head(fmt.Sprintf("Commits leaving %s (%d):", branch, len(loss.Leaving)))
		for _, l := range loss.Leaving {
			if slices.Contains(loss.Orphaned, l) {
				l += "   ← only here"
			}
			head("  " + l)
		}
	}
	switch {
	case mode != "hard":
		head("No file on disk is changed.")
	case len(loss.Overwritten) == 0:
		head("No uncommitted changes to lose.")
	default:
		head(fmt.Sprintf("Uncommitted work lost for good (%d files):", len(loss.Overwritten)))
		for _, p := range loss.Overwritten {
			head("  " + rel(p))
		}
	}
	return out
}

func (u *UI) gitResetDialog(c runner.GitCommit, branch string, loss runner.ResetLoss) {
	name := branch
	if name == "" {
		name = "HEAD"
	}
	explain := map[string]string{
		"soft":  "Keeps your files. What the commits changed ends up staged, ready to commit again.",
		"mixed": "Keeps your files. Nothing is left staged.",
		"hard":  "Makes the files match the commit. Uncommitted changes are destroyed.",
	}
	mode := 1
	var tabs [3]widget.Clickable
	list := &widget.List{List: layout.List{Axis: layout.Vertical}}
	m := &modal{title: "Reset " + name + " to " + c.Short, message: c.Subject, width: 600}
	m.body = func(gtx C) D {
		for i := range tabs {
			if tabs[i].Clicked(gtx) {
				mode, list.Position = i, layout.Position{}
			}
		}
		k := resetModes[mode]
		m.ok, m.danger = "Reset --"+k, k == "hard"
		col := colMuted
		if k == "hard" {
			col = colFail
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Flex{}.Layout(gtx,
					layout.Rigid(u.tabButton(&tabs[0], "Soft", mode == 0)),
					layout.Rigid(u.tabButton(&tabs[1], "Mixed", mode == 1)),
					layout.Rigid(u.tabButton(&tabs[2], "Hard", mode == 2)),
				)
			}),
			layout.Rigid(vgap(8)),
			layout.Rigid(u.para(fsBody, explain[k], col, font.Font{})),
			layout.Rigid(vgap(8)),
			layout.Rigid(u.gitLines(list, func() []string { return resetSummary(k, name, loss, u.gitRel) })),
		)
	}
	m.ok = "Reset --mixed"
	m.onOK = func(string) {
		k, id := resetModes[mode], c.ID
		u.gitOp("Reset --"+k, gitOpts{tree: true}, func(ctx context.Context, r *runner.GitRepo) error {
			return r.Reset(ctx, k, id)
		}, func(err error) bool {
			if err == nil {
				u.git.notice = name + " is now at " + c.Short + "."
			}
			return false
		})
	}
	u.modal = m
}

func (u *UI) gitRevert(c runner.GitCommit) {
	msg := "Makes a new commit that undoes this one. Nothing is removed from history."
	if len(c.Parents) > 1 {
		msg += " It is a merge: what the merged branch brought in is undone."
	}
	ok := "Revert"
	if u.gitOnMain() {
		msg += " The new commit goes straight onto " + u.git.status.Branch + "."
	}
	u.confirm("Revert "+c.Short+"?", msg, ok, false, func() {
		u.gitOp("Reverting "+c.Short, gitOpts{tree: true}, func(ctx context.Context, r *runner.GitRepo) error {
			return r.Revert(ctx, c)
		}, func(err error) bool {
			if err == nil {
				u.git.notice = "Reverted " + c.Short + "."
			}
			return false
		})
	})
}

func (u *UI) gitAbort() {
	state := u.git.status.State
	u.confirm("Abort the "+state+"?", "The repository goes back to how it was before it. Conflict resolutions made so far are lost.",
		"Abort "+state, true, func() {
			u.gitOp("Aborting the "+state, gitOpts{tree: true}, func(ctx context.Context, r *runner.GitRepo) error {
				return r.Abort(ctx, state)
			}, nil)
		})
}

// ---------------------------------------------------------------- stash

func (u *UI) gitStash() {
	g := &u.git
	if len(g.status.Files) == 0 {
		g.err = "There is nothing to stash."
		return
	}
	var lines []string
	for _, f := range g.status.Files {
		l := u.gitLineName(f.Path, g.names[gitSel{f.Staged(), f.Path}])
		if !u.gitInside(f) {
			l += "   (outside the collection)"
		}
		lines = append(lines, l)
	}
	name := g.status.Branch
	if name == "" {
		name = "detached HEAD"
	}
	ed := &widget.Editor{SingleLine: true, Submit: true}
	ed.SetText("WIP on " + name)
	ed.SetCaret(ed.Len(), 0)
	m := &modal{title: "Stash changes", message: "Puts these aside, untracked files included, and leaves a clean working tree.", ok: "Stash", width: 560, field: ed}
	list := &widget.List{List: layout.List{Axis: layout.Vertical}}
	m.body = u.gitLines(list, func() []string { return lines })
	m.onOK = func(message string) {
		u.gitOp("Stashing", gitOpts{tree: true}, func(ctx context.Context, r *runner.GitRepo) error {
			return r.StashPush(ctx, message)
		}, func(err error) bool {
			if err == nil {
				g.notice = "Stashed. Pop brings it back from the Stashes tab."
			}
			return false
		})
	}
	u.modal = m
}

func (u *UI) gitPop(s runner.GitStash) {
	u.gitOp("Popping the stash", gitOpts{tree: true}, func(ctx context.Context, r *runner.GitRepo) error {
		return r.StashPop(ctx, s)
	}, func(err error) bool {
		if err == nil {
			u.git.notice = "Stash applied."
		}
		return false
	})
}

func (u *UI) gitDrop(s runner.GitStash, files []runner.GitChange) {
	var lines []string
	for _, f := range files {
		var name gitName
		if rev := u.git.rev; rev != nil && rev.id == s.ID {
			name = rev.names[f.Path]
		}
		lines = append(lines, u.gitLineName(f.Path, name))
	}
	u.gitConfirm("Drop this stash?", "\""+s.Message+"\" and its changes to these files will be deleted:", lines, "Drop", true, func() {
		u.gitOp("Dropping the stash", gitOpts{}, func(ctx context.Context, r *runner.GitRepo) error {
			return r.StashDrop(ctx, s)
		}, nil)
	})
}

// ---------------------------------------------------------------- palette

// gitCommands are the palette's entries: none without git.
func (u *UI) gitCommands(add func(title, keys string, do func(C))) {
	u.gitSync()
	if u.col == nil || !u.git.probed || u.git.missing {
		return
	}
	if u.git.repo == nil {
		add("Git: Set Up Repository…", "", func(C) { u.openGit(gitChanges) })
		return
	}
	open := func(t gitTab, then func()) func(C) {
		return func(C) {
			u.openGit(t)
			if then != nil {
				then()
			}
		}
	}
	add("Git: Show Changes", "", open(gitChanges, nil))
	add("Git: History", "", open(gitHistory, nil))
	add("Git: Branches", "", open(gitBranches, nil))
	add("Git: Stashes", "", open(gitStashes, nil))
	add("Git: New Branch…", "", open(gitBranches, func() { u.gitNewBranch("") }))
	add("Git: Stash Changes…", "", open(gitChanges, u.gitStash))
	add("Git: Fetch", "", open(gitChanges, u.gitFetch))
	add("Git: Pull (fast-forward)", "", open(gitChanges, u.gitPull))
	add("Git: Push", "", open(gitChanges, u.gitPush))
	add("Git: Create Pull Request", "", open(gitChanges, u.gitPullRequest))
}
