package tui

// What the Git screen does: one operation at a time, off the UI goroutine, asking first
// whenever something would be lost or end up somewhere unexpected. Mirrors ui/git_actions.go.

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/hanmuk-oh/brugo/internal/collection"
	"github.com/hanmuk-oh/brugo/internal/gitdiff"
	"github.com/hanmuk-oh/brugo/internal/runner"
)

type gitOpts struct {
	tree    bool // rewrites files of the working tree: the collection is re-read after it
	network bool // talks to a remote: can be cancelled
}

// op runs a changing operation. then, on the UI goroutine, gets the outcome and returns true if
// it has dealt with an error itself.
func (s *gitScreen) op(label string, o gitOpts, work func(context.Context, *runner.GitRepo) error, then func(error) bool) {
	if s.repo == nil {
		return
	}
	if s.busy != "" {
		s.err = "Git is still busy: " + s.busy
		return
	}
	s.busy, s.err, s.info = label, "", ""
	ctx, cancel := context.WithCancel(context.Background())
	if o.network {
		s.cancel = cancel
	}
	repo := s.repo
	s.bg(func() func() {
		err := runner.GitExclusive(ctx, func() error { return work(ctx, repo) })
		cancel()
		return func() {
			s.busy, s.cancel = "", nil
			if o.tree {
				s.m.gitTreeChanged()
			}
			if (then == nil || !then(err)) && err != nil {
				s.err = err.Error()
			}
			s.m.status = "Git: " + label + " · done"
			if err != nil {
				s.m.status = "Git: " + gitLine(label+" · failed: "+err.Error())
			}
			s.refresh()
		}
	})
}

// gitTreeChanged re-reads the collection after git rewrote files under it.
func (m *Model) gitTreeChanged() {
	env, root := m.env(), m.col.Root
	if r, f, ok := collection.FindRoot(root); ok && r == root && f != m.col.Format {
		m.col = collection.Load(root, f) // the branch has it in the other format
	}
	m.reloadAll()
	if i := slices.Index(m.col.Envs, env); i >= 0 {
		m.envIdx = i
	} else if env != "" && len(m.col.Envs) > 0 {
		m.envIdx = 0
	}
	m.eng.SetEnv(m.env())
}

// look runs work off the UI goroutine to find out what an action concerns, then asks.
func (s *gitScreen) look(work func(context.Context, *runner.GitRepo) (func(), error)) {
	repo := s.repo
	if repo == nil || s.busy != "" {
		return
	}
	s.bg(func() func() {
		then, err := work(context.Background(), repo)
		return func() {
			if err != nil {
				s.err = err.Error()
				return
			}
			then()
		}
	})
}

