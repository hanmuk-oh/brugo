package tui

// The Git screen: what it knows about the repository and how it is drawn and driven. What it
// does is in git_actions.go, the diffs in git_diff.go, its questions in git_dialog.go and the
// screen of a folder without a repository in git_setup.go. The desktop app (ui/git*.go) is the
// reference for the behaviour.

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/hanmuk-oh/brugo/internal/gitdiff"
	"github.com/hanmuk-oh/brugo/internal/runner"
)

const (
	gitChanges = iota
	gitHistory
	gitBranches
	gitStashes
)

const gitLogLimit = 200

type gitSel struct {
	staged bool
	path   string
}

// gitRow is a line of the list on the left; head lines are not selectable.
type gitRow struct {
	head   string
	text   string
	file   *runner.GitFile
	staged bool
	branch *runner.GitBranch
}

// gitRev is the commit or stash shown beside the history or stash list.
type gitRev struct {
	id      string
	commit  runner.GitCommit
	stash   *runner.GitStash
	message string
	files   []runner.GitChange
	names   map[string]gitdiff.Name // by path
	loaded  bool
}

type gitScreen struct {
	m    *Model
	root string

	repo      *runner.GitRepo
	st        runner.GitStatus
	probed    bool
	installed bool
	probeErr  string
	then      func() // once, after the first look

	tab        int
	busy       string
	cancel     context.CancelFunc
	jobs, seq  int
	err, info  string
	list       picker
	files      picker // of the revision opened
	inRev      bool   // the left list shows the files of the revision
	sel        gitSel
	log        []runner.GitCommit
	logAll     bool
	branches   []runner.GitBranch
	stashes    []runner.GitStash
	rev        *gitRev
	names      map[gitSel]gitdiff.Name // of the changed files
	diff       gitDiff
	zoom       bool
	wheelsDiff bool // the last click was in the diff

	msg    textarea.Model
	typing bool
	ask    *gitAsk
	url    textinput.Model
	urlOn  bool
	bodyH  int    // rows of the diff last drawn
	link   string // the pull request page last asked for
}

func init() {
	register(func(m *Model) []command {
		var out []command
		add := func(title string, tab int, then func(*gitScreen)) {
			out = append(out, command{title: title, detail: "Git", do: func() tea.Cmd {
				s := m.openGit(tab)
				if then == nil {
					return nil
				}
				run := func() {
					if s.repo != nil {
						then(s)
					}
				}
				if s.probed {
					run()
				} else {
					s.then = run
				}
				return nil
			}})
		}
		add("Git: Show Changes", gitChanges, nil)
		add("Git: History", gitHistory, nil)
		add("Git: Branches", gitBranches, nil)
		add("Git: Stashes", gitStashes, nil)
		add("Git: Set Up Repository…", gitChanges, nil)
		add("Git: New Branch…", gitBranches, func(s *gitScreen) { s.newBranch("") })
		add("Git: Stash Changes…", gitChanges, (*gitScreen).stash)
		add("Git: Fetch", gitChanges, (*gitScreen).fetch)
		add("Git: Pull (fast-forward)", gitChanges, (*gitScreen).pull)
		add("Git: Push", gitChanges, (*gitScreen).push)
		return out
	})
}

// openGit shows the Git screen on a tab.
func (m *Model) openGit(tab int) *gitScreen {
	s, ok := m.screen.(*gitScreen)
	if !ok || s.root != m.col.Root {
		s = &gitScreen{m: m, root: m.col.Root, msg: textarea.New(), url: textinput.New()}
		s.msg.Prompt, s.msg.ShowLineNumbers, s.msg.CharLimit = "", false, 0
		s.msg.Placeholder = "Commit message (^S commits)"
		s.url.Prompt, s.url.Placeholder = "", "https://… or git@host:team/repo.git"
		m.show(s)
	}
	s.setTab(tab)
	s.refresh()
	return s
}

