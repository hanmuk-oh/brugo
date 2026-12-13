package runner

// Git on the repository that holds the open collection: how git is run, and what can be read.
// Anything that changes the repository is in gitops.go.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// GitRepo is a repository with a working tree.
type GitRepo struct {
	Top    string // working tree root, native separators
	Prefix string // where the collection is below Top: "" or "dir/sub/"
	GitDir string
}

// gitReadTimeout bounds a command that only looks, gitLongTimeout any other.
const (
	gitReadTimeout = 90 * time.Second
	gitLongTimeout = 5 * time.Minute
)

// gitTurn is held while something changes a repository: operations never overlap.
var gitTurn = make(chan struct{}, 1)

// GitExclusive runs fn while no other changing operation runs.
func GitExclusive(ctx context.Context, fn func() error) error {
	select {
	case gitTurn <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-gitTurn }()
	return fn()
}

var credentialRE = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)[^/\s'"?#]+@`)

// ScrubGit removes user names, passwords and tokens from URLs in s.
func ScrubGit(s string) string { return credentialRE.ReplaceAllString(s, "$1") }

// GitError is a failed git command, worded by the program itself.
type GitError struct {
	Command string
	Output  string // credentials removed
	err     error
}

func (e *GitError) Error() string {
	if e.Output != "" {
		return e.Output
	}
	return e.Command + ": " + e.err.Error()
}

func (e *GitError) Unwrap() error { return e.err }

// gitEnv is the environment of every command: nothing may stop to ask on a terminal or open an
// editor or pager.
func gitEnv(ctx context.Context) []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(name) { // inherited when started from a git hook
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_PREFIX":
		default:
			env = append(env, kv)
		}
	}
	env = append(env, "GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true", "GIT_SEQUENCE_EDITOR=true",
		"GIT_PAGER=cat",
		// Git's words in English: some failures are recognised by them.
		"LANGUAGE=en", "LC_MESSAGES=C")
	// ssh must not wait for a password nobody can type, unless the user chose their own command.
	if os.Getenv("GIT_SSH_COMMAND") == "" && os.Getenv("GIT_SSH") == "" && !hasSSHCommand(ctx) {
		env = append(env, "GIT_SSH_COMMAND=ssh -o BatchMode=yes")
	}
	return env
}

type gitCmd struct {
	dir   string
	stdin string
	env   []string // added
	long  bool     // may take minutes: a remote, hooks, or rewriting a large tree
}

