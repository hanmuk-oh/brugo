package runner

// Making a repository out of a folder that has none. It is built aside, in a hidden folder
// inside the target, and becomes its .git only when everything has worked, so a failure or a
// cancel leaves the folder as it was. No existing file is ever written to or removed.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// GitInstalled reports whether git is on PATH.
func GitInstalled() bool {
	_, err := exec.LookPath("git")
	return err == nil
}

// GitIgnore is the .gitignore brugo offers a folder that has none.
const GitIgnore = `# Secrets
.env
.env.*
*.env
!.env.example
!.env.sample
!.env.template

# Dependencies and OS files
node_modules/
.DS_Store
Thumbs.db
`

const envIgnore = ".env\n.env.*\n*.env\n!.env.example\n!.env.sample\n!.env.template\n"

// secretFile reports whether a path is an environment file, which brugo never commits itself.
func secretFile(p string) bool {
	n := strings.ToLower(path.Base(p))
	if strings.HasSuffix(n, ".example") || strings.HasSuffix(n, ".sample") || strings.HasSuffix(n, ".template") {
		return false
	}
	return strings.HasSuffix(n, ".env") || strings.HasPrefix(n, ".env.")
}

// GitInitPlan is what initialising a repository in a folder would do.
type GitInitPlan struct {
	HasIgnore bool     // there is a .gitignore already, which stays as it is
	With      []string // the files of a first commit if brugo adds its .gitignore
	Without   []string // and if it doesn't
	LeftOut   []string // environment files, never part of it
	NoCommit  string   // why git can't commit here, "" if it can
}

// PlanGitInit looks at dir without writing anything into it.
func PlanGitInit(ctx context.Context, dir string) (GitInitPlan, error) {
	var p GitInitPlan
	_, err := os.Lstat(filepath.Join(dir, ".gitignore"))
	p.HasIgnore = err == nil
	tmp, err := os.MkdirTemp("", "brugo-git-plan-*")
	if err != nil {
		return p, err
	}
	defer os.RemoveAll(tmp)
	top := &GitRepo{Top: dir}
	if _, err := top.git(ctx, "init", "-q", tmp); err != nil {
		return p, err
	}
	list := func(extra ...string) ([]string, error) {
		args := append([]string{"--git-dir=" + filepath.Join(tmp, ".git"), "--work-tree=" + dir,
			"ls-files", "-z", "--others", "--exclude-standard"}, extra...)
		out, err := top.query(ctx, args...)
		if err != nil {
			return nil, err
		}
		var files []string
		for _, f := range strings.Split(out, "\x00") {
			switch {
			case f == "" || strings.HasSuffix(f, "/"): // a repository of its own
			case secretFile(f):
				if !slices.Contains(p.LeftOut, f) {
					p.LeftOut = append(p.LeftOut, f)
				}
			default:
				files = append(files, f)
			}
		}
		return files, nil
	}
	// The environment files are found without any excludes of ours.
	if p.Without, err = list(); err != nil {
		return p, err
	}
	if !p.HasIgnore {
		var extra []string
		for _, l := range strings.Split(GitIgnore, "\n") {
			if l != "" && !strings.HasPrefix(l, "#") {
				extra = append(extra, "--exclude="+l)
			}
		}
		if p.With, err = list(extra...); err != nil {
			return p, err
		}
		p.With = append([]string{".gitignore"}, p.With...)
	}
	for _, v := range []string{"GIT_AUTHOR_IDENT", "GIT_COMMITTER_IDENT"} {
		if _, err := top.query(ctx, "var", v); err != nil {
			p.NoCommit = `git doesn't know who you are. Set it with: git config --global user.name "Your Name" and git config --global user.email you@example.com`
		}
	}
	return p, nil
}

// asideRepo is a repository being built for dir.
type asideRepo struct {
	dir, tmp string
	top      *GitRepo
}