// A commit message typed but not committed is asked about before it is lost.
func (s *gitScreen) dirty() bool { return strings.TrimSpace(s.msg.Value()) != "" }

// bg runs work off the UI goroutine and applies what it returns on it.
func (s *gitScreen) bg(work func() func()) {
	s.jobs++
	m := s.m
	go func() {
		then := work()
		m.post(func() {
			s.jobs--
			if then != nil {
				then()
			}
		})
	}()
}

// refresh re-reads the repository; only the latest look counts.
func (s *gitScreen) refresh() {
	s.seq++
	seq, root := s.seq, s.root
	s.bg(func() func() {
		ctx := context.Background()
		installed := runner.GitInstalled()
		repo, err := runner.FindGit(ctx, root)
		var st runner.GitStatus
		if repo != nil {
			st, err = repo.Status(ctx)
		}
		return func() {
			if seq != s.seq {
				return
			}
			s.probed, s.installed, s.probeErr = true, installed, ""
			if err != nil {
				s.probeErr = err.Error()
				if repo != nil { // keep what was read before
					s.repo = repo
				}
			} else {
				s.repo, s.st = repo, st
			}
			s.loadNames()
			s.loadTab()
			if then := s.then; then != nil {
				s.then = nil
				then()
			}
		}
	})
}

// loadTab reads what the open tab shows.
func (s *gitScreen) loadTab() {
	repo := s.repo
	if repo == nil {
		return
	}
	ctx := context.Background()
	tab := s.tab
	read := func(work func() (func(), error)) {
		s.bg(func() func() {
			apply, err := work()
			return func() {
				switch {
				case tab != s.tab:
				case err != nil:
					s.err = err.Error()
				default:
					apply()
				}
			}
		})
	}
	switch tab {
	case gitChanges:
		s.selectPath(s.sel.path, s.sel.staged)
	case gitHistory:
		all := s.logAll
		read(func() (func(), error) {
			log, err := repo.Log(ctx, all, gitLogLimit)
			return func() {
				s.log = log
				if s.rev != nil {
					if i := slices.IndexFunc(log, func(c runner.GitCommit) bool { return c.ID == s.rev.id }); i >= 0 {
						s.list.at = i
					}
				}
				s.showAtCursor()
			}, err
		})
	case gitBranches:
		read(func() (func(), error) {
			list, err := repo.Branches(ctx)
			return func() { s.branches = list; s.skipHead(1) }, err
		})
	case gitStashes:
		read(func() (func(), error) {
			list, err := repo.Stashes(ctx)
			return func() { s.stashes = list; s.showAtCursor() }, err
		})
	}
}

func (s *gitScreen) setTab(tab int) {
	if tab != s.tab {
		s.tab, s.rev, s.inRev, s.zoom = tab, nil, false, false
		s.list = picker{id: "gitl"}
		s.diff.clear()
		s.typing = false
		s.msg.Blur()
		s.loadTab()
	}
	s.list.id, s.files.id = "gitl", "gitf"
}

// ---------------------------------------------------------------- lists