// actions are the buttons of the screen as it is now.
func (s *gitScreen) actions() []gitAct {
	var out []gitAct
	bar := 1
	add := func(id, label string, on bool, do func(), keys ...string) {
		out = append(out, gitAct{id: id, label: label, keys: keys, on: on, bar: bar, do: func() tea.Cmd { do(); return nil }})
	}
	idle := s.busy == ""
	st := &s.st
	remote := len(st.Remotes) > 0
	pull, push := "Pull p", "Push P"
	if st.Behind > 0 {
		pull = fmt.Sprintf("Pull ↓%d p", st.Behind)
	}
	if st.Ahead > 0 {
		push = fmt.Sprintf("Push ↑%d P", st.Ahead)
	}
	add("fetch", "Fetch f", idle && remote, s.fetch, "f")
	add("pull", pull, idle, s.pull, "p")
	add("push", push, idle, s.push, "P")
	add("stash", "Stash… S", idle && len(st.Files) > 0, s.stash, "S")
	out = append(out, s.prActions(idle && remote && st.Branch != "" && st.Head != "")...)
	if st.State != "" {
		add("abort", "Abort "+st.State+" A", idle, s.abort, "A")
	}
	if st.Detached() || s.onMain() {
		add("branchhere", "New branch… n", idle, func() { s.newBranch("") }, "n")
	}
	if s.cancel != nil {
		add("cancel", "Cancel Esc", true, func() { s.cancel() }, "esc")
	}
	if s.err != "" || s.info != "" {
		add("dismiss", "Dismiss x", true, func() { s.err, s.info, s.link = "", "", "" }, "x")
	}
	switch {
	case s.cancel != nil:
	case s.zoom:
		add("back", "Back Esc", true, func() { s.zoom = false }, "esc")
	case s.inRev:
		add("back", "Back Esc", true, s.leaveRev, "esc", "backspace")
	}
	label := "Close Esc"
	if s.cancel != nil || s.zoom || s.inRev {
		label = "Close q"
	}
	add("close", label, true, s.m.closeScreen, "esc", "q")

	bar = 0
	add("refresh", "Refresh r", true, func() { s.err, s.info = "", ""; s.refresh() }, "r", "f5")
	add("tab", "", true, func() { s.setTab((s.tab + 1) % 4) }, "tab")
	add("backtab", "", true, func() { s.setTab((s.tab + 3) % 4) }, "shift+tab")
	for i, k := range []string{"1", "2", "3", "4"} {
		add("tab"+k, "", true, func() { s.setTab(i) }, k, "alt+"+k)
	}

	bar = 2
	diffShown := s.tab == gitChanges || s.inRev
	switch s.tab {
	case gitChanges:
		conflicts, staged, unstaged := s.changedFiles()
		r, ok := s.at()
		ok = ok && r.file != nil
		var f runner.GitFile
		if ok {
			f = *r.file
		}
		if ok && f.Conflict {
			add("stage", "Mark resolved s", idle, func() { s.stage([]runner.GitFile{f}) }, "s", "space")
		} else if ok && r.staged {
			add("unstage", "Unstage u", idle, func() { s.unstage([]runner.GitFile{f}) }, "u", "space")
		} else if ok {
			add("stage", "Stage s", idle, func() { s.stage([]runner.GitFile{f}) }, "s", "space")
			add("discard", "Discard d", idle, func() { s.discard([]runner.GitFile{f}) }, "d", "delete")
		}
		// "All" means the collection's files when there are others besides.
		ours := func(files []runner.GitFile) []runner.GitFile {
			if in := slices.DeleteFunc(slices.Clone(files), func(f runner.GitFile) bool { return !s.inside(f) }); len(in) > 0 {
				return in
			}
			return files
		}
		if len(unstaged) > 0 {
			add("stageall", "Stage all a", idle, func() { s.stage(ours(unstaged)) }, "a")
		}
		if len(staged) > 0 {
			add("unstageall", "Unstage all U", idle, func() { s.unstage(staged) }, "U")
		}
		if len(unstaged) > 0 {
			add("discardall", "Discard all D", idle, func() { s.discard(ours(unstaged)) }, "D")
		}
		outside := slices.DeleteFunc(slices.Clone(unstaged), s.inside)
		if len(outside) > 0 && len(outside) < len(unstaged) {
			add("stageoutside", "Stage outside O", idle, func() { s.stage(outside) }, "O")
		}
		if ok {
			add("open", "Open o", true, func() { s.openRequest(f.Path) }, "o")
		}
		add("commit", "Commit ^S", idle && (len(conflicts)+len(staged)+len(unstaged) > 0 || st.State == "merge"), func() { s.commit(false) }, "ctrl+s")
		out = append(out, gitAct{id: "message", keys: []string{"c"}, on: true, do: func() tea.Cmd { s.typing = true; return s.msg.Focus() }})
	case gitHistory:
		add("files", "Files ⏎", !s.inRev && s.rev != nil && len(s.rev.files) > 0, s.openRev, "enter")
		if s.rev != nil {
			c := s.rev.commit
			add("checkout", "Check out c", idle, func() { s.checkoutCommit(c) }, "c")
			add("branch", "Branch here b", idle, func() { s.newBranch(c.ID) }, "b")
			add("reset", "Reset… R", idle, func() { s.reset(c) }, "R")
			add("revert", "Revert v", idle, func() { s.revert(c) }, "v")
		}
		label := "All branches: off a"
		if s.logAll {
			label = "All branches: on a"
		}
		add("all", label, true, func() { s.logAll = !s.logAll; s.loadTab() }, "a")
	case gitBranches:
		if r, ok := s.at(); ok && r.branch != nil && !r.branch.Current {
			b := *r.branch
			label := "Switch ⏎"
			if b.Remote {
				label = "Check out ⏎"
			}
			add("switch", label, idle, func() { s.switchTo(b) }, "enter", "s")
			if !b.Remote {
				add("delete", "Delete d", idle, func() { s.deleteBranch(b.Name) }, "d", "delete")
			}
		}
		if !st.Detached() && !s.onMain() {
			add("new", "New branch… n", idle, func() { s.newBranch("") }, "n")
		}
	case gitStashes:
		add("files", "Files ⏎", !s.inRev && s.rev != nil && len(s.rev.files) > 0, s.openRev, "enter")
		if s.rev != nil && s.rev.stash != nil {
			rev := s.rev
			add("pop", "Pop o", idle, func() { s.pop(*rev.stash) }, "o")
			add("drop", "Drop… d", idle && rev.loaded, func() { s.drop(*rev.stash, rev.files) }, "d", "delete")
		}
	}
	if diffShown {
		label := "Full diff z"
		if s.zoom {
			label = "Show list z"
		}
		add("zoom", label, true, func() { s.zoom = !s.zoom }, "z")
		if s.diff.fields != nil {
			label := "Text t"
			if s.diff.raw {
				label = "Fields t"
			}
			add("fields", label, true, func() { s.diff.raw, s.diff.top = !s.diff.raw, 0 }, "t")
		}
	}
	return out
}

