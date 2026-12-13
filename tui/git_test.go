package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// gitIn runs git in a temporary repository.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// isolateGit keeps the user's own git configuration out of a test.
func isolateGit(t *testing.T) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

func identify(t *testing.T, dir string) {
	gitIn(t, dir, "config", "user.name", "Tester")
	gitIn(t, dir, "config", "user.email", "tester@example.com")
}

// gitSetup is a collection in a fresh repository with one commit, on branch work.
func gitRepoSetup(t *testing.T) (*Model, string) {
	t.Helper()
	isolateGit(t)
	m, root := setup(t)
	gitIn(t, root, "init", "-q", "-b", "main")
	identify(t, root)
	write(t, root, "notes.txt", "one\ntwo\n")
	gitIn(t, root, "add", "-A")
	gitIn(t, root, "commit", "-q", "-m", "first commit")
	gitIn(t, root, "switch", "-q", "-c", "work")
	return m, root
}

func gitWait(t *testing.T, m *Model) *gitScreen {
	t.Helper()
	s, ok := m.screen.(*gitScreen)
	if !ok {
		t.Fatalf("no git screen:\n%s", shown(m))
	}
	for s.jobs > 0 {
		select {
		case msg := <-m.events:
			m.Update(msg)
		case <-time.After(20 * time.Second):
			t.Fatal("git did not finish")
		}
	}
	return s
}

func openedGit(t *testing.T, m *Model, tab int) *gitScreen {
	t.Helper()
	m.openGit(tab)
	return gitWait(t, m)
}

// keys presses and lets git finish after each.
func keys(t *testing.T, m *Model, k ...string) {
	t.Helper()
	for _, x := range k {
		press(m, x)
		gitWait(t, m)
	}
}

func porcelain(t *testing.T, root string) string {
	return gitIn(t, root, "status", "--porcelain")
}

func TestGitChangesStageDiffDiscard(t *testing.T) {
	m, root := gitRepoSetup(t)
	write(t, root, "notes.txt", "one\nTWO\x1b]0;x\x07\n")
	write(t, root, "new.txt", "fresh\n")
	openedGit(t, m, gitChanges)
	wantOnScreen(t, m, "CHANGES (2)", "notes.txt", "new.txt", "work")
	// The first file is selected: its diff shows.
	s := m.screen.(*gitScreen)
	s.selectPath("notes.txt", false)
	gitWait(t, m)
	wantOnScreen(t, m, "- two", "+ TWO")
	if strings.Contains(m.render(), "\x1b]0;") {
		t.Fatal("escape passed through")
	}
	fits(t, m)

	keys(t, m, "s")
	if got := porcelain(t, root); !strings.Contains(got, "M  notes.txt") {
		t.Fatalf("not staged: %s", got)
	}
	wantOnScreen(t, m, "STAGED (1)")
	s.selectPath("notes.txt", true)
	keys(t, m, "u")
	if got := porcelain(t, root); strings.Contains(got, "M  notes.txt") {
		t.Fatalf("still staged: %s", got)
	}

	keys(t, m, "D")
	wantOnScreen(t, m, "Discard changes", "This can't be undone.", "revert", "notes.txt", "delete", "new.txt", "(untracked: the whole file)")
	fits(t, m)
	keys(t, m, "n")
	if porcelain(t, root) == "" {
		t.Fatal("discarded without yes")
	}
	keys(t, m, "D", "y")
	if got := porcelain(t, root); got != "" {
		t.Fatalf("not discarded: %s", got)
	}
	wantOnScreen(t, m, "Nothing changed.")
}