// exec runs a program in c.dir without a shell, a console window or a terminal.
func (c gitCmd) exec(ctx context.Context, program string, args ...string) (string, error) {
	limit := gitReadTimeout
	if c.long {
		limit = gitLongTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = c.dir
	ownGroup(cmd)
	untie(cmd)
	cmd.Cancel = func() error { killTree(cmd); return nil }
	cmd.WaitDelay = 2 * time.Second
	cmd.Env = append(gitEnv(ctx), c.env...)
	if c.stdin != "" {
		cmd.Stdin = strings.NewReader(c.stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if err == nil || errors.Is(err, exec.ErrWaitDelay) { // a helper kept the pipes open
		return stdout.String(), nil
	}
	name := program
	for _, a := range args {
		if !strings.HasPrefix(a, "-") && !strings.Contains(a, "=") && a != c.dir {
			name += " " + a
			break
		}
	}
	msg := strings.TrimSpace(stderr.String() + "\n" + stdout.String())
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		msg, err = name+" was cancelled", context.Canceled
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		msg = name + " took longer than " + limit.String() + " and was stopped"
	}
	return stdout.String(), &GitError{Command: name, Output: ScrubGit(msg), err: err}
}

// git runs one git command that changes something, at the top of the working tree. It gets the
// long limit: a checkout or a commit hook killed halfway leaves a mess.
func (g *GitRepo) git(ctx context.Context, args ...string) (string, error) {
	return g.run(ctx, gitCmd{long: true}, args...)
}

func (g *GitRepo) run(ctx context.Context, c gitCmd, args ...string) (string, error) {
	c.dir = g.Top
	return c.exec(ctx, "git", append([]string{"-c", "core.quotepath=off", "-c", "protocol.ext.allow=never"}, args...)...)
}

// query is git for commands that only look: they must not rewrite the index behind anyone's back.
func (g *GitRepo) query(ctx context.Context, args ...string) (string, error) {
	return g.run(ctx, gitCmd{env: []string{"GIT_OPTIONAL_LOCKS=0"}}, args...)
}

// literal makes paths mean themselves, whatever characters are in them.
func literal(paths []string) []string {
	out := make([]string, len(paths))
	for i, p := range paths {
		out[i] = ":(top,literal)" + p
	}
	return out
}

// FindGit finds the repository whose working tree holds dir. It returns nil, nil when there is
// none, or when git isn't installed.
func FindGit(ctx context.Context, dir string) (*GitRepo, error) {
	if _, err := exec.LookPath("git"); err != nil {
		return nil, nil
	}
	// A checkout can take the folder away; the repository is still there.
	for {
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil, nil
		}
		dir = parent
	}
	out, err := gitCmd{dir: dir, env: []string{"GIT_OPTIONAL_LOCKS=0"}}.exec(ctx, "git",
		"rev-parse", "--show-toplevel", "--absolute-git-dir", "--show-prefix")
	if err != nil {
		if s := err.Error(); strings.Contains(s, "not a git repository") || strings.Contains(s, "must be run in a work tree") {
			return nil, nil
		}
		return nil, err
	}
	lines := strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n")
	if len(lines) < 3 || lines[0] == "" {
		return nil, nil
	}
	return &GitRepo{Top: filepath.FromSlash(lines[0]), GitDir: filepath.FromSlash(lines[1]), Prefix: lines[2]}, nil
}

// InCollection reports whether a repository path belongs to the collection.
func (g *GitRepo) InCollection(path string) bool {
	return g.Prefix == "" || strings.HasPrefix(path, g.Prefix)
}

// GitFile is one entry of the status. Index and Work are git's status letters, '.' for none.
type GitFile struct {
	Path, Orig          string // slash separated, from the top; Orig is set for renames and copies
	Index, Work         byte
	Untracked, Conflict bool
}

// Staged and Unstaged say which lists the file belongs to.
func (f GitFile) Staged() bool { return !f.Untracked && !f.Conflict && f.Index != '.' }
func (f GitFile) Unstaged() bool {
	return !f.Untracked && !f.Conflict && f.Work != '.'
}

// GitRemote is a configured remote.
type GitRemote struct{ Name, URL string } // URL without credentials

// GitStatus is what the repository looks like now.
type GitStatus struct {
	Branch         string // "" when HEAD is detached
	Head           string // commit id, "" before the first commit
	Upstream       string // e.g. origin/main
	UpstreamGone   bool
	Ahead, Behind  int
	Files          []GitFile
	State          string // "", merge, rebase, revert, cherry-pick, bisect
	Remotes        []GitRemote
	Stashes        int
	DetachedAtName string // a tag or branch that points at the detached HEAD
}

// Detached reports whether HEAD is not on a branch.
func (s *GitStatus) Detached() bool { return s.Branch == "" && s.Head != "" }

// Status reads the state of the repository.
func (g *GitRepo) Status(ctx context.Context) (GitStatus, error) {
	var s GitStatus
	out, err := g.query(ctx, "status", "--porcelain=v2", "--branch", "-z", "--untracked-files=all", "--renames")
	if err != nil {
		return s, err
	}
	parseStatus(out, &s)
	for file, state := range map[string]string{
		"MERGE_HEAD": "merge", "rebase-merge": "rebase", "rebase-apply": "rebase",
		"REVERT_HEAD": "revert", "CHERRY_PICK_HEAD": "cherry-pick", "BISECT_LOG": "bisect",
	} {
		if _, err := os.Stat(filepath.Join(g.GitDir, file)); err == nil && (s.State == "" || state == "rebase") {
			s.State = state
		}
	}
	if out, err := g.query(ctx, "remote"); err == nil {
		for _, name := range strings.Fields(out) {
			url, _ := g.query(ctx, "remote", "get-url", name)
			s.Remotes = append(s.Remotes, GitRemote{name, ScrubGit(strings.TrimSpace(url))})
		}
	}
	if out, err := g.query(ctx, "stash", "list", "--format=%H"); err == nil {
		s.Stashes = len(strings.Fields(out))
	}
	if s.Detached() {
		if out, err := g.query(ctx, "describe", "--all", "--exact-match", "HEAD"); err == nil {
			s.DetachedAtName = strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(out), "tags/"), "heads/"), "remotes/")
		}
	}
	return s, nil
}