// openRequest leaves for the editor with the request a changed file holds.
func (s *gitScreen) openRequest(path string) {
	rel := strings.TrimPrefix(path, s.repo.Prefix)
	n := s.m.node(rel)
	if !s.repo.InCollection(path) || n == nil || n.IsDir {
		s.err = "That file isn't a request of the collection."
		return
	}
	s.m.closeScreen()
	if s.m.screen == nil {
		s.m.reveal(rel)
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

func (s *gitScreen) stage(files []runner.GitFile) {
	var paths []string
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	s.op("Staging", gitOpts{}, func(ctx context.Context, r *runner.GitRepo) error { return r.Stage(ctx, paths) }, nil)
}

func (s *gitScreen) unstage(files []runner.GitFile) {
	s.op("Unstaging", gitOpts{}, func(ctx context.Context, r *runner.GitRepo) error { return r.Unstage(ctx, gitPaths(files)) }, nil)
}

func (s *gitScreen) discard(files []runner.GitFile) {
	var tracked, untracked, lines []string
	for _, f := range files {
		switch {
		case f.Conflict || strings.HasSuffix(f.Path, "/"): // a nested repository is not ours to delete
		case f.Untracked:
			untracked = append(untracked, f.Path)
			lines = append(lines, "delete   "+s.lineName(f.Path, false)+"   (untracked: the whole file)")
		case f.Unstaged():
			tracked = append(tracked, f.Path)
			what := "revert   " + s.lineName(f.Path, false)
			if f.Staged() {
				what += "   (back to the staged version)"
			}
			lines = append(lines, what)
		}
	}
	if len(lines) == 0 {
		return
	}
	s.confirm("Discard changes", "These uncommitted changes will be lost. This can't be undone.", lines, "Discard", func() {
		s.op("Discarding", gitOpts{tree: true}, func(ctx context.Context, r *runner.GitRepo) error {
			return r.Discard(ctx, tracked, untracked)
		}, nil)
	})
}

func (s *gitScreen) commit(onMainOK bool) {
	message := strings.TrimSpace(s.msg.Value())
	conflicts, staged, unstaged := s.changedFiles()
	switch {
	case s.busy != "":
		return
	case len(conflicts) > 0:
		s.err = "Resolve the conflicts and stage the files first."
		return
	case message == "":
		s.err = "Enter a commit message."
		return
	}
	var stageFirst []string
	if len(staged) == 0 && s.st.State != "merge" {
		for _, f := range unstaged {
			if s.inside(f) {
				stageFirst = append(stageFirst, f.Path)
			}
		}
		if len(stageFirst) == 0 {
			s.err = "Nothing is staged."
			return
		}
	}
	commit := func() {
		s.op("Committing", gitOpts{tree: true}, func(ctx context.Context, r *runner.GitRepo) error {
			if err := r.Stage(ctx, stageFirst); err != nil {
				return err
			}
			return r.Commit(ctx, message)
		}, func(err error) bool {
			if err == nil {
				s.msg.SetValue("")
				s.typing = false
				s.msg.Blur()
				s.info = "Committed."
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
			lines = append(lines, s.rel(p))
		}
		s.confirm("Nothing is staged", "Stage all changes of the collection and commit them?", lines, "Stage and commit", commit)
	}
	if !onMainOK && s.onMain() && s.st.State == "" {
		s.mainWarning("Commit to "+s.st.Branch+"?", "It's usual to work on a branch and merge it through a pull request.",
			"Commit to "+s.st.Branch, ask)
		return
	}
	ask()
}

// mainWarning offers a new branch before doing something on main or master.
func (s *gitScreen) mainWarning(title, message, ok string, anyway func()) {
	s.confirm(title, message, nil, ok, anyway)
	s.ask.buttons = append(s.ask.buttons, gitAskButton{id: "instead", label: "Create a branch instead…", key: "b", do: func() { s.newBranch("") }})
}

// ---------------------------------------------------------------- remotes

func (s *gitScreen) fetch() {
	s.op("Fetching", gitOpts{network: true}, func(ctx context.Context, r *runner.GitRepo) error { return r.Fetch(ctx) },
		func(err error) bool {
			if err == nil {
				s.info = "Fetched."
			}
			return false
		})
}

// pull fetches, then fast-forwards: it never merges or rebases.
func (s *gitScreen) pull() {
	switch {
	case s.busy != "":
		return
	case s.st.Detached():
		s.err = "HEAD is detached: switch to a branch to pull."
		return
	case s.st.Upstream == "":
		s.err = "This branch has no upstream yet, so there is nothing to pull. Push sets one."
		return
	}
	s.op("Pulling", gitOpts{network: true}, func(ctx context.Context, r *runner.GitRepo) error { return r.Fetch(ctx) },
		func(err error) bool {
			if err != nil {
				return false
			}
			upstream := s.st.Upstream
			s.op("Pulling", gitOpts{tree: true}, func(ctx context.Context, r *runner.GitRepo) error { return r.FastForward(ctx) },
				func(err error) bool {
					switch {
					case err == nil:
						s.info = "Up to date with " + upstream + "."
					case strings.Contains(err.Error(), "fast-forward") || strings.Contains(err.Error(), "iverg"):
						s.err = "Your branch and " + upstream + " have both moved. brugo only fast-forwards: merge or rebase in a terminal.\n" + err.Error()
						return true
					}
					return false
				})
			return true
		})
}

func (s *gitScreen) push() {
	branch := s.st.Branch
	if s.st.Head == "" {
		s.err = "There is nothing to push yet: commit first."
		return
	}
	s.look(func(ctx context.Context, r *runner.GitRepo) (func(), error) {
		remote, target, _, err := r.PushTarget(ctx, branch)
		return func() {
			push := func() { s.doPush(branch) }
			if branch == "main" || branch == "master" {
				s.mainWarning("Push "+branch+"?", "This sends your commits straight to "+remote+"/"+target+".", "Push "+branch, push)
				return
			}
			push()
		}, err
	})
}

func (s *gitScreen) doPush(branch string) {
	s.op("Pushing", gitOpts{network: true}, func(ctx context.Context, r *runner.GitRepo) error { return r.Push(ctx, branch) },
		func(err error) bool {
			if err == nil {
				s.info = "Pushed " + branch + "."
			}
			return false
		})
}

// ---------------------------------------------------------------- branches and history

// newBranch asks for a name and creates the branch at from ("" = HEAD).
func (s *gitScreen) newBranch(from string) {
	title, message := "New branch", "Uncommitted changes come with you."
	if from != "" {
		title, message = "New branch at "+from[:min(len(from), 8)], ""
	}
	in := textinput.New()
	in.Prompt, in.Placeholder = "> ", "feature/short-name"
	in.Focus()
	s.ask = &gitAsk{title: title, message: func() string { return message }, input: &in}
	s.ask.buttons = []gitAskButton{{id: "ok", label: "Create and switch ⏎", do: func() {
		name := strings.TrimSpace(in.Value())
		if name == "" {
			return
		}
		s.op("Creating "+name, gitOpts{tree: true}, func(ctx context.Context, r *runner.GitRepo) error {
			return r.CreateBranch(ctx, name, from)
		}, func(err error) bool {
			if err == nil {
				s.info = "You're now on " + name + ". Push publishes it."
			}
			return false
		})
	}}}
}

// checkout switches branches or detaches, offering to stash when local changes are in the way.
func (s *gitScreen) checkout(what string, run func(context.Context, *runner.GitRepo) error) {
	s.op("Switching to "+what, gitOpts{tree: true}, run, func(err error) bool {
		if !runner.InTheWay(err) {
			if err == nil {
				s.info = "Switched to " + what + "."
			}
			return false
		}
		s.confirm("Local changes are in the way", "Stash them (untracked files too) and switch? They stay in Stashes until you pop them.",
			gitdiff.TextLines(err.Error()), "Stash and switch", func() {
				s.op("Switching to "+what, gitOpts{tree: true}, func(ctx context.Context, r *runner.GitRepo) error {
					if err := r.StashPush(ctx, "brugo: before switching to "+what); err != nil {
						return err
					}
					if err := run(ctx, r); err != nil {
						return fmt.Errorf("%w\nYour changes are in the stash.", err)
					}
					return nil
				}, func(err error) bool {
					if err == nil {
						s.info = "Switched to " + what + ". Your changes are in Stashes."
					}
					return false
				})
			})
		return true
	})
}

func (s *gitScreen) switchTo(b runner.GitBranch) {
	s.checkout(b.Name, func(ctx context.Context, r *runner.GitRepo) error {
		if b.Remote {
			return r.SwitchRemote(ctx, b.Name)
		}
		return r.Switch(ctx, b.Name)
	})
}

func (s *gitScreen) checkoutCommit(c runner.GitCommit) {
	s.confirm("Check out "+c.Short+"?", "HEAD will be detached: you'll be looking at this commit, on no branch. "+
		"Switch back to a branch when done; create a branch first if you want to commit here.", nil, "Check out", func() {
		s.checkout(c.Short, func(ctx context.Context, r *runner.GitRepo) error { return r.Detach(ctx, c.ID) })
	})
}

func (s *gitScreen) deleteBranch(name string) {
	s.look(func(ctx context.Context, r *runner.GitRepo) (func(), error) {
		lost, err := r.LostWithBranch(ctx, name)
		return func() {
			msg := "Its commits are all reachable from elsewhere, so nothing is lost."
			if len(lost) > 0 {
				msg = fmt.Sprintf("%d commit(s) exist only on this branch and will be lost:", len(lost))
			}
			s.confirm("Delete branch "+name+"?", msg, lost, "Delete branch", func() {
				s.op("Deleting "+name, gitOpts{}, func(ctx context.Context, r *runner.GitRepo) error {
					return r.DeleteBranch(ctx, name)
				}, nil)
			})
		}, err
	})
}

var resetModes = []string{"soft", "mixed", "hard"}

var resetExplain = map[string]string{
	"soft":  "Keeps your files. What the commits changed ends up staged, ready to commit again.",
	"mixed": "Keeps your files. Nothing is left staged.",
	"hard":  "Makes the files match the commit. Uncommitted changes are destroyed.",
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

// reset shows what each kind of reset would lose before doing one.
func (s *gitScreen) reset(c runner.GitCommit) {
	branch := s.st.Branch
	s.look(func(ctx context.Context, r *runner.GitRepo) (func(), error) {
		loss, err := r.WouldReset(ctx, c.ID, branch)
		return func() {
			name := branch
			if name == "" {
				name = "HEAD"
			}
			mode := "mixed"
			a := &gitAsk{title: "Reset " + name + " to " + c.Short,
				message: func() string { return c.Subject + "\n" + resetExplain[mode] },
				lines:   func() []string { return resetSummary(mode, name, loss, s.rel) }}
			for _, m := range resetModes {
				a.choices = append(a.choices, gitAskButton{id: m, label: strings.ToUpper(m[:1]) + m[1:] + " " + m[:1], key: m[:1],
					on: func() bool { return mode == m }, do: func() { mode, a.top = m, 0 }})
			}
			a.buttons = []gitAskButton{{id: "ok", text: func() string { return "Reset --" + mode + " (y)" }, do: func() {
				k := mode
				s.op("Reset --"+k, gitOpts{tree: true}, func(ctx context.Context, r *runner.GitRepo) error {
					return r.Reset(ctx, k, c.ID)
				}, func(err error) bool {
					if err == nil {
						s.info = name + " is now at " + c.Short + "."
					}
					return false
				})
			}}}
			s.ask = a
		}, err
	})
}

func (s *gitScreen) revert(c runner.GitCommit) {
	msg := "Makes a new commit that undoes this one. Nothing is removed from history."
	if len(c.Parents) > 1 {
		msg += " It is a merge: what the merged branch brought in is undone."
	}
	if s.onMain() {
		msg += " The new commit goes straight onto " + s.st.Branch + "."
	}
	s.confirm("Revert "+c.Short+"?", msg, nil, "Revert", func() {
		s.op("Reverting "+c.Short, gitOpts{tree: true}, func(ctx context.Context, r *runner.GitRepo) error {
			return r.Revert(ctx, c)
		}, func(err error) bool {
			if err == nil {
				s.info = "Reverted " + c.Short + "."
			}
			return false
		})
	})
}

func (s *gitScreen) abort() {
	state := s.st.State
	s.confirm("Abort the "+state+"?", "The repository goes back to how it was before it. Conflict resolutions made so far are lost.",
		nil, "Abort "+state, func() {
			s.op("Aborting the "+state, gitOpts{tree: true}, func(ctx context.Context, r *runner.GitRepo) error {
				return r.Abort(ctx, state)
			}, nil)
		})
}

// ---------------------------------------------------------------- stash

func (s *gitScreen) stash() {
	switch {
	case len(s.st.Files) == 0:
		s.err = "There is nothing to stash."
		return
	case s.st.Head == "":
		s.err = "Commit something before stashing."
		return
	}
	var lines []string
	for _, f := range s.st.Files {
		l := s.rel(f.Path)
		if !s.inside(f) {
			l += "   (outside the collection)"
		}
		lines = append(lines, l)
	}
	name := s.st.Branch
	if name == "" {
		name = "detached HEAD"
	}
	in := textinput.New()
	in.Prompt = "> "
	in.SetValue("WIP on " + name)
	in.CursorEnd()
	in.Focus()
	s.ask = &gitAsk{title: "Stash changes", input: &in,
		message: func() string { return "Puts these aside, untracked files included, and leaves a clean working tree." },
		lines:   func() []string { return lines }}
	s.ask.buttons = []gitAskButton{{id: "ok", label: "Stash ⏎", do: func() {
		message := strings.TrimSpace(in.Value())
		s.op("Stashing", gitOpts{tree: true}, func(ctx context.Context, r *runner.GitRepo) error {
			return r.StashPush(ctx, message)
		}, func(err error) bool {
			if err == nil {
				s.info = "Stashed. Pop brings it back from the Stashes tab."
			}
			return false
		})
	}}}
}

func (s *gitScreen) pop(st runner.GitStash) {
	s.op("Popping the stash", gitOpts{tree: true}, func(ctx context.Context, r *runner.GitRepo) error {
		return r.StashPop(ctx, st)
	}, func(err error) bool {
		if err == nil {
			s.info = "Stash applied."
		}
		return false
	})
}

func (s *gitScreen) drop(st runner.GitStash, files []runner.GitChange) {
	var lines []string
	for _, f := range files {
		lines = append(lines, s.rel(f.Path))
	}
	s.confirm("Drop this stash?", "\""+st.Message+"\" and its changes to these files will be deleted:", lines, "Drop", func() {
		s.op("Dropping the stash", gitOpts{}, func(ctx context.Context, r *runner.GitRepo) error {
			return r.StashDrop(ctx, st)
		}, nil)
	})
}