func newAsideRepo(ctx context.Context, dir string) (*asideRepo, error) {
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
		return nil, fmt.Errorf("%s already has a .git, which brugo leaves alone", dir)
	}
	tmp, err := os.MkdirTemp(dir, ".git-brugo-*")
	if err != nil {
		return nil, err
	}
	a := &asideRepo{dir: dir, tmp: tmp, top: &GitRepo{Top: dir}}
	if _, err := a.top.git(ctx, "init", "-q", tmp); err != nil {
		a.drop()
		return nil, err
	}
	// Not "init -b": older gits don't have it.
	if _, err := a.git(ctx, "symbolic-ref", "HEAD", "refs/heads/main"); err != nil {
		a.drop()
		return nil, err
	}
	return a, nil
}

func (a *asideRepo) drop() { _ = os.RemoveAll(a.tmp) }

func (a *asideRepo) args(args []string) []string {
	return append([]string{"--git-dir=" + filepath.Join(a.tmp, ".git"), "--work-tree=" + a.dir}, args...)
}

func (a *asideRepo) git(ctx context.Context, args ...string) (string, error) {
	return a.top.git(ctx, a.args(args)...)
}

func (a *asideRepo) feed(ctx context.Context, stdin string, args ...string) (string, error) {
	return a.top.run(ctx, gitCmd{stdin: stdin, long: true}, a.args(args)...)
}