func TestGitDiffMasksSecrets(t *testing.T) {
	m, root := gitRepoSetup(t)
	write(t, root, "app.env", "TOKEN=supersecretvalue\n")
	write(t, root, "auth.yml", "auth:\n  type: apikey\n  key: X-Api-Key\n  value: hidethisone\n  password: andthisone\n")
	openedGit(t, m, gitChanges)
	s := m.screen.(*gitScreen)
	for _, p := range []string{"app.env", "auth.yml"} {
		s.selectPath(p, false)
		gitWait(t, m)
		out := shown(m)
		for _, secret := range []string{"supersecretvalue", "hidethisone", "andthisone"} {
			if strings.Contains(out, secret) {
				t.Fatalf("%s shown:\n%s", secret, out)
			}
		}
	}
}

func TestGitCommit(t *testing.T) {
	m, root := gitRepoSetup(t)
	write(t, root, "notes.txt", "changed\n")
	openedGit(t, m, gitChanges)
	keys(t, m, "c", "my change", "ctrl+s")
	wantOnScreen(t, m, "Nothing is staged", "Stage all changes of the collection and commit them?", "notes.txt")
	fits(t, m)
	keys(t, m, "y")
	if got := gitIn(t, root, "log", "-1", "--format=%s"); got != "my change" {
		t.Fatalf("log: %s", got)
	}
	wantOnScreen(t, m, "Committed.")

	// On main the screen warns first and offers a branch.
	gitIn(t, root, "switch", "-q", "main")
	write(t, root, "notes.txt", "on main\n")
	keys(t, m, "r", "c", "straight to main", "ctrl+s")
	wantOnScreen(t, m, "Commit to main?", "Create a branch instead")
	fits(t, m)
	keys(t, m, "b")
	wantOnScreen(t, m, "New branch", "Uncommitted changes come with you.")
	keys(t, m, "feature/x", "enter")
	if got := gitIn(t, root, "branch", "--show-current"); got != "feature/x" {
		t.Fatalf("on %s: %s", got, shown(m))
	}
}

func TestGitPushFetchPull(t *testing.T) {
	m, root := gitRepoSetup(t)
	bare := t.TempDir()
	gitIn(t, bare, "init", "-q", "--bare", "-b", "main")
	gitIn(t, root, "remote", "add", "origin", bare)
	openedGit(t, m, gitChanges)
	keys(t, m, "P")
	if got := gitIn(t, bare, "branch", "--list", "work"); !strings.Contains(got, "work") {
		t.Fatalf("not pushed: %s\n%s", got, shown(m))
	}
	wantOnScreen(t, m, "Pushed work.", "origin/work")

	// Another clone moves the branch on.
	other := filepath.Join(t.TempDir(), "other")
	gitIn(t, bare, "clone", "-q", "-b", "work", bare, other)
	identify(t, other)
	write(t, other, "theirs.yml", "info:\n  name: Theirs\n  type: http\n\nhttp:\n  method: GET\n  url: x\n")
	gitIn(t, other, "add", "-A")
	gitIn(t, other, "commit", "-q", "-m", "theirs")
	gitIn(t, other, "push", "-q")
	keys(t, m, "f")
	wantOnScreen(t, m, "Fetched.", "↓1")
	keys(t, m, "p")
	wantOnScreen(t, m, "Up to date with origin/work.")
	if m.node("theirs.yml") == nil {
		t.Fatal("the collection was not re-read")
	}

	gitIn(t, root, "switch", "-q", "main")
	keys(t, m, "r", "P")
	wantOnScreen(t, m, "Push main?", "This sends your commits straight to origin/main.")
	keys(t, m, "n")
	if got := gitIn(t, bare, "branch", "--list", "main"); got != "" {
		t.Fatal("pushed without yes")
	}
}