// changedFiles splits the status into the lists of the screen, the collection's files first.
func (s *gitScreen) changedFiles() (conflicts, staged, unstaged []runner.GitFile) {
	for _, f := range s.st.Files {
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
	rank := func(f runner.GitFile) int {
		if s.inside(f) {
			return 0
		}
		return 1
	}
	for _, l := range [][]runner.GitFile{conflicts, staged, unstaged} {
		slices.SortStableFunc(l, func(a, b runner.GitFile) int { return rank(a) - rank(b) })
	}
	return
}

// inside reports whether a change touches the collection.
func (s *gitScreen) inside(f runner.GitFile) bool {
	return s.repo == nil || s.repo.InCollection(f.Path) || f.Orig != "" && s.repo.InCollection(f.Orig)
}

// rel is a repository path as shown: inside the collection, relative to it.
func (s *gitScreen) rel(p string) string {
	if s.repo != nil && s.repo.InCollection(p) {
		p = strings.TrimPrefix(p, s.repo.Prefix)
	}
	return gitLine(p)
}

// gitLine is a string from git made safe to draw on a single line.
func gitLine(s string) string { return strings.ReplaceAll(clean(s), "\n", " ") }

func (s *gitScreen) onMain() bool { return s.st.Branch == "main" || s.st.Branch == "master" }

func statusLetter(code byte) string {
	c := cAccent
	switch code {
	case 'A', '?':
		c = cOK
	case 'D', 'U':
		c = cFail
	case 'R', 'C':
		c = cPut
	}
	return lipgloss.NewStyle().Foreground(c).Bold(true).Render(string(code))
}

func fileCode(f runner.GitFile, staged bool) byte {
	switch {
	case f.Conflict:
		return 'U'
	case f.Untracked:
		return '?'
	case staged:
		return f.Index
	}
	return f.Work
}

// rows is what the list on the left shows now.
func (s *gitScreen) rows() []gitRow {
	var out []gitRow
	switch s.tab {
	case gitChanges:
		conflicts, staged, unstaged := s.changedFiles()
		group := func(title string, files []runner.GitFile, isStaged bool) {
			if len(files) == 0 {
				return
			}
			out = append(out, gitRow{head: fmt.Sprintf("%s (%d)", title, len(files))})
			outside := false
			for _, f := range files {
				if !outside && !s.inside(f) {
					outside = true
					out = append(out, gitRow{head: "OUTSIDE THE COLLECTION"})
				}
				name := s.rel(f.Path)
				if isStaged && f.Orig != "" {
					name = s.rel(f.Orig) + " → " + name
				}
				name = nameRow(s.names[gitSel{isStaged, f.Path}], name)
				out = append(out, gitRow{text: " " + statusLetter(fileCode(f, isStaged)) + " " + name, file: &f, staged: isStaged})
			}
		}
		group("CONFLICTS", conflicts, false)
		group("STAGED", staged, true)
		group("CHANGES", unstaged, false)
	case gitHistory:
		for _, c := range s.log {
			t := ""
			if c.Unpushed {
				t = accent.Render("↑ ")
			}
			if len(c.Refs) > 0 {
				t += lipgloss.NewStyle().Foreground(cPut).Render("["+gitLine(strings.Join(c.Refs, ", "))+"]") + " "
			}
			out = append(out, gitRow{text: t + gitLine(c.Subject)})
		}
	case gitBranches:
		if len(s.branches) > 0 {
			out = append(out, gitRow{head: "LOCAL"})
		}
		remotes := false
		for _, b := range s.branches {
			if b.Remote && !remotes {
				remotes = true
				out = append(out, gitRow{head: "REMOTE"})
			}
			mark := "  "
			if b.Current {
				mark = "✓ "
			}
			out = append(out, gitRow{text: " " + mark + gitLine(b.Name), branch: &b})
		}
	case gitStashes:
		for _, st := range s.stashes {
			out = append(out, gitRow{text: " " + gitLine(st.Message)})
		}
	}
	return out
}

// skipHead moves the cursor off a heading, in the direction it was going.
func (s *gitScreen) skipHead(dir int) {
	rows := s.rows()
	s.list.at = max(min(s.list.at, len(rows)-1), 0)
	for _, d := range []int{dir, -dir} {
		for i := s.list.at; i >= 0 && i < len(rows); i += d {
			if rows[i].head == "" {
				s.list.at = i
				return
			}
		}
	}
}

func (s *gitScreen) at() (gitRow, bool) {
	rows := s.rows()
	if s.list.at < 0 || s.list.at >= len(rows) || rows[s.list.at].head != "" {
		return gitRow{}, false
	}
	return rows[s.list.at], true
}

// selectPath puts the cursor on a changed file and shows its diff; a selection that is gone
// moves on.
func (s *gitScreen) selectPath(path string, staged bool) {
	rows := s.rows()
	find := func(ok func(gitRow) bool) int {
		return slices.IndexFunc(rows, func(r gitRow) bool { return r.file != nil && ok(r) })
	}
	i := find(func(r gitRow) bool { return r.file.Path == path && r.staged == staged })
	if i < 0 {
		i = find(func(r gitRow) bool { return r.file.Path == path }) // staged or unstaged since
	}
	if i >= 0 {
		s.list.at = i
	}
	s.skipHead(1)
	s.showAtCursor()
}

func (s *gitScreen) selectBranch(name string) {
	if i := slices.IndexFunc(s.rows(), func(r gitRow) bool { return r.branch != nil && r.branch.Name == name }); i >= 0 {
		s.list.at = i
	}
}

// showAtCursor shows what belongs to the line under the cursor: a diff, a commit, a stash.
func (s *gitScreen) showAtCursor() {
	switch s.tab {
	case gitChanges:
		r, ok := s.at()
		if !ok || r.file == nil {
			s.sel = gitSel{}
			s.diff.clear()
			return
		}
		s.sel = gitSel{r.staged, r.file.Path}
		s.showDiff(s.specFor(*r.file, r.staged))
	case gitHistory:
		s.skipHead(1)
		if s.list.at < len(s.log) {
			c := s.log[s.list.at]
			s.showRev(&gitRev{id: c.ID, commit: c})
		} else {
			s.rev, s.inRev = nil, false
		}
	case gitStashes:
		s.skipHead(1)
		if s.list.at < len(s.stashes) {
			st := s.stashes[s.list.at]
			s.showRev(&gitRev{id: st.ID, stash: &st, message: st.Message})
		} else {
			s.rev, s.inRev = nil, false
		}
	}
}

// showRev reads the files and message of a commit or stash.
func (s *gitScreen) showRev(rev *gitRev) {
	if s.rev != nil && s.rev.id == rev.id {
		s.rev.commit, s.rev.stash = rev.commit, rev.stash // refs may have moved
		return
	}
	s.rev, s.inRev = rev, false
	s.files = picker{id: "gitf"}
	s.diff.clear()
	repo := s.repo
	commit, stash := rev.commit, rev.stash
	s.bg(func() func() {
		ctx := context.Background()
		var files []runner.GitChange
		var message string
		var err error
		if stash != nil {
			files, err = repo.StashChanges(ctx, *stash)
			message = stash.Message
		} else {
			files, err = repo.CommitChanges(ctx, commit)
			message, _ = repo.CommitMessage(ctx, commit.ID)
		}
		names := revNames(ctx, repo, files)
		return func() {
			if s.rev != rev {
				return
			}
			if err != nil {
				s.err = err.Error()
				return
			}
			rank := func(f runner.GitChange) int {
				if repo.InCollection(f.Path) {
					return 0
				}
				return 1
			}
			slices.SortStableFunc(files, func(a, b runner.GitChange) int { return rank(a) - rank(b) })
			rev.files, rev.message, rev.loaded, rev.names = files, message, true, names
		}
	})
}

func (s *gitScreen) showRevFile() {
	if s.rev == nil || s.files.at >= len(s.rev.files) {
		return
	}
	f := s.rev.files[s.files.at]
	s.showDiff(revSpec(s.rev.id, f))
}

// openRev goes into the files of the commit or stash under the cursor.
func (s *gitScreen) openRev() {
	if s.rev == nil || len(s.rev.files) == 0 {
		return
	}
	s.inRev = true
	s.files.at = 0
	s.showRevFile()
}

func (s *gitScreen) leaveRev() {
	s.inRev, s.zoom = false, false
	s.diff.clear()
}

// move takes the cursor of the left list by a key; it reports whether the key was one of its.
func (s *gitScreen) move(k string) bool {
	if s.inRev {
		if !s.files.key(k, len(s.rev.files)) {
			return false
		}
		s.showRevFile()
		return true
	}
	was := s.list.at
	if !s.list.key(k, len(s.rows())) {
		return false
	}
	dir := 1
	if s.list.at < was || k == "up" || k == "k" {
		dir = -1
	}
	s.skipHead(dir)
	s.showAtCursor()
	return true
}

// ---------------------------------------------------------------- input

func (s *gitScreen) key(msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	if s.ask != nil {
		return s.askKey(msg)
	}
	if s.repo == nil {
		return s.setupKey(msg)
	}
	if s.typing {
		switch k {
		case "esc":
			s.typing = false
			s.msg.Blur()
		case "ctrl+s":
			s.commit(false)
		default:
			return s.update(msg)
		}
		return nil
	}
	switch k {
	case "left":
		s.diff.left = max(s.diff.left-8, 0)
		return nil
	case "right":
		s.diff.left = min(s.diff.left+8, 4000)
		return nil
	case "pgup":
		s.diff.scroll(-max(s.bodyH-1, 1))
		return nil
	case "pgdown":
		s.diff.scroll(max(s.bodyH-1, 1))
		return nil
	case "J":
		s.diff.scroll(1)
		return nil
	case "K":
		s.diff.scroll(-1)
		return nil
	}
	if s.move(k) {
		return nil
	}
	for _, a := range s.actions() {
		if slices.Contains(a.keys, k) {
			if a.on {
				return a.do()
			}
			return nil
		}
	}
	return nil
}

func (s *gitScreen) update(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	switch {
	case s.ask != nil && s.ask.input != nil:
		*s.ask.input, cmd = s.ask.input.Update(msg)
	case s.ask != nil:
	case s.typing:
		s.msg, cmd = s.msg.Update(msg)
	case s.urlOn:
		s.url, cmd = s.url.Update(msg)
	}
	return cmd
}

func (s *gitScreen) click(msg tea.MouseClickMsg) tea.Cmd {
	m := s.m
	if s.ask != nil {
		return s.askClick(msg)
	}
	if s.repo == nil {
		return s.setupClick(msg)
	}
	for _, a := range s.actions() {
		if a.on && m.in("gitb:"+a.id, msg) {
			return a.do()
		}
	}
	for i := range 4 {
		if m.in("gitt"+strconv.Itoa(i), msg) {
			s.setTab(i)
			return nil
		}
	}
	if m.in("gitmsg", msg) {
		s.typing = true
		return s.msg.Focus()
	}
	if s.typing {
		s.typing = false
		s.msg.Blur()
	}
	if s.inRev {
		if _, ok := s.files.click(m, msg, len(s.rev.files)); ok {
			s.wheelsDiff = false
			s.showRevFile()
			return nil
		}
	} else {
		was := s.list.at
		rows := s.rows()
		if i, ok := s.list.click(m, msg, len(rows)); ok {
			s.wheelsDiff = false
			if rows[i].head != "" {
				s.list.at = was
				return nil
			}
			s.showAtCursor()
			// A second click on a commit or stash opens it, the right button stages or unstages.
			switch {
			case i == was && (s.tab == gitHistory || s.tab == gitStashes):
				s.openRev()
			case msg.Button == tea.MouseRight && rows[i].file != nil && s.busy == "":
				if rows[i].staged {
					s.unstage([]runner.GitFile{*rows[i].file})
				} else {
					s.stage([]runner.GitFile{*rows[i].file})
				}
			}
			return nil
		}
	}
	// The files listed beside a commit that isn't opened yet.
	if s.rev != nil && !s.inRev {
		if i, ok := s.files.click(m, msg, len(s.rev.files)); ok {
			s.inRev = true
			s.files.at = i
			s.showRevFile()
			return nil
		}
	}
	if m.in("gitdiff", msg) {
		s.wheelsDiff = true
	}
	return nil
}

func (s *gitScreen) wheel(delta int) {
	switch {
	case s.ask != nil:
		s.ask.top = max(s.ask.top+delta, 0)
	case s.wheelsDiff || s.zoom:
		s.diff.scroll(delta)
	case delta < 0:
		s.move("up")
	default:
		s.move("down")
	}
}

// ---------------------------------------------------------------- drawing

// gitAct is a button of the screen and the keys that press it.
type gitAct struct {
	id, label string
	keys      []string
	on        bool
	bar       int // 0: not drawn, 1: the bar of the repository, 2: the bar of the tab
	do        func() tea.Cmd
}

func (s *gitScreen) buttons(acts []gitAct, w int) []string {
	var rows []string
	row := ""
	for _, a := range acts {
		b := button.Render(a.label)
		if !a.on {
			b = button.Foreground(cMuted).Render(a.label)
		}
		b = s.m.z.Mark("gitb:"+a.id, b)
		if row != "" && lipgloss.Width(row)+1+lipgloss.Width(b) > w {
			rows, row = append(rows, row), ""
		}
		if row != "" {
			row += " "
		}
		row += b
	}
	if row != "" {
		rows = append(rows, row)
	}
	return rows
}

func (s *gitScreen) branchName() string {
	st := &s.st
	if st.Detached() {
		if st.DetachedAtName != "" {
			return "detached at " + gitLine(st.DetachedAtName)
		}
		return "detached at " + st.Head[:min(len(st.Head), 7)]
	}
	return gitLine(st.Branch)
}

func (s *gitScreen) upstream() string {
	st := &s.st
	switch {
	case st.Head == "":
		return "no commits yet"
	case st.Detached():
		return ""
	case st.Upstream == "":
		return "not published"
	case st.UpstreamGone:
		return gitLine(st.Upstream) + " is gone"
	}
	sub := gitLine(st.Upstream)
	if st.Ahead > 0 {
		sub += fmt.Sprintf("  ↑%d", st.Ahead)
	}
	if st.Behind > 0 {
		sub += fmt.Sprintf("  ↓%d", st.Behind)
	}
	return sub
}

// wrapped is s on lines of at most w columns, no more than n of them.
func wrapped(s string, w, n int) []string {
	out := strings.Split(ansi.Wrap(clean(s), max(w, 1), ""), "\n")
	if len(out) > n {
		out = out[:n]
		out[n-1] = cut(out[n-1], w-1) + "…"
	}
	return out
}

func (s *gitScreen) banners(w int) []string {
	var out []string
	add := func(style lipgloss.Style, text string, n int) {
		for _, l := range wrapped(text, w, n) {
			out = append(out, style.Render(l))
		}
	}
	red := lipgloss.NewStyle().Foreground(cFail)
	st := &s.st
	switch {
	case st.State != "":
		text := "A " + st.State + " is in progress."
		conflicts, _, _ := s.changedFiles()
		switch {
		case len(conflicts) > 0:
			text += fmt.Sprintf(" %d file(s) have conflicts: resolve them in an editor, stage them, then commit.", len(conflicts))
		case st.State == "merge" || st.State == "revert" || st.State == "cherry-pick":
			text += " Commit to finish it."
		default:
			text += " Finish it in a terminal, or abort."
		}
		add(red, text, 2)
	case st.Detached():
		add(lipgloss.NewStyle().Foreground(cPut), "Detached HEAD: you're looking at a commit, on no branch. New commits here are easy to lose; create a branch to keep them.", 2)
	case s.onMain():
		add(accent, "You're on "+st.Branch+". Create a branch before committing or pushing.", 2)
	}
	if s.busy != "" {
		add(accent, s.busy+"…", 1)
	}
	if s.probeErr != "" {
		add(red, s.probeErr, 3)
	}
	if s.err != "" {
		add(red, s.err, 4)
	} else if s.info != "" {
		add(lipgloss.NewStyle().Foreground(cOK), s.info, 2)
	}
	return out
}

func (s *gitScreen) view(w, h int) string {
	inner := w - 2
	if s.ask != nil {
		return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, s.askView(w, h))
	}
	if s.repo == nil {
		return box(s.setupView(inner, h-2), w, h, true)
	}
	acts := s.actions()
	bar := func(n int) []gitAct {
		return slices.DeleteFunc(slices.Clone(acts), func(a gitAct) bool { return a.bar != n })
	}

	head := []string{" " + accent.Render("⎇ "+cut(s.branchName(), inner/2)) + "  " + muted.Render(s.upstream())}
	names := []string{"Changes", "History", "Branches", "Stashes"}
	if n := len(s.st.Files); n > 0 {
		names[0] = fmt.Sprintf("Changes(%d)", n)
	}
	if n := s.st.Stashes; n > 0 {
		names[3] = fmt.Sprintf("Stashes(%d)", n)
	}
	tabs := s.m.tabBar(names, s.tab, func(i int) string { return "gitt" + strconv.Itoa(i) })
	head = append(head, tabs)
	head = append(head, s.buttons(bar(1), inner)...)
	head = append(head, s.banners(inner)...)
	head = append(head, muted.Render(strings.Repeat("─", inner)))

	foot := s.buttons(bar(2), inner)
	if s.tab == gitChanges {
		foot = append(s.commitBox(inner), foot...)
	}
	foot = append([]string{muted.Render(strings.Repeat("─", inner))}, foot...)

	bodyH := max(h-2-len(head)-len(foot), 1)
	leftW := min(max(inner*2/5, 26), 46)
	if s.zoom {
		leftW = 0
	}
	rightW := inner - leftW
	if leftW > 0 {
		rightW--
	}
	right := s.right(rightW, bodyH)
	var left []string
	if leftW > 0 {
		left = s.left(leftW, bodyH)
	}
	// One mark over the whole pane: a mark per line would leave only the last one.
	body := strings.Split(s.m.z.Mark("gitdiff", strings.Join(mapLines(right, rightW, bodyH), "\n")), "\n")
	if leftW > 0 {
		for i := range body {
			body[i] = left[i] + muted.Render("│") + body[i]
		}
	}
	return box(slices.Concat(head, body, foot), w, h, true)
}