// keepEnvOut makes sure .env stays untracked, in the repository's own exclude file if nothing
// else does. It reports whether it had to.
func (a *asideRepo) keepEnvOut(ctx context.Context) (bool, error) {
	_, err := a.git(ctx, "check-ignore", "-q", "--no-index", ".env")
	if err == nil {
		return false, nil
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	info := filepath.Join(a.tmp, ".git", "info")
	if err := os.MkdirAll(info, 0o777); err != nil {
		return false, err
	}
	f, err := os.OpenFile(filepath.Join(info, "exclude"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o666)
	if err != nil {
		return false, err
	}
	_, err = f.WriteString("\n# added by brugo\n" + envIgnore)
	return true, errors.Join(err, f.Close())
}

// keep makes the repository dir's own.
func (a *asideRepo) keep(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	to := filepath.Join(a.dir, ".git")
	if _, err := os.Lstat(to); err == nil {
		return fmt.Errorf("%s appeared meanwhile", to)
	}
	return os.Rename(filepath.Join(a.tmp, ".git"), to)
}

// GitSetupDone says what else setting up a repository did.
type GitSetupDone struct {
	Branch   string // checked out, "" if the remote had nothing
	Excluded bool   // .env was added to .git/info/exclude
}

// GitInit makes dir a repository on branch main. ignore adds GitIgnore if there is no
// .gitignore; commit, if not empty, names the files of a first commit.
func GitInit(ctx context.Context, dir string, ignore bool, commit []string) (done GitSetupDone, err error) {
	a, err := newAsideRepo(ctx, dir)
	if err != nil {
		return done, err
	}
	defer a.drop()
	if ignore {
		name := filepath.Join(dir, ".gitignore")
		f, ferr := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o666)
		switch {
		case errors.Is(ferr, fs.ErrExist):
		case ferr != nil:
			return done, ferr
		default:
			defer func() {
				if err != nil {
					_ = os.Remove(name) // ours
				}
			}()
			_, werr := f.WriteString(GitIgnore)
			if werr = errors.Join(werr, f.Close()); werr != nil {
				return done, werr
			}
		}
	}
	if len(commit) > 0 {
		var list strings.Builder
		for _, p := range commit {
			if !secretFile(p) {
				list.WriteString(p + "\x00")
			}
		}
		if _, err := a.feed(ctx, list.String(), "update-index", "--add", "-z", "--stdin"); err != nil {
			return done, err
		}
		if _, err := a.git(ctx, "commit", "-q", "-m", "Initial commit"); err != nil {
			return done, err
		}
		done.Branch = "main"
	}
	if done.Excluded, err = a.keepEnvOut(ctx); err != nil {
		return done, err
	}
	return done, a.keep(ctx)
}

// GitConflictError lists what is in the way of checking a remote out into a folder.
type GitConflictError struct{ Paths []string }

func (e *GitConflictError) Error() string {
	return fmt.Sprintf("%d file(s) here differ from the remote's, so nothing was changed", len(e.Paths))
}

// GitConnect makes dir a repository with url as origin and fetches it. The remote's default
// branch is checked out around the files already there: identical ones are taken as they are,
// and if any differs nothing at all happens (GitConflictError).
func GitConnect(ctx context.Context, dir, url string) (GitSetupDone, error) {
	var done GitSetupDone
	url = strings.TrimSpace(url)
	if err := CheckGitURL(url); err != nil {
		return done, err
	}
	a, err := newAsideRepo(ctx, dir)
	if err != nil {
		return done, err
	}
	defer a.drop()
	if _, err := a.git(ctx, "remote", "add", "origin", url); err != nil {
		return done, err
	}
	if _, err := a.git(ctx, "fetch", "--quiet", "origin"); err != nil {
		return done, err
	}
	branch, err := a.defaultBranch(ctx)
	if err != nil {
		return done, err
	}
	if branch == "" { // an empty remote
		if done.Excluded, err = a.keepEnvOut(ctx); err != nil {
			return done, err
		}
		return done, a.keep(ctx)
	}
	done.Branch = branch
	ref := "refs/remotes/origin/" + branch
	missing, err := a.compare(ctx, ref)
	if err != nil {
		return done, err
	}
	for _, args := range [][]string{
		{"read-tree", ref},
		{"update-ref", "refs/heads/" + branch, ref},
		{"symbolic-ref", "HEAD", "refs/heads/" + branch},
		{"config", "branch." + branch + ".remote", "origin"},
		{"config", "branch." + branch + ".merge", "refs/heads/" + branch},
		{"remote", "set-head", "origin", branch},
	} {
		if _, err := a.git(ctx, args...); err != nil {
			return done, err
		}
	}
	ok := false
	defer func() {
		if !ok {
			a.undo(missing)
		}
	}()
	if len(missing.files) > 0 {
		var list strings.Builder
		for _, f := range missing.files {
			list.WriteString(f.path + "\x00")
		}
		// Without -f it can't replace a file.
		if _, err := a.feed(ctx, list.String(), "checkout-index", "-u", "-z", "--stdin"); err != nil {
			return done, err
		}
	}
	if done.Excluded, err = a.keepEnvOut(ctx); err != nil {
		return done, err
	}
	// Fails when files of the folder differ only in mode, which the status then shows.
	_, _ = a.git(ctx, "update-index", "-q", "--refresh")
	if err := a.keep(ctx); err != nil {
		return done, err
	}
	ok = true
	return done, nil
}

// defaultBranch is what the remote's HEAD names, else main, master or the first it has.
func (a *asideRepo) defaultBranch(ctx context.Context) (string, error) {
	out, err := a.git(ctx, "for-each-ref", "--format=%(refname)", "refs/remotes/origin")
	if err != nil {
		return "", err
	}
	var branches []string
	for _, r := range strings.Fields(out) {
		if b := strings.TrimPrefix(r, "refs/remotes/origin/"); b != "HEAD" {
			branches = append(branches, b)
		}
	}
	if len(branches) == 0 {
		return "", nil
	}
	head, err := a.git(ctx, "ls-remote", "--symref", "origin", "HEAD")
	if err != nil {
		return "", err
	}
	var named string
	if _, rest, ok := strings.Cut(head, "ref: refs/heads/"); ok {
		named, _, _ = strings.Cut(rest, "\t")
	}
	for _, b := range []string{named, "main", "master"} {
		if slices.Contains(branches, b) {
			return b, nil
		}
	}
	return branches[0], nil
}

type treeFile struct{ mode, id, path string }

// absent is what a checkout has to create.
type absent struct {
	files []treeFile
	dirs  []string // folders that aren't there yet, parents first
}

// compare finds which files of ref the folder lacks, failing if one it has is different.
func (a *asideRepo) compare(ctx context.Context, ref string) (absent, error) {
	var missing absent
	out, err := a.git(ctx, "ls-tree", "-r", "-z", "--full-tree", ref)
	if err != nil {
		return missing, err
	}
	var same []treeFile // present: to be compared by content
	conflicts := map[string]bool{}
	newDirs := map[string]bool{}
	for _, rec := range strings.Split(out, "\x00") {
		head, p, ok := strings.Cut(rec, "\t")
		f := strings.Fields(head)
		if !ok || len(f) != 3 {
			continue
		}
		file := treeFile{f[0], f[2], p}
		full := func(rel string) string { return filepath.Join(a.dir, filepath.FromSlash(rel)) }
		blocked := false
		parts := strings.Split(p, "/")
		for i := 1; i < len(parts); i++ {
			parent := strings.Join(parts[:i], "/")
			st, err := os.Lstat(full(parent))
			switch {
			case errors.Is(err, fs.ErrNotExist):
				if !newDirs[parent] {
					newDirs[parent] = true
					missing.dirs = append(missing.dirs, parent)
				}
			case err != nil:
				return missing, err
			case !st.IsDir(): // a file, or a link that would be written through
				conflicts[parent], blocked = true, true
			}
			if blocked {
				break
			}
		}
		if blocked {
			continue
		}
		st, err := os.Lstat(full(p))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			missing.files = append(missing.files, file)
			if file.mode == "160000" && !newDirs[p] {
				newDirs[p] = true
				missing.dirs = append(missing.dirs, p)
			}
		case err != nil:
			return missing, err
		case file.mode == "160000":
			if !st.IsDir() {
				conflicts[p] = true
			}
		case st.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(full(p))
			if err != nil {
				return missing, err
			}
			blob, err := a.git(ctx, "cat-file", "blob", file.id)
			if err != nil {
				return missing, err
			}
			if file.mode != "120000" || blob != target {
				conflicts[p] = true
			}
		case !st.Mode().IsRegular() || strings.Contains(p, "\n"):
			conflicts[p] = true
		default:
			same = append(same, file)
		}
	}
	differ, err := a.differing(ctx, same)
	if err != nil {
		return missing, err
	}
	for _, f := range differ {
		conflicts[f.path] = true
	}
	if len(conflicts) > 0 {
		e := &GitConflictError{}
		for p := range conflicts {
			e.Paths = append(e.Paths, p)
		}
		slices.Sort(e.Paths)
		return missing, e
	}
	return missing, nil
}

