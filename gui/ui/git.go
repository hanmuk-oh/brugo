package ui

// Git for the open collection: what the UI knows about the repository and how it keeps that up
// to date. The screen is in git_view.go and git_diff.go, what it does in git_actions.go; a
// folder without a repository gets git_setup.go.

import (
	"context"
	"slices"
	"strings"

	"gioui.org/widget"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

type gitTab int

const (
	gitChanges gitTab = iota
	gitHistory
	gitBranches
	gitStashes
)

const gitLogLimit = 200

// gitSel is the file picked in the list of changes.
type gitSel struct {
	staged bool
	path   string
}

type gitRow struct{ click, open, a, b widget.Clickable }

// gitRevision is the commit or stash shown beside the history or stash list.
type gitRevision struct {
	id      string
	commit  runner.GitCommit
	stash   *runner.GitStash
	message string
	files   []runner.GitChange
	names   map[string]gitName // by path
	sel     int
}

type gitState struct {
	root     string             // collection this is about
	repo     *runner.GitRepo    // nil: not in a repository
	probed   bool               // the first look for one is over
	missing  bool               // git isn't installed
	setup    gitSetup           // the screen without a repository
	status   runner.GitStatus   // of repo
	probeErr string             // why the repository couldn't be read
	loading  bool               // a status read is running
	again    bool               // and another one is wanted after it
	sawOps   bool               // file operations ran since the last read
	gen      int                // bumped when the collection changes
	jobs     int                // background jobs (tests)
	shown    bool               // the Git screen is up
	selected string             // the sidebar selection under it
	tab      gitTab             //
	busy     string             // the operation running, "" = none
	cancel   context.CancelFunc // set while it can be cancelled
	err      string             // what went wrong last, in git's words
	notice   string
	link     string // a web page the notice offers

	sel      gitSel
	names    map[gitSel]gitName // of the changed files
	nameSeq  int
	view     gitDiffView
	log      []runner.GitCommit
	logAll   widget.Bool
	branches []runner.GitBranch
	stashes  []runner.GitStash
	rev      *gitRevision
	msg      widget.Editor

	gitWidgets
}

type gitWidgets struct {
	tipShown bool // the "not installed" note is up

	button, closeBtn, branchBtn, fetchBtn, pullBtn, pushBtn, prBtn, stashBtn widget.Clickable

	cancelBtn, dismissBtn, linkBtn, newBranchBtn, abortBtn, commitBtn widget.Clickable

	stageAll, unstageAll, discardAll, stageOutside widget.Clickable

	tabs [4]widget.Clickable

	revCheckout, revReset, revRevert, revBranch, revPop, revDrop widget.Clickable

	split, revSplit split
	rows            map[string]*gitRow
	list, revFiles  widget.List
}

// gitSync starts afresh when another collection is showing.
func (u *UI) gitSync() {
	g := &u.git
	root := ""
	if u.col != nil {
		root = u.col.Root
	}
	if g.root == root {
		return
	}
	jobs, gen := g.jobs, g.gen
	if g.cancel != nil {
		g.cancel()
	}
	*g = gitState{root: root, jobs: jobs, gen: gen + 1}
	g.rows = map[string]*gitRow{}
	g.setup.url.SingleLine, g.setup.url.Submit = true, true
	u.remember(&g.split, "git", 0.34)
	u.remember(&g.revSplit, "gitRevisions", 0.34)
	g.list.Axis, g.revFiles.Axis, g.view.list.Axis = vertical, vertical, vertical
	if root != "" {
		u.gitRefresh()
	}
}

// gitGo runs work off the UI goroutine and applies what it returns on it.
func (u *UI) gitGo(work func() func()) {
	u.git.jobs++
	gen := u.git.gen
	go func() {
		then := work()
		u.post(func() {
			u.git.jobs--
			if gen == u.git.gen && then != nil {
				then()
			}
		})
	}()
}

// gitWait applies results until no Git job is left (tests).
func (u *UI) gitWait() {
	for u.git.jobs > 0 || u.pending > 0 {
		(<-u.events)()
	}
}

// gitRefresh re-reads the repository in the background. Calls made meanwhile are coalesced.
func (u *UI) gitRefresh() {
	g := &u.git
	if u.col == nil {
		return
	}
	if g.root != u.col.Root {
		u.gitSync() // which refreshes
		return
	}
	if g.loading {
		g.again = true
		return
	}
	g.loading = true
	root := g.root
	u.gitGo(func() func() {
		ctx := context.Background()
		installed := runner.GitInstalled()
		repo, err := runner.FindGit(ctx, root)
		var st runner.GitStatus
		if repo != nil {
			st, err = repo.Status(ctx)
		}
		return func() {
			g.loading = false
			g.probed, g.missing = true, !installed
			g.probeErr = ""
			switch {
			case err != nil:
				g.probeErr = err.Error()
				if strings.Contains(g.probeErr, "dubious ownership") {
					u.summary = "Git: " + g.probeErr
				}
				if repo != nil { // keep what was read before
					g.repo = repo
				}
			default:
				g.repo, g.status = repo, st
			}
			if g.again {
				g.again = false
				u.gitRefresh()
				return
			}
			if g.shown {
				u.gitLoadTab()
			}
		}
	})
}

// gitLoadTab reads what the open tab shows.
func (u *UI) gitLoadTab() {
	g := &u.git
	repo := g.repo
	if repo == nil {
		return
	}
	ctx := context.Background()
	switch g.tab {
	case gitChanges:
		u.gitSelectFile(g.sel)
		u.gitLoadNames()
	case gitHistory:
		all := g.logAll.Value
		u.gitGo(func() func() {
			log, err := repo.Log(ctx, all, gitLogLimit)
			return func() {
				if err != nil {
					g.err = err.Error()
					return
				}
				g.log = log
				i := 0
				if g.rev != nil && g.rev.stash == nil {
					i = max(slices.IndexFunc(log, func(c runner.GitCommit) bool { return c.ID == g.rev.id }), 0)
				}
				if i < len(log) {
					u.gitShowCommit(log[i])
				} else {
					g.rev = nil
				}
			}
		})
	case gitBranches:
		u.gitGo(func() func() {
			list, err := repo.Branches(ctx)
			return func() {
				if err != nil {
					g.err = err.Error()
					return
				}
				g.branches = list
			}
		})
	case gitStashes:
		u.gitGo(func() func() {
			list, err := repo.Stashes(ctx)
			return func() {
				if err != nil {
					g.err = err.Error()
					return
				}
				g.stashes = list
				i := 0
				if g.rev != nil && g.rev.stash != nil {
					i = max(slices.IndexFunc(list, func(s runner.GitStash) bool { return s.ID == g.rev.id }), 0)
				}
				if i < len(list) {
					u.gitShowStash(list[i])
				} else {
					g.rev = nil
				}
			}
		})
	}
}

func (u *UI) gitSetTab(t gitTab) {
	g := &u.git
	if g.tab != t {
		g.tab, g.rev = t, nil
		g.view.clear()
		g.list.Position, g.revFiles.Position = layoutPosition{}, layoutPosition{}
	}
	u.gitLoadTab()
}

// openGit shows the Git screen.
func (u *UI) openGit(tab gitTab) {
	u.envGuard(func() {
		u.gitSync()
		g := &u.git
		u.envs = nil
		u.hideLoad()
		if u.runs != nil {
			u.runs.shown = false
		}
		u.popup = nil
		u.closeMenus()
		u.tools.screen = screenNone
		g.shown, g.selected = true, u.selected
		u.gitSetTab(tab)
		u.gitRefresh()
	})
}

func (u *UI) closeGit() {
	u.git.shown = false
	u.treeFocused = false // give the keyboard back to the sidebar
}

// gitShown reports whether the Git screen is what the window shows.
func (u *UI) gitShown() bool {
	g := &u.git
	if g.shown && u.selected != g.selected { // something was picked: show it
		g.shown = false
	}
	return g.shown && g.probed && !g.missing && u.col != nil && g.root == u.col.Root && u.envs == nil && !u.runnerShown()
}

// gitFiles splits the status into the lists of the screen, the collection's files first.
func (u *UI) gitFiles() (conflicts, staged, unstaged []runner.GitFile) {
	for _, f := range u.git.status.Files {
		switch {
		case f.Conflict:
			conflicts = append(conflicts, f)
		default:
			if f.Staged() {
				staged = append(staged, f)
			}
			if f.Untracked || f.Unstaged() {
				unstaged = append(unstaged, f)
			}
		}
	}
	inside := func(a, b runner.GitFile) int {
		x, y := u.gitInside(a), u.gitInside(b)
		switch {
		case x == y:
			return 0
		case x:
			return -1
		}
		return 1
	}
	for _, l := range [][]runner.GitFile{conflicts, staged, unstaged} {
		slices.SortStableFunc(l, inside)
	}
	return
}

// gitInside reports whether a change touches the collection.
func (u *UI) gitInside(f runner.GitFile) bool {
	repo := u.git.repo
	return repo == nil || repo.InCollection(f.Path) || f.Orig != "" && repo.InCollection(f.Orig)
}

// gitRel is a repository path as shown: inside the collection, relative to it.
func (u *UI) gitRel(p string) string {
	if repo := u.git.repo; repo != nil && repo.InCollection(p) {
		return strings.TrimPrefix(p, repo.Prefix)
	}
	return p
}

func (u *UI) gitOnMain() bool { b := u.git.status.Branch; return b == "main" || b == "master" }