// mapLines makes a block of exactly w×h.
func mapLines(lines []string, w, h int) []string {
	out := make([]string, h)
	for i := range out {
		s := ""
		if i < len(lines) {
			s = lines[i]
		}
		out[i] = pad(s, w)
	}
	return out
}

func (s *gitScreen) left(w, h int) []string {
	if s.inRev {
		title := "Files of the commit · Esc back"
		if s.rev.stash != nil {
			title = "Files of the stash · Esc back"
		}
		return append([]string{muted.Render(pad(title, w))}, s.files.view(s.m, len(s.rev.files), w, h-1, s.revFileRow)...)
	}
	rows := s.rows()
	if len(rows) == 0 {
		msg := map[int]string{
			gitChanges:  "Nothing changed. The working tree is clean.",
			gitHistory:  "No commits yet",
			gitBranches: "Branches appear after the first commit.",
			gitStashes:  "The stash is empty. S puts your changes aside for later.",
		}[s.tab]
		if !s.probed || s.jobs > 0 {
			msg = "Reading the repository…"
		}
		out := wrapped(msg, w-2, h)
		for i := range out {
			out[i] = muted.Render(" " + out[i])
		}
		return mapLines(out, w, h)
	}
	return s.list.view(s.m, len(rows), w, h, func(i int) string {
		if rows[i].head != "" {
			return muted.Bold(true).Render(rows[i].head)
		}
		return rows[i].text
	})
}