func parseStatus(out string, s *GitStatus) {
	records := strings.Split(out, "\x00")
	sawAB := false
	for i := 0; i < len(records); i++ {
		r := records[i]
		if r == "" {
			continue
		}
		switch r[0] {
		case '#':
			f := strings.Fields(r)
			if len(f) < 3 {
				continue
			}
			switch f[1] {
			case "branch.oid":
				if f[2] != "(initial)" {
					s.Head = f[2]
				}
			case "branch.head":
				if f[2] != "(detached)" {
					s.Branch = f[2]
				}
			case "branch.upstream":
				s.Upstream = f[2]
			case "branch.ab":
				sawAB = true
				if len(f) == 4 {
					s.Ahead, _ = strconv.Atoi(strings.TrimPrefix(f[2], "+"))
					s.Behind, _ = strconv.Atoi(strings.TrimPrefix(f[3], "-"))
				}
			}
		case '1':
			if f := strings.SplitN(r, " ", 9); len(f) == 9 {
				s.Files = append(s.Files, GitFile{Path: f[8], Index: f[1][0], Work: f[1][1]})
			}
		case '2':
			if f := strings.SplitN(r, " ", 10); len(f) == 10 && i+1 < len(records) {
				i++
				s.Files = append(s.Files, GitFile{Path: f[9], Orig: records[i], Index: f[1][0], Work: f[1][1]})
			}
		case 'u':
			if f := strings.SplitN(r, " ", 11); len(f) == 11 {
				s.Files = append(s.Files, GitFile{Path: f[10], Index: f[1][0], Work: f[1][1], Conflict: true})
			}
		case '?':
			s.Files = append(s.Files, GitFile{Path: r[2:], Index: '.', Work: '.', Untracked: true})
		}
	}
	s.UpstreamGone = s.Upstream != "" && !sawAB && s.Head != ""
}

// MaxGitBlob is the largest file whose contents are read for a diff.
const MaxGitBlob = 2 << 20

// GitContent is one side of a diff.
type GitContent struct {
	Exists    bool
	Data      []byte // nil when TooBig or a submodule
	Size      int64
	TooBig    bool
	Submodule string // the commit it points at
}

// Blob reads path as of rev; rev "" is the index.
func (g *GitRepo) Blob(ctx context.Context, rev, path string) (GitContent, error) {
	spec := rev + ":" + path
	var c GitContent
	typ, err := g.query(ctx, "cat-file", "-t", spec)
	if err != nil {
		var ge *GitError
		if errors.As(err, &ge) && ctx.Err() == nil {
			return c, nil // not there in that version
		}
		return c, err
	}
	switch strings.TrimSpace(typ) {
	case "commit":
		id, _ := g.query(ctx, "rev-parse", spec)
		return GitContent{Exists: true, Submodule: strings.TrimSpace(id)}, nil
	case "blob":
	default:
		return c, nil
	}
	size, err := g.query(ctx, "cat-file", "-s", spec)
	if err != nil {
		return c, err
	}
	c.Exists = true
	c.Size, _ = strconv.ParseInt(strings.TrimSpace(size), 10, 64)
	if c.Size > MaxGitBlob {
		c.TooBig = true
		return c, nil
	}
	data, err := g.query(ctx, "cat-file", "blob", spec)
	c.Data = []byte(data)
	return c, err
}