func TestGitBranches(t *testing.T) {
	m, root := gitRepoSetup(t)
	gitIn(t, root, "switch", "-q", "-c", "doomed")
	write(t, root, "only.txt", "x\n")
	gitIn(t, root, "add", "-A")
	gitIn(t, root, "commit", "-q", "-m", "only on doomed")
	gitIn(t, root, "switch", "-q", "work")
	openedGit(t, m, gitBranches)
	wantOnScreen(t, m, "doomed", "main", "work")
	fits(t, m)
	s := m.screen.(*gitScreen)

	s.selectBranch("doomed")
	keys(t, m, "d")
	wantOnScreen(t, m, "Delete branch doomed?", "1 commit(s) exist only on this branch and will be lost:", "only on doomed")
	fits(t, m)
	keys(t, m, "n")
	gitIn(t, root, "rev-parse", "--verify", "refs/heads/doomed")
	keys(t, m, "d", "y")
	if got := gitIn(t, root, "branch", "--list", "doomed"); got != "" {
		t.Fatalf("still there: %s", got)
	}

	s.selectBranch("main")
	keys(t, m, "d")
	wantOnScreen(t, m, "reachable from elsewhere, so nothing is lost")
	keys(t, m, "n", "enter")
	if got := gitIn(t, root, "branch", "--show-current"); got != "main" {
		t.Fatalf("on %s", got)
	}
}

func TestGitSwitchStashesWhatIsInTheWay(t *testing.T) {
	m, root := gitRepoSetup(t)
	write(t, root, "notes.txt", "on work\n")
	gitIn(t, root, "commit", "-q", "-am", "work notes")
	write(t, root, "notes.txt", "uncommitted\n")
	openedGit(t, m, gitBranches)
	m.screen.(*gitScreen).selectBranch("main")
	keys(t, m, "enter")
	wantOnScreen(t, m, "Local changes are in the way", "Stash and switch")
	fits(t, m)
	keys(t, m, "y")
	if got := gitIn(t, root, "branch", "--show-current"); got != "main" {
		t.Fatalf("on %s: %s", got, shown(m))
	}
	if got := gitIn(t, root, "stash", "list"); !strings.Contains(got, "before switching to main") {
		t.Fatalf("stash: %s", got)
	}
}

func TestGitHistory(t *testing.T) {
	m, root := gitRepoSetup(t)
	write(t, root, "notes.txt", "one\n2\n")
	gitIn(t, root, "commit", "-q", "-am", "second commit")
	openedGit(t, m, gitHistory)
	wantOnScreen(t, m, "second commit", "first commit", "1 file(s)", "notes.txt")
	fits(t, m)
	keys(t, m, "enter")
	wantOnScreen(t, m, "- two", "+ 2")
	fits(t, m)
	keys(t, m, "esc")
	wantOnScreen(t, m, "first commit")

	keys(t, m, "v")
	wantOnScreen(t, m, "Revert ", "Makes a new commit that undoes this one.")
	keys(t, m, "y")
	if got := gitIn(t, root, "log", "-1", "--format=%s"); !strings.HasPrefix(got, "Revert") {
		t.Fatalf("log: %s", got)
	}

	s := m.screen.(*gitScreen)
	s.list.at = len(s.log) - 1
	s.showAtCursor()
	gitWait(t, m)
	keys(t, m, "R")
	wantOnScreen(t, m, "Reset work to", "Commits leaving work (2):", "← only here", "No file on disk is changed.")
	fits(t, m)
	write(t, root, "notes.txt", "uncommitted\n")
	keys(t, m, "n", "r", "R", "h")
	wantOnScreen(t, m, "Uncommitted work lost for good (1 files):", "Reset --hard")
	keys(t, m, "n")
	if b, _ := os.ReadFile(filepath.Join(root, "notes.txt")); string(b) != "uncommitted\n" {
		t.Fatalf("reset without yes: %q", b)
	}
}

func TestGitStashes(t *testing.T) {
	m, root := gitRepoSetup(t)
	write(t, root, "notes.txt", "aside\n")
	openedGit(t, m, gitChanges)
	keys(t, m, "S")
	wantOnScreen(t, m, "Stash changes", "untracked files included", "WIP on work", "notes.txt")
	fits(t, m)
	keys(t, m, "enter")
	if porcelain(t, root) != "" || gitIn(t, root, "stash", "list") == "" {
		t.Fatalf("not stashed:\n%s", shown(m))
	}
	keys(t, m, "4")
	wantOnScreen(t, m, "WIP on work", "notes.txt")
	fits(t, m)
	keys(t, m, "d")
	wantOnScreen(t, m, "Drop this stash?", "deleted:", "notes.txt")
	keys(t, m, "n", "o")
	if got := porcelain(t, root); !strings.Contains(got, "notes.txt") {
		t.Fatalf("not popped: %s", got)
	}
}