func (s *gitScreen) revFileRow(i int) string {
	f := s.rev.files[i]
	name := s.rel(f.Path)
	if f.Orig != "" {
		name = s.rel(f.Orig) + " → " + name
	}
	return " " + statusLetter(f.Status) + " " + nameRow(s.rev.names[f.Path], name)
}

// right is the pane beside the list: a diff, or what the selection is.
func (s *gitScreen) right(w, h int) []string {
	s.bodyH = h
	switch {
	case s.tab == gitChanges, s.inRev:
		return s.diff.view(w, h)
	case s.tab == gitBranches:
		r, ok := s.at()
		if !ok || r.branch == nil {
			return nil
		}
		b := r.branch
		out := []string{accent.Render(cut(gitLine(b.Name), w))}
		switch {
		case b.Current:
			out = append(out, "current branch")
		case b.Remote:
			out = append(out, "remote branch")
		}
		if b.Upstream != "" {
			out = append(out, muted.Render(gitLine(b.Upstream+" "+b.Track)))
		}
		out = append(out, muted.Render(gitLine(b.Date)))
		return append(out, wrapped(b.Subject, w, 4)...)
	}
	rev := s.rev
	if rev == nil {
		return nil
	}
	var out []string
	if st := rev.stash; st != nil {
		for _, l := range wrapped(st.Message, w, 2) {
			out = append(out, accent.Render(l))
		}
		out = append(out, muted.Render(gitLine(st.Ref)))
	} else {
		c := rev.commit
		for _, l := range wrapped(c.Subject, w, 2) {
			out = append(out, accent.Render(l))
		}
		detail := c.ID[:min(len(c.ID), 12)] + " · " + c.Author + " · " + c.Date
		if c.Unpushed {
			detail = "↑ not pushed · " + detail
		}
		for _, l := range wrapped(detail, w, 2) {
			out = append(out, muted.Render(l))
		}
		if _, rest, ok := strings.Cut(rev.message, "\n"); ok && strings.TrimSpace(rest) != "" {
			out = append(out, wrapped(strings.TrimSpace(rest), w, 3)...)
		}
	}
	if !rev.loaded {
		return append(out, muted.Render("Reading…"))
	}
	outside := 0
	for _, f := range rev.files {
		if !s.repo.InCollection(f.Path) {
			outside++
		}
	}
	count := fmt.Sprintf("%d file(s)", len(rev.files))
	if outside > 0 {
		count += fmt.Sprintf(" · %d outside the collection", outside)
	}
	out = append(out, "", muted.Render(count+" · Enter opens"))
	return append(out, s.files.view(s.m, len(rev.files), w, max(min(h-len(out), len(rev.files)), 0), s.revFileRow)...)
}

func (s *gitScreen) commitBox(w int) []string {
	_, staged, _ := s.changedFiles()
	outside := 0
	for _, f := range staged {
		if !s.inside(f) {
			outside++
		}
	}
	note := fmt.Sprintf("%d staged", len(staged))
	if outside > 0 {
		note += fmt.Sprintf(" · %d outside the collection", outside)
	}
	if n := s.m.dirtyCount(); n > 0 {
		note += fmt.Sprintf(" · %d unsaved edit(s) not included", n)
	}
	if !s.typing {
		text, _, _ := strings.Cut(s.msg.Value(), "\n")
		if text == "" {
			text = muted.Render("Commit message (c)")
		}
		line := " ✎ " + cut(gitLine(text), max(w-lipgloss.Width(note)-6, 10))
		return []string{s.m.z.Mark("gitmsg", pad(line, w-lipgloss.Width(note)-1)) + muted.Render(cut(note, w))}
	}
	s.msg.SetWidth(w)
	s.msg.SetHeight(3)
	return append(strings.Split(s.m.z.Mark("gitmsg", s.msg.View()), "\n"), muted.Render(note+" · ^S commits · Esc leaves"))
}
