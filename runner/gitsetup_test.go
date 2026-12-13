package runner

// Setting up a repository in temporary folders, with local bare remotes and loopback servers.

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// snapshot is every file and folder below dir, .git included.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == dir {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		switch {
		case d.IsDir():
			out[rel+"/"] = ""
		case d.Type()&fs.ModeSymlink != 0:
			out[rel], _ = os.Readlink(p)
		default:
			b, err := os.ReadFile(p)
			out[rel] = string(b)
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func fillDir(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// bareRemote is a bare repository holding the files on main, or nothing.
func bareRemote(t *testing.T, files map[string]string) string {
	t.Helper()
	g := &gitFixture{t: t}
	remote, work := t.TempDir(), t.TempDir()
	g.git(remote, "init", "-q", "--bare")
	if len(files) == 0 {
		return remote
	}
	g.git(work, "init", "-q")
	fillDir(t, work, files)
	g.git(work, "add", "-f", ".")
	g.git(work, "commit", "-qm", "theirs")
	g.git(work, "push", "-q", remote, "HEAD:refs/heads/main")
	g.git(remote, "symbolic-ref", "HEAD", "refs/heads/main")
	return remote
}

func open(t *testing.T, dir string) (*gitFixture, GitStatus) {
	t.Helper()
	repo, err := FindGit(context.Background(), dir)
	if err != nil || repo == nil {
		t.Fatal("no repository", err)
	}
	f := &gitFixture{t: t, dir: dir, repo: repo}
	return f, f.status()
}

func changed(s GitStatus) []string {
	var out []string
	for _, f := range s.Files {
		out = append(out, f.Path)
	}
	return out
}

func TestGitInit(t *testing.T) {
	isolateGit(t)
	ctx := context.Background()
	dir := t.TempDir()
	fillDir(t, dir, map[string]string{"bruno.json": "{}", "a b/[x].yml": "x", ".env": "S=1", "envs/prod.env": "S=2",
		".env.example": "S=", "node_modules/m/i.js": "m"})
	before := snapshot(t, dir)
	plan, err := PlanGitInit(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{".gitignore", ".env.example", "a b/[x].yml", "bruno.json"}
	if plan.HasIgnore || plan.NoCommit != "" || !slices.Equal(plan.With, want) || !slices.Contains(plan.Without, "node_modules/m/i.js") {
		t.Fatalf("%+v", plan)
	}
	slices.Sort(plan.LeftOut)
	if !slices.Equal(plan.LeftOut, []string{".env", "envs/prod.env"}) {
		t.Fatalf("%+v", plan.LeftOut)
	}
	if !maps.Equal(before, snapshot(t, dir)) {
		t.Fatal("planning wrote into the folder")
	}

	done, err := GitInit(ctx, dir, true, plan.With)
	if err != nil {
		t.Fatal(err)
	}
	f, s := open(t, dir)
	if done.Excluded || s.Branch != "main" || s.Head == "" || len(s.Files) != 0 {
		t.Fatalf("%+v %v", done, changed(s))
	}
	if got := f.git(dir, "ls-files"); strings.Contains(got, "prod.env") || strings.Contains(got, "\n.env\n") || !strings.Contains(got, "bruno.json") {
		t.Fatal(got)
	}
	if m, _ := filepath.Glob(filepath.Join(dir, ".git-brugo-*")); len(m) != 0 {
		t.Fatal(m)
	}
	if _, err := GitInit(ctx, dir, true, nil); err == nil {
		t.Fatal("initialised over a .git")
	}

	// A .gitignore that is there stays, and .env is kept out without touching it.
	dir = t.TempDir()
	fillDir(t, dir, map[string]string{".gitignore": "*.log\n", ".env": "S=1", "x.log": "l"})
	done, err = GitInit(ctx, dir, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, s = open(t, dir)
	if b := snapshot(t, dir)[".gitignore"]; b != "*.log\n" || !done.Excluded || s.Head != "" || !slices.Equal(changed(s), []string{".gitignore"}) {
		t.Fatalf("%q %+v %v", b, done, changed(s))
	}
}

func TestGitInitFailureLeavesNothing(t *testing.T) {
	isolateGit(t)
	cfg := filepath.Join(t.TempDir(), "nobody")
	os.WriteFile(cfg, []byte("[user]\n\tuseConfigOnly = true\n"), 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	for _, v := range []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL", "EMAIL"} {
		t.Setenv(v, "") // restored afterwards
		os.Unsetenv(v)
	}
	dir := t.TempDir()
	fillDir(t, dir, map[string]string{"bruno.json": "{}"})
	before := snapshot(t, dir)
	plan, err := PlanGitInit(context.Background(), dir)
	if err != nil || plan.NoCommit == "" {
		t.Fatal(err, plan)
	}
	if _, err := GitInit(context.Background(), dir, true, plan.With); err == nil {
		t.Fatal("committed as nobody")
	}
	if !maps.Equal(before, snapshot(t, dir)) {
		t.Fatal(snapshot(t, dir))
	}
}

func TestGitConnect(t *testing.T) {
	isolateGit(t)
	ctx := context.Background()
	remote := bareRemote(t, map[string]string{"bruno.json": "{}", "same.yml": "same\n", "sub/theirs.yml": "t\n", "deep/er/f": "f\n"})
	dir := t.TempDir()
	fillDir(t, dir, map[string]string{"same.yml": "same\n", "mine.yml": "m\n", "sub/mine.yml": "m\n", ".env": "S=1"})
	done, err := GitConnect(ctx, dir, remote)
	if err != nil {
		t.Fatal(err)
	}
	f, s := open(t, dir)
	got := snapshot(t, dir)
	if done.Branch != "main" || !done.Excluded || s.Branch != "main" || s.Upstream != "origin/main" || s.Ahead+s.Behind != 0 ||
		got[filepath.Join("sub", "theirs.yml")] != "t\n" || got[filepath.Join("deep", "er", "f")] != "f\n" || got["mine.yml"] != "m\n" {
		t.Fatalf("%+v %+v %v", done, s, got)
	}
	if c := changed(s); !slices.Equal(c, []string{"mine.yml", "sub/mine.yml"}) {
		t.Fatal(c)
	}
	f.ok(f.repo.Fetch(ctx))

	// Anything that differs stops it all, and the folder is left exactly as it was.
	dir = t.TempDir()
	fillDir(t, dir, map[string]string{"same.yml": "mine\n", "sub": "a file where their folder goes",
		"bruno.json/x": "a folder where their file goes", "mine.yml": "m\n"})
	before := snapshot(t, dir)
	_, err = GitConnect(ctx, dir, remote)
	var conflict *GitConflictError
	if !errors.As(err, &conflict) || !slices.Equal(conflict.Paths, []string{"bruno.json", "same.yml", "sub"}) {
		t.Fatal(err, conflict)
	}
	if !maps.Equal(before, snapshot(t, dir)) {
		t.Fatal(snapshot(t, dir))
	}

	// A link on the way is not written through.
	dir = t.TempDir()
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, filepath.Join(dir, "sub")); err == nil {
		if _, err = GitConnect(ctx, dir, remote); !errors.As(err, &conflict) || !slices.Equal(conflict.Paths, []string{"sub"}) {
			t.Fatal(err)
		}
		if len(snapshot(t, elsewhere)) != 0 || len(snapshot(t, dir)) != 1 {
			t.Fatal(snapshot(t, dir))
		}
	}
}

func TestGitConnectEmptyRemoteAndFailures(t *testing.T) {
	isolateGit(t)
	ctx := context.Background()
	dir := t.TempDir()
	fillDir(t, dir, map[string]string{"bruno.json": "{}"})
	done, err := GitConnect(ctx, dir, bareRemote(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	_, s := open(t, dir)
	if done.Branch != "" || s.Branch != "main" || s.Head != "" || len(s.Remotes) != 1 || !slices.Equal(changed(s), []string{"bruno.json"}) {
		t.Fatalf("%+v %+v", done, s)
	}

	// No askpass program may pop up, and no proxy may stand between us and the loopback server.
	t.Setenv("GIT_ASKPASS", "")
	t.Setenv("SSH_ASKPASS", "")
	t.Setenv("NO_PROXY", "127.0.0.1")
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer auth.Close()
	asked, release := make(chan struct{}, 1), make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		select {
		case asked <- struct{}{}:
		default:
		}
		<-release
	}))
	defer slow.Close()
	defer close(release)

	dir = t.TempDir()
	fillDir(t, dir, map[string]string{"bruno.json": "{}"})
	before := snapshot(t, dir)
	for url, want := range map[string]string{
		filepath.Join(t.TempDir(), "nope"): "does not appear to be a git repository",
		auth.URL + "/x.git":                "could not read Username",
		"--upload-pack=x":                  "can't start with",
		"":                                 "enter the repository URL",
	} {
		_, err := GitConnect(ctx, dir, url)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", url, err)
		}
		if !maps.Equal(before, snapshot(t, dir)) {
			t.Fatalf("%q left %v", url, snapshot(t, dir))
		}
	}

	cancelled, cancel := context.WithCancel(ctx)
	go func() {
		<-asked
		cancel()
	}()
	start := time.Now()
	if _, err := GitConnect(cancelled, dir, slow.URL+"/x.git"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if time.Since(start) > 30*time.Second || !maps.Equal(before, snapshot(t, dir)) {
		t.Fatal("cancel:", time.Since(start), snapshot(t, dir))
	}
}