// Blobs reads many versions of files at once; specs are "rev:path", ":path" for the index. An
// entry is nil for what isn't there, isn't a file or is larger than MaxGitBlob.
func (g *GitRepo) Blobs(ctx context.Context, specs []string) ([][]byte, error) {
	out := make([][]byte, len(specs))
	if len(specs) == 0 {
		return out, nil
	}
	ask := func(in []string, mode string) (string, error) {
		return g.run(ctx, gitCmd{stdin: strings.Join(in, "\n") + "\n", env: []string{"GIT_OPTIONAL_LOCKS=0"}}, "cat-file", mode)
	}
	sizes, err := ask(specs, "--batch-check")
	if err != nil {
		return nil, err
	}
	var ids []string
	var at []int
	for i, line := range strings.Split(strings.TrimRight(sizes, "\n"), "\n") {
		if f := strings.Fields(line); i < len(specs) && len(f) == 3 && f[1] == "blob" {
			if n, err := strconv.Atoi(f[2]); err == nil && n <= MaxGitBlob {
				ids, at = append(ids, f[0]), append(at, i)
			}
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	all, err := ask(ids, "--batch")
	if err != nil {
		return nil, err
	}
	for _, i := range at { // "<id> blob <size>\n<contents>\n" for each
		head, rest, ok := strings.Cut(all, "\n")
		f := strings.Fields(head)
		if !ok || len(f) != 3 {
			return nil, errors.New("git cat-file: unexpected output")
		}
		n, err := strconv.Atoi(f[2])
		if err != nil || n+1 > len(rest) {
			return nil, errors.New("git cat-file: unexpected output")
		}
		out[i], all = []byte(rest[:n]), rest[n+1:]
	}
	return out, nil
}

// WorkFile reads path from the working tree.
func (g *GitRepo) WorkFile(path string) (GitContent, error) {
	var c GitContent
	full := filepath.Join(g.Top, filepath.FromSlash(path))
	st, err := os.Lstat(full)
	if os.IsNotExist(err) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	c.Exists, c.Size = true, st.Size()
	switch {
	case st.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(full)
		c.Data = []byte(target)
		return c, err
	case st.IsDir():
		c.Submodule, c.Size = "a repository of its own", 0
		return c, nil
	case c.Size > MaxGitBlob:
		c.TooBig = true
		return c, nil
	}
	f, err := os.Open(full)
	if err != nil {
		return c, err
	}
	defer f.Close()
	c.Data, err = io.ReadAll(io.LimitReader(f, MaxGitBlob))
	return c, err
}

// GitCommit is a line of history.
type GitCommit struct {
	ID, Short, Author, Date, Subject string
	Refs                             []string
	Parents                          []string
	Unpushed                         bool
}

const commitFormat = "--pretty=format:%H%x1f%h%x1f%an%x1f%ad%x1f%D%x1f%P%x1f%s%x1e"

func parseCommits(out string) []GitCommit {
	var list []GitCommit
	for _, rec := range strings.Split(out, "\x1e") {
		f := strings.Split(strings.Trim(rec, "\r\n"), "\x1f")
		if len(f) != 7 {
			continue
		}
		c := GitCommit{ID: f[0], Short: f[1], Author: f[2], Date: f[3], Parents: strings.Fields(f[5]), Subject: f[6]}
		for _, r := range strings.Split(f[4], ", ") {
			if r != "" && !strings.HasSuffix(r, "/HEAD") {
				c.Refs = append(c.Refs, r)
			}
		}
		list = append(list, c)
	}
	return list
}

// Log lists the latest commits of HEAD, or of every branch, newest first.
func (g *GitRepo) Log(ctx context.Context, all bool, limit int) ([]GitCommit, error) {
	if _, err := g.query(ctx, "rev-parse", "--verify", "-q", "HEAD"); err != nil {
		return nil, nil // nothing committed yet
	}
	args := []string{"log", "-n", strconv.Itoa(limit), "--date=format:%Y-%m-%d %H:%M", commitFormat}
	if all {
		args = append(args, "--branches", "--remotes", "--tags", "--date-order", "HEAD")
	} else {
		args = append(args, "HEAD")
	}
	out, err := g.query(ctx, append(args, "--")...)
	if err != nil {
		return nil, err
	}
	list := parseCommits(out)
	// Without remotes everything would be "not pushed", which says nothing.
	if remotes, _ := g.query(ctx, "for-each-ref", "--count=1", "refs/remotes"); strings.TrimSpace(remotes) != "" {
		if out, err := g.query(ctx, "rev-list", "-n", strconv.Itoa(limit), "HEAD", "--not", "--remotes", "--"); err == nil {
			local := map[string]bool{}
			for _, id := range strings.Fields(out) {
				local[id] = true
			}
			for i := range list {
				list[i].Unpushed = local[list[i].ID]
			}
		}
	}
	return list, nil
}

// CommitMessage is the whole message of a commit.
func (g *GitRepo) CommitMessage(ctx context.Context, id string) (string, error) {
	out, err := g.query(ctx, "log", "-1", "--format=%B", id, "--")
	return strings.TrimSpace(out), err
}

// GitChange is a file a commit or a stash changed. Old and New name the versions to compare
// ("" = the file isn't there on that side).
type GitChange struct {
	Path, Orig string
	Status     byte // A, M, D, R, C, T
	Old, New   string
}

// changes lists what differs between two trees; from "" means everything in to was added.
func (g *GitRepo) changes(ctx context.Context, from, to string) ([]GitChange, error) {
	args := []string{"diff-tree", "-r", "-M", "-z", "--no-commit-id", "--name-status"}
	if from == "" {
		args = append(args, "--root", to)
	} else {
		args = append(args, from, to)
	}
	out, err := g.query(ctx, append(args, "--")...)
	if err != nil {
		return nil, err
	}
	var list []GitChange
	f := strings.Split(out, "\x00")
	for i := 0; i+1 < len(f); i += 2 {
		if f[i] == "" {
			break
		}
		c := GitChange{Status: f[i][0], Path: f[i+1], Old: from, New: to}
		if (c.Status == 'R' || c.Status == 'C') && i+2 < len(f) {
			c.Orig, c.Path = f[i+1], f[i+2]
			i++
		}
		switch c.Status {
		case 'A':
			c.Old = ""
		case 'D':
			c.New = ""
		}
		list = append(list, c)
	}
	return list, nil
}

// CommitChanges lists the files of a commit, against its first parent.
func (g *GitRepo) CommitChanges(ctx context.Context, c GitCommit) ([]GitChange, error) {
	from := ""
	if len(c.Parents) > 0 {
		from = c.Parents[0]
	}
	return g.changes(ctx, from, c.ID)
}

// GitBranch is a local or remote branch.
type GitBranch struct {
	Name, Upstream, Track, Date, Subject string
	Current, Remote                      bool
}

// Branches lists local branches, then remote ones.
func (g *GitRepo) Branches(ctx context.Context) ([]GitBranch, error) {
	out, err := g.query(ctx, "for-each-ref", "--format=%(HEAD)%09%(refname)%09%(upstream:short)%09%(upstream:track,nobracket)%09%(committerdate:short)%09%(subject)", "refs/heads", "refs/remotes")
	if err != nil {
		return nil, err
	}
	var list []GitBranch
	for _, line := range strings.Split(out, "\n") {
		f := strings.SplitN(strings.TrimRight(line, "\r"), "\t", 6)
		if len(f) != 6 {
			continue
		}
		b := GitBranch{Current: f[0] == "*", Upstream: f[2], Track: f[3], Date: f[4], Subject: f[5]}
		if name, ok := strings.CutPrefix(f[1], "refs/heads/"); ok {
			b.Name = name
		} else {
			b.Name, b.Remote = strings.TrimPrefix(f[1], "refs/remotes/"), true
			if strings.HasSuffix(b.Name, "/HEAD") {
				continue
			}
		}
		list = append(list, b)
	}
	return list, nil
}

// DefaultBranch is the branch pull requests usually go to: what the remote says, else main or
// master if it is there.
func (g *GitRepo) DefaultBranch(ctx context.Context, remote string) string {
	if out, err := g.query(ctx, "symbolic-ref", "-q", "refs/remotes/"+remote+"/HEAD"); err == nil {
		if b, ok := strings.CutPrefix(strings.TrimSpace(out), "refs/remotes/"+remote+"/"); ok {
			return b
		}
	}
	for _, b := range []string{"main", "master"} {
		if _, err := g.query(ctx, "rev-parse", "--verify", "-q", "refs/remotes/"+remote+"/"+b); err == nil {
			return b
		}
	}
	return "main"
}

// GitStash is an entry of the stash.
type GitStash struct {
	Ref, ID, Message string
	parents          []string
}

// Stashes lists the stash, newest first.
func (g *GitRepo) Stashes(ctx context.Context) ([]GitStash, error) {
	out, err := g.query(ctx, "stash", "list", "--format=%gd%x1f%H%x1f%P%x1f%gs")
	if err != nil {
		return nil, err
	}
	var list []GitStash
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Split(strings.TrimRight(line, "\r"), "\x1f"); len(f) == 4 {
			list = append(list, GitStash{Ref: f[0], ID: f[1], parents: strings.Fields(f[2]), Message: f[3]})
		}
	}
	return list, nil
}

// StashChanges lists the files a stash holds, the untracked ones included.
func (g *GitRepo) StashChanges(ctx context.Context, s GitStash) ([]GitChange, error) {
	if len(s.parents) == 0 {
		return nil, errors.New("not a stash")
	}
	list, err := g.changes(ctx, s.parents[0], s.ID)
	if err != nil {
		return nil, err
	}
	if len(s.parents) > 2 { // untracked files are in a commit of their own
		extra, err := g.changes(ctx, "", s.parents[2])
		if err != nil {
			return nil, err
		}
		list = append(list, extra...)
	}
	return list, nil
}