// differing returns the files whose content on disk, as git would store it, isn't the tree's.
func (a *asideRepo) differing(ctx context.Context, files []treeFile) ([]treeFile, error) {
	if len(files) == 0 {
		return nil, nil
	}
	var list strings.Builder
	for _, f := range files {
		list.WriteString(f.path + "\n")
	}
	out, err := a.feed(ctx, list.String(), "hash-object", "--stdin-paths")
	if err != nil {
		return nil, err
	}
	ids := strings.Fields(out)
	if len(ids) != len(files) {
		return nil, errors.New("git hash-object: unexpected output")
	}
	var differ []treeFile
	for i, f := range files {
		if ids[i] != f.id {
			differ = append(differ, f)
		}
	}
	return differ, nil
}

// undo removes what a checkout that didn't finish created: only files that hold exactly what
// it was writing, and folders that are empty.
func (a *asideRepo) undo(missing absent) {
	ctx := context.Background() // the caller's may be cancelled
	var written []treeFile
	for _, f := range missing.files {
		if st, err := os.Lstat(filepath.Join(a.dir, filepath.FromSlash(f.path))); err == nil && st.Mode().IsRegular() && !strings.Contains(f.path, "\n") {
			written = append(written, f)
		} else if err == nil && st.Mode()&os.ModeSymlink != 0 {
			_ = os.Remove(filepath.Join(a.dir, filepath.FromSlash(f.path)))
		}
	}
	differ, err := a.differing(ctx, written)
	if err == nil {
		for _, f := range written {
			if !slices.Contains(differ, f) {
				_ = os.Remove(filepath.Join(a.dir, filepath.FromSlash(f.path)))
			}
		}
	}
	for _, d := range slices.Backward(missing.dirs) {
		_ = os.Remove(filepath.Join(a.dir, filepath.FromSlash(d))) // fails unless empty
	}
}
