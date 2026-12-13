package ui

// The Git button without a repository, and without git.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gioui.org/io/pointer"
)

// newSetupHarness opens a copy of the sample collection that is in no repository.
func newSetupHarness(t *testing.T) (*harness, string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	os.WriteFile(cfg, []byte("[user]\n\tname = Tester\n\temail = t@example.com\n"), 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := filepath.Join(t.TempDir(), "col")
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("..", "..", "internal", "testdata", "sample-api"))); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(dir, ".gitignore"))
	os.WriteFile(filepath.Join(dir, ".env"), []byte("API_KEY=topsecret\n"), 0o644)
	h := newHarness(t)
	h.u.Open(dir)
	h.gitSettle()
	if h.u.git.repo != nil {
		t.Skip("the temporary directory is inside a repository")
	}
	return h, dir
}

func (h *harness) gitSettle() {
	h.frame()
	h.u.gitWait()
	h.frame()
}

func (h *harness) gitEntries() string {
	var out []string
	for _, c := range h.u.commands() {
		if strings.HasPrefix(c.title, "Git:") {
			out = append(out, c.title)
		}
	}
	return strings.Join(out, ",")
}

func gitOutput(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return string(out)
}

func TestGitSetupInit(t *testing.T) {
	h, dir := newSetupHarness(t)
	u := h.u
	if got := h.gitEntries(); got != "Git: Set Up Repository…" {
		t.Error(got)
	}
	h.click(447, 24, pointer.ButtonPrimary)
	h.gitSettle()
	if !u.gitShown() {
		t.Fatal("the button did not open the setup screen")
	}
	h.shot(t, "git-setup")

	u.gitInitDialog()
	h.gitSettle()
	if u.modal == nil || u.modal.title != "Initialise a Git repository" || !strings.Contains(u.modal.message, dir) {
		t.Fatalf("%+v %q", u.modal, u.git.err)
	}
	h.shot(t, "git-setup-init")
	u.submitModal()
	h.gitSettle()
	if u.git.repo == nil || u.git.status.Branch != "main" || len(u.git.status.Files) != 0 || !u.gitShown() {
		t.Fatalf("%q %+v", u.git.err, u.git.status)
	}
	if got := gitOutput(t, dir, "ls-files"); strings.Contains(got, "\n.env\n") || strings.HasPrefix(got, ".env\n") || !strings.Contains(got, ".gitignore") {
		t.Fatal(got)
	}
	h.shot(t, "git-setup-done")
}

func TestGitSetupConnect(t *testing.T) {
	h, dir := newSetupHarness(t)
	u := h.u
	// The remote has the collection, one file of it changed.
	work, remote := t.TempDir(), t.TempDir()
	if err := os.CopyFS(work, os.DirFS(filepath.Join("..", "..", "internal", "testdata", "sample-api"))); err != nil {
		t.Fatal(err)
	}
	theirs, _ := os.ReadFile(filepath.Join(work, "health.yml"))
	os.WriteFile(filepath.Join(work, "health.yml"), append(theirs, "docs: theirs\n"...), 0o644)
	os.WriteFile(filepath.Join(work, "NOTES.md"), []byte("notes\n"), 0o644)
	gitOutput(t, remote, "init", "-q", "--bare")
	gitOutput(t, work, "init", "-q")
	gitOutput(t, work, "add", ".")
	gitOutput(t, work, "commit", "-qm", "theirs")
	gitOutput(t, work, "push", "-q", remote, "HEAD:refs/heads/main")

	u.openGit(gitChanges)
	h.gitSettle()
	connect := func(url string) {
		u.git.setup.url.SetText(url)
		u.gitConnect()
		h.gitSettle()
	}
	connect(filepath.Join(work, "nope"))
	if u.git.repo != nil || u.git.err == "" {
		t.Fatalf("%q", u.git.err)
	}
	h.shot(t, "git-setup-bad-url")

	connect(remote)
	if u.modal == nil || u.modal.title != "These files are in the way" || u.git.repo != nil {
		t.Fatalf("%+v %q", u.modal, u.git.err)
	}
	h.shot(t, "git-setup-conflict")
	if _, err := os.Stat(filepath.Join(dir, "NOTES.md")); err == nil {
		t.Fatal("the folder was changed")
	}
	if m, _ := filepath.Glob(filepath.Join(dir, ".git*")); len(m) != 0 {
		t.Fatal(m)
	}
	u.modal = nil

	os.WriteFile(filepath.Join(dir, "health.yml"), append(theirs, "docs: theirs\n"...), 0o644)
	connect(remote)
	if u.git.repo == nil || u.git.status.Upstream != "origin/main" || u.git.err != "" {
		t.Fatalf("%q %+v", u.git.err, u.git.status)
	}
	if _, err := os.Stat(filepath.Join(dir, "NOTES.md")); err != nil {
		t.Fatal(err)
	}
	h.shot(t, "git-setup-connected")
}

func TestGitMissing(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	h := newHarness(t)
	u := h.u
	h.gitSettle()
	if !u.git.probed || !u.git.missing {
		t.Fatal("git was found")
	}
	if got := h.gitEntries(); got != "" {
		t.Error(got)
	}
	h.click(447, 24, pointer.ButtonPrimary)
	h.gitSettle()
	if u.gitShown() || u.git.shown {
		t.Fatal("the button is not inert")
	}
	h.move(447, 24)
	if !u.git.tipShown {
		t.Fatal("no tooltip")
	}
	h.shot(t, "git-missing")
}
