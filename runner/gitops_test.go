package runner

// Everything here happens in temporary repositories, with a local bare one as the remote.

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type gitFixture struct {
	t      *testing.T
	dir    string // working copy
	remote string // bare
	repo   *GitRepo
}

func isolateGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	os.WriteFile(cfg, []byte("[user]\n\tname = T\n\temail = t@example.com\n[init]\n\tdefaultBranch = main\n"), 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

func (f *gitFixture) git(dir string, args ...string) string {
	f.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return string(out)
}

func (f *gitFixture) write(name, content string) {
	f.t.Helper()
	p := filepath.Join(f.dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *gitFixture) read(name string) string {
	b, err := os.ReadFile(filepath.Join(f.dir, filepath.FromSlash(name)))
	if err != nil {
		return "<" + err.Error() + ">"
	}
	return string(b)
}

func (f *gitFixture) status() GitStatus {
	f.t.Helper()
	s, err := f.repo.Status(context.Background())
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

func (f *gitFixture) ok(err error) {
	f.t.Helper()
	if err != nil {
		f.t.Fatal(err)
	}
}

// newGitFixture is a repository with the collection in col/, pushed to a bare remote.
func newGitFixture(t *testing.T) *gitFixture {
	t.Helper()
	isolateGit(t)
	f := &gitFixture{t: t, dir: t.TempDir(), remote: t.TempDir()}
	f.git(f.remote, "init", "-q", "--bare")
	f.git(f.dir, "init", "-q")
	f.write("col/a.yml", "one\ntwo\n")
	f.write("col/b.yml", "bee\n")
	f.write("outside.txt", "out\n")
	f.git(f.dir, "add", ".")
	f.git(f.dir, "commit", "-qm", "first")
	f.git(f.dir, "remote", "add", "origin", f.remote)
	f.git(f.dir, "push", "-q", "-u", "origin", "main")
	repo, err := FindGit(context.Background(), filepath.Join(f.dir, "col"))
	if err != nil || repo == nil {
		t.Fatal("not found", err)
	}
	f.repo = repo
	return f
}

func TestFindGit(t *testing.T) {
	f := newGitFixture(t)
	if f.repo.Prefix != "col/" || !f.repo.InCollection("col/a.yml") || f.repo.InCollection("outside.txt") {
		t.Fatalf("prefix %q", f.repo.Prefix)
	}
	if r, err := FindGit(context.Background(), t.TempDir()); r != nil || err != nil {
		t.Fatal(r, err)
	}
	if r, err := FindGit(context.Background(), filepath.Join(f.dir, "col", "gone")); r == nil || err != nil {
		t.Fatal("a missing folder should still find its repository", err)
	}
}

func TestGitStatusStageCommitDiscard(t *testing.T) {
	f := newGitFixture(t)
	ctx := context.Background()
	f.write("col/a.yml", "one\nTWO\n")
	f.write("col/new [1].yml", "n\n")
	f.write("col/new 1.yml", "other\n") // must not be caught by the brackets above
	f.git(f.dir, "mv", "col/b.yml", "col/c.yml")

	s := f.status()
	if s.Branch != "main" || s.Upstream != "origin/main" || len(s.Files) != 4 {
		t.Fatalf("%+v", s)
	}
	find := func(p string) GitFile {
		s := f.status()
		i := slices.IndexFunc(s.Files, func(g GitFile) bool { return g.Path == p })
		if i < 0 {
			t.Fatalf("no %s in %+v", p, s.Files)
		}
		return s.Files[i]
	}
	if r := find("col/c.yml"); r.Index != 'R' || r.Orig != "col/b.yml" || !r.Staged() || r.Unstaged() {
		t.Fatalf("rename %+v", r)
	}
	f.ok(f.repo.Stage(ctx, []string{"col/new [1].yml"}))
	if find("col/new [1].yml").Index != 'A' || !find("col/new 1.yml").Untracked {
		t.Fatal("staging took the wrong file")
	}
	f.ok(f.repo.Unstage(ctx, []string{"col/c.yml", "col/b.yml", "col/new [1].yml"}))
	if !find("col/c.yml").Untracked || find("col/b.yml").Work != 'D' {
		t.Fatalf("unstaged rename: %+v", f.status().Files)
	}
	f.ok(f.repo.Discard(ctx, []string{"col/b.yml", "col/a.yml"}, []string{"col/c.yml", "col/new [1].yml"}))
	if f.read("col/a.yml") != "one\ntwo\n" || f.read("col/new 1.yml") != "other\n" || !strings.HasPrefix(f.read("col/c.yml"), "<") {
		t.Fatal("discard", f.status().Files)
	}

	f.write("col/a.yml", "one\nTWO\n")
	f.ok(f.repo.Stage(ctx, []string{"col/a.yml"}))
	if err := f.repo.Commit(ctx, " "); err == nil {
		t.Fatal("empty message")
	}
	f.ok(f.repo.Commit(ctx, "# not a comment\n\nbody"))
	log, err := f.repo.Log(ctx, false, 10)
	f.ok(err)
	if len(log) != 2 || log[0].Subject != "# not a comment" || !log[0].Unpushed || log[1].Unpushed {
		t.Fatalf("%+v", log)
	}
	if m, _ := f.repo.CommitMessage(ctx, log[0].ID); !strings.HasSuffix(m, "body") {
		t.Fatal(m)
	}
	files, err := f.repo.CommitChanges(ctx, log[0])
	f.ok(err)
	if len(files) != 1 || files[0].Path != "col/a.yml" || files[0].Status != 'M' {
		t.Fatalf("%+v", files)
	}
	old, err := f.repo.Blob(ctx, files[0].Old, "col/a.yml")
	f.ok(err)
	if string(old.Data) != "one\ntwo\n" {
		t.Fatalf("%q", old.Data)
	}
	root, err := f.repo.CommitChanges(ctx, log[1])
	f.ok(err)
	if len(root) != 3 || root[0].Status != 'A' || root[0].Old != "" {
		t.Fatalf("root commit: %+v", root)
	}
	if gone, err := f.repo.Blob(ctx, "HEAD", "col/nope"); err != nil || gone.Exists {
		t.Fatal(gone, err)
	}
}

func TestGitBranches(t *testing.T) {
	f := newGitFixture(t)
	ctx := context.Background()
	for _, bad := range []string{"", "-f", "a b", "a..b", "HEAD"} {
		if f.repo.CreateBranch(ctx, bad, "") == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	f.ok(f.repo.CreateBranch(ctx, "feature/x", ""))
	f.write("col/a.yml", "on the branch\n")
	f.ok(f.repo.Stage(ctx, []string{"col/a.yml"}))
	f.ok(f.repo.Commit(ctx, "only here"))

	lost, err := f.repo.LostWithBranch(ctx, "feature/x")
	f.ok(err)
	if len(lost) != 1 || !strings.HasSuffix(lost[0], "only here") {
		t.Fatal(lost)
	}
	f.ok(f.repo.Switch(ctx, "main"))
	f.write("col/a.yml", "uncommitted\n")
	err = f.repo.Switch(ctx, "feature/x")
	if !InTheWay(err) {
		t.Fatal("expected local changes to be in the way:", err)
	}
	if f.read("col/a.yml") != "uncommitted\n" {
		t.Fatal("changes were lost")
	}
	f.ok(f.repo.StashPush(ctx, "aside"))
	f.ok(f.repo.Switch(ctx, "feature/x"))
	f.ok(f.repo.Switch(ctx, "main"))

	stashes, err := f.repo.Stashes(ctx)
	f.ok(err)
	if len(stashes) != 1 || !strings.Contains(stashes[0].Message, "aside") {
		t.Fatalf("%+v", stashes)
	}
	f.ok(f.repo.StashPop(ctx, stashes[0]))
	if f.read("col/a.yml") != "uncommitted\n" || f.status().Stashes != 0 {
		t.Fatal("pop")
	}
	if f.repo.StashDrop(ctx, stashes[0]) == nil {
		t.Fatal("dropped a stash that is gone")
	}
	f.write("col/untracked.yml", "u\n")
	f.ok(f.repo.StashPush(ctx, "with untracked"))
	stashes, _ = f.repo.Stashes(ctx)
	files, err := f.repo.StashChanges(ctx, stashes[0])
	f.ok(err)
	if len(files) != 2 || files[1].Path != "col/untracked.yml" || files[1].Status != 'A' {
		t.Fatalf("%+v", files)
	}
	f.ok(f.repo.StashDrop(ctx, stashes[0]))

	f.ok(f.repo.DeleteBranch(ctx, "feature/x"))
	list, err := f.repo.Branches(ctx)
	f.ok(err)
	if len(list) != 2 || !list[0].Current || list[0].Name != "main" || !list[1].Remote || list[1].Name != "origin/main" {
		t.Fatalf("%+v", list)
	}

	log, _ := f.repo.Log(ctx, false, 1)
	f.ok(f.repo.Detach(ctx, log[0].ID))
	if s := f.status(); !s.Detached() {
		t.Fatalf("%+v", s)
	}
}

func TestGitPushPull(t *testing.T) {
	f := newGitFixture(t)
	ctx := context.Background()

	// A branch made from origin/main must be pushed under its own name, not onto main.
	f.git(f.dir, "switch", "-q", "-c", "topic", "--track", "origin/main")
	f.write("col/a.yml", "topic\n")
	f.git(f.dir, "commit", "-qam", "topic")
	_, target, set, err := f.repo.PushTarget(ctx, "topic")
	f.ok(err)
	if target != "topic" || !set {
		t.Fatal(target, set)
	}
	f.ok(f.repo.Push(ctx, "topic"))
	if s := f.status(); s.Upstream != "origin/topic" || s.Ahead != 0 {
		t.Fatalf("%+v", s)
	}
	if got := f.git(f.remote, "log", "-1", "--format=%s", "main"); strings.TrimSpace(got) != "first" {
		t.Fatal("main was pushed to:", got)
	}

	// Another clone moves topic on.
	other := &gitFixture{t: t, dir: filepath.Join(t.TempDir(), "o")}
	f.git(f.dir, "clone", "-q", "-b", "topic", f.remote, other.dir)
	other.write("col/b.yml", "from elsewhere\n")
	other.git(other.dir, "commit", "-qam", "theirs")
	other.git(other.dir, "push", "-q")

	f.ok(f.repo.Fetch(ctx))
	if s := f.status(); s.Behind != 1 {
		t.Fatalf("%+v", s)
	}
	f.ok(f.repo.FastForward(ctx))
	if f.read("col/b.yml") != "from elsewhere\n" {
		t.Fatal("not pulled")
	}

	// Diverged: neither a pull nor a push may rewrite anything.
	other.write("col/b.yml", "again\n")
	other.git(other.dir, "commit", "-qam", "theirs 2")
	other.git(other.dir, "push", "-q")
	f.write("col/a.yml", "mine\n")
	f.git(f.dir, "commit", "-qam", "mine")
	if err := f.repo.Push(ctx, "topic"); err == nil {
		t.Fatal("pushed over someone's commit")
	}
	f.ok(f.repo.Fetch(ctx))
	if err := f.repo.FastForward(ctx); err == nil {
		t.Fatal("merged")
	} else if !strings.Contains(err.Error(), "fast-forward") && !strings.Contains(err.Error(), "iverg") {
		t.Log("the UI recognises divergence by these words; got:", err)
		t.Fail()
	}
	if got := f.git(f.remote, "log", "-1", "--format=%s", "topic"); strings.TrimSpace(got) != "theirs 2" {
		t.Fatal(got)
	}
	if b := f.repo.DefaultBranch(ctx, "origin"); b != "main" {
		t.Fatal(b)
	}
}

func TestGitResetRevert(t *testing.T) {
	f := newGitFixture(t)
	ctx := context.Background()
	first := f.status().Head
	f.write("col/a.yml", "second\n")
	f.write("col/added.yml", "tracked in second\n")
	f.git(f.dir, "add", ".")
	f.git(f.dir, "commit", "-qm", "second")
	second := f.status().Head
	f.write("col/b.yml", "dirty\n")

	loss, err := f.repo.WouldReset(ctx, first, "main")
	f.ok(err)
	if len(loss.Leaving) != 1 || len(loss.Orphaned) != 1 || !slices.Equal(loss.Overwritten, []string{"col/b.yml"}) {
		t.Fatalf("%+v", loss)
	}
	f.ok(f.repo.Reset(ctx, "soft", first))
	if f.read("col/a.yml") != "second\n" {
		t.Fatal("soft changed a file")
	}
	f.ok(f.repo.Reset(ctx, "hard", second))
	if f.read("col/b.yml") != "bee\n" {
		t.Fatal("hard kept changes")
	}

	// Going forward again overwrites an untracked file the target tracks: it must be listed.
	f.ok(f.repo.Reset(ctx, "hard", first))
	f.write("col/added.yml", "mine, untracked\n")
	loss, err = f.repo.WouldReset(ctx, second, "main")
	f.ok(err)
	if !slices.Contains(loss.Overwritten, "col/added.yml") || len(loss.Leaving) != 0 {
		t.Fatalf("%+v", loss)
	}
	os.Remove(filepath.Join(f.dir, "col", "added.yml"))
	f.ok(f.repo.Reset(ctx, "hard", second))

	f.write("col/a.yml", "third\n")
	f.git(f.dir, "commit", "-qam", "third")
	log, _ := f.repo.Log(ctx, false, 5)
	if err := f.repo.Revert(ctx, log[1]); err == nil {
		t.Fatal("expected a conflict")
	}
	if s := f.status(); s.State != "revert" || !slices.ContainsFunc(s.Files, func(g GitFile) bool { return g.Conflict }) {
		t.Fatalf("%+v", s)
	}
	f.ok(f.repo.Abort(ctx, "revert"))
	f.ok(f.repo.Revert(ctx, log[0]))
	if f.read("col/a.yml") != "second\n" {
		t.Fatal("revert")
	}
}

func TestGitExclusive(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	held, release := make(chan struct{}), make(chan struct{})
	go GitExclusive(context.Background(), func() error {
		close(held)
		<-release
		return nil
	})
	<-held
	cancel()
	if err := GitExclusive(ctx, func() error { t.Error("ran alongside"); return nil }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	close(release)
}

func TestGitErrorsHideCredentials(t *testing.T) {
	f := newGitFixture(t)
	f.git(f.dir, "remote", "set-url", "origin", "http://user:s3cr3t@127.0.0.1:1/x.git")
	err := f.repo.Fetch(context.Background())
	if err == nil || strings.Contains(err.Error(), "s3cr3t") {
		t.Fatal(err)
	}
	if s := f.status(); s.Remotes[0].URL != "http://127.0.0.1:1/x.git" {
		t.Fatal(s.Remotes)
	}
	if got := ScrubGit("fatal: https://x-access-token:ghp_abc@github.com/o/r failed"); got != "fatal: https://github.com/o/r failed" {
		t.Fatal(got)
	}
}

func TestParseRemoteAndCompareURL(t *testing.T) {
	for remote, want := range map[string]string{
		"git@github.com:o/r.git":                "https://github.com/o/r/compare/main...feat/x%23?expand=1",
		"https://github.com/o/r":                "https://github.com/o/r/compare/main...feat/x%23?expand=1",
		"ssh://git@github.com:22/o/r.git":       "https://github.com/o/r/compare/main...feat/x%23?expand=1",
		"https://gitlab.example.com/g/s/r.git":  "https://gitlab.example.com/g/s/r/-/merge_requests/new?merge_request%5Bsource_branch%5D=feat%2Fx%23&merge_request%5Btarget_branch%5D=main",
		"git@bitbucket.org:w/r.git":             "https://bitbucket.org/w/r/pull-requests/new?dest=main&source=feat%2Fx%23",
		"git@git.example.com:team/r.git":        "",
		`C:\repos\bare.git`:                     "no",
		"C:/repos/bare.git":                     "no",
		"/srv/git/bare.git":                     "no",
		"file:///srv/git/o/bare.git":            "no",
		"https://github.com/only-one-component": "no",
	} {
		w, ok := ParseRemote(remote)
		got := "no"
		if ok {
			got = w.CompareURL("main", "feat/x#")
		}
		if got != want {
			t.Errorf("%s: %q, want %q", remote, got, want)
		}
	}
}

func TestParseBruno(t *testing.T) {
	if _, err := LocateCLI(BruBin()); err != nil {
		t.Skip("bru CLI not available:", err)
	}
	e := NewEngine(BruBin())
	defer e.Close()
	docs, err := e.ParseBruno([]BrunoFile{
		{"request", "yml", "info:\r\n  name: R\r\n  type: http\r\nhttp:\r\n  method: GET\r\n  url: x\r\n"},
		{"request", "bru", "meta {\n  name: B\n}\n\nget {\n  url: y\n}\n"},
		{"environment", "yml", "name: local\nvariables:\n  - name: a\n    value: b\n"},
		{"folder", "yml", "info:\n  name: F\n  type: folder\n"},
		{"collection", "yml", "opencollection: 1.0.0\ninfo:\n  name: C\n"},
		{"request", "yml", "<<<<<<< HEAD\n"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 6 || docs[0].Doc["name"] != "R" || docs[1].Doc["name"] != "B" || docs[2].Doc["variables"] == nil ||
		docs[3].Doc["meta"] == nil || docs[4].Doc["collectionRoot"] == nil || docs[5].Error == "" {
		t.Fatalf("%+v", docs)
	}
}