func TestGitConflictAbort(t *testing.T) {
	m, root := gitRepoSetup(t)
	write(t, root, "notes.txt", "ours\n")
	gitIn(t, root, "commit", "-q", "-am", "ours")
	gitIn(t, root, "switch", "-q", "-c", "theirs", "main")
	write(t, root, "notes.txt", "theirs\n")
	gitIn(t, root, "commit", "-q", "-am", "theirs")
	gitIn(t, root, "switch", "-q", "work")
	cmd := exec.Command("git", "merge", "theirs")
	cmd.Dir = root
	if cmd.Run() == nil {
		t.Fatal("no conflict")
	}
	openedGit(t, m, gitChanges)
	wantOnScreen(t, m, "A merge is in progress.", "CONFLICTS (1)", "Abort merge")
	fits(t, m)
	keys(t, m, "c", "x", "ctrl+s")
	wantOnScreen(t, m, "Resolve the conflicts and stage the files first.")
	keys(t, m, "esc", "A")
	wantOnScreen(t, m, "Abort the merge?", "resolutions made so far are lost.")
	keys(t, m, "y")
	if porcelain(t, root) != "" {
		t.Fatalf("not aborted:\n%s", shown(m))
	}
}

func TestGitInit(t *testing.T) {
	isolateGit(t)
	for _, v := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+v+"_NAME", "Tester")
		t.Setenv("GIT_"+v+"_EMAIL", "tester@example.com")
	}
	m, root := setup(t)
	write(t, root, ".env", "K=v\n")
	openedGit(t, m, gitChanges)
	wantOnScreen(t, m, "not in a Git repository", "Initialise repository")
	fits(t, m)
	keys(t, m, "i")
	wantOnScreen(t, m, "Initialise a Git repository", "Add a .gitignore", "Make a first commit", "health.yml")
	fits(t, m)
	keys(t, m, "enter")
	wantOnScreen(t, m, "Repository created, with a first commit.")
	if got := gitIn(t, root, "ls-files"); !strings.Contains(got, "health.yml") || strings.Contains(got, ".env\n") || strings.HasPrefix(got, ".env\n") {
		t.Fatalf("committed: %s", got)
	}
}

func TestGitConnect(t *testing.T) {
	isolateGit(t)
	bare := t.TempDir()
	gitIn(t, bare, "init", "-q", "--bare", "-b", "main")
	m, root := setup(t)
	openedGit(t, m, gitChanges)
	keys(t, m, "u", bare, "enter")
	wantOnScreen(t, m, "Connected. The remote is empty: commit, then push.")
	if got := gitIn(t, root, "remote", "get-url", "origin"); got != bare {
		t.Fatalf("origin: %s", got)
	}
}

func TestGitMouseAndPalette(t *testing.T) {
	m, root := gitRepoSetup(t)
	write(t, root, "notes.txt", "changed\n")
	found := false
	for _, c := range m.commands() {
		found = found || c.title == "Git: Show Changes"
	}
	if !found {
		t.Fatal("no palette entry")
	}
	click(t, m, "git", 1, 0)
	gitWait(t, m)
	click(t, m, "gitb:stage", 1, 0)
	gitWait(t, m)
	if got := porcelain(t, root); !strings.Contains(got, "M  notes.txt") {
		t.Fatalf("not staged: %s", got)
	}
	click(t, m, "gitt1", 1, 0)
	gitWait(t, m)
	wantOnScreen(t, m, "first commit")
	click(t, m, "gitb:close", 1, 0)
	if m.screen != nil {
		t.Fatal("still open")
	}
}
