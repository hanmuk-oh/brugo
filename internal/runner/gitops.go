package runner

// Operations that change the repository or a remote. Callers run them inside GitExclusive.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Stage adds the paths, deletions included, to the index.
func (g *GitRepo) Stage(ctx context.Context, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	_, err := g.git(ctx, append([]string{"add", "-A", "--"}, literal(paths)...)...)
	return err
}

// Unstage takes the paths out of the index; the files stay as they are. For a rename pass both
// names.
func (g *GitRepo) Unstage(ctx context.Context, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	if _, err := g.query(ctx, "rev-parse", "--verify", "-q", "HEAD"); err != nil { // no commit yet
		_, err = g.git(ctx, append([]string{"rm", "--cached", "-r", "-q", "--"}, literal(paths)...)...)
		return err
	}
	_, err := g.git(ctx, append([]string{"reset", "-q", "--"}, literal(paths)...)...)
	return err
}

// Discard throws away unstaged changes: tracked files go back to what is staged, untracked
// ones are deleted. Neither can be undone.
func (g *GitRepo) Discard(ctx context.Context, tracked, untracked []string) error {
	if len(tracked) > 0 {
		if _, err := g.git(ctx, append([]string{"checkout", "-q", "--"}, literal(tracked)...)...); err != nil {
			return err
		}
	}
	if len(untracked) > 0 {
		if _, err := g.git(ctx, append([]string{"clean", "-f", "-q", "--"}, literal(untracked)...)...); err != nil {
			return err
		}
	}
	return nil
}

// Commit commits what is staged.
func (g *GitRepo) Commit(ctx context.Context, message string) error {
	if strings.TrimSpace(message) == "" {
		return errors.New("enter a commit message")
	}
	_, err := g.run(ctx, gitCmd{stdin: message + "\n", long: true}, "commit", "-q", "-F", "-")
	return err
}

// CheckBranchName reports whether git accepts name for a new branch.
func (g *GitRepo) CheckBranchName(ctx context.Context, name string) error {
	if name == "" || strings.HasPrefix(name, "-") || name == "HEAD" {
		return fmt.Errorf("%q isn't a usable branch name", name)
	}
	if _, err := g.query(ctx, "check-ref-format", "refs/heads/"+name); err != nil {
		return fmt.Errorf("%q isn't a usable branch name", name)
	}
	return nil
}

// CreateBranch makes a branch at from ("" = here) and switches to it. It tracks nothing until
// it is pushed, so that a push can't land on the branch it was made from.
func (g *GitRepo) CreateBranch(ctx context.Context, name, from string) error {
	if err := g.CheckBranchName(ctx, name); err != nil {
		return err
	}
	args := []string{"switch", "-q", "--no-track", "--no-overwrite-ignore", "-c", name}
	if from != "" {
		args = append(args, from)
	}
	_, err := g.git(ctx, args...)
	return err
}

// InTheWay reports whether err is git refusing to overwrite local changes.
func InTheWay(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "would be overwritten") || strings.Contains(s, "commit your changes or stash them")
}

// Switch checks out a local branch. Git refuses if local changes would be overwritten.
func (g *GitRepo) Switch(ctx context.Context, name string) error {
	if strings.HasPrefix(name, "-") {
		return fmt.Errorf("%q isn't a branch", name)
	}
	_, err := g.git(ctx, "switch", "-q", "--no-guess", "--no-overwrite-ignore", name)
	return err
}

// SwitchRemote checks out a remote branch: the local branch of that name if there is one, else
// a new one tracking it.
func (g *GitRepo) SwitchRemote(ctx context.Context, remoteBranch string) error {
	_, local, ok := strings.Cut(remoteBranch, "/")
	if !ok || strings.HasPrefix(remoteBranch, "-") {
		return fmt.Errorf("%q isn't a remote branch", remoteBranch)
	}
	if _, err := g.query(ctx, "rev-parse", "--verify", "-q", "refs/heads/"+local); err == nil {
		return g.Switch(ctx, local)
	}
	_, err := g.git(ctx, "switch", "-q", "--no-overwrite-ignore", "-c", local, "--track", "refs/remotes/"+remoteBranch)
	return err
}

// Detach checks out a commit, leaving every branch where it is.
func (g *GitRepo) Detach(ctx context.Context, id string) error {
	if strings.HasPrefix(id, "-") {
		return fmt.Errorf("%q isn't a commit", id)
	}
	_, err := g.git(ctx, "switch", "-q", "--no-overwrite-ignore", "--detach", id)
	return err
}

// otherRefs are all branches, remote branches and tags but the given ones.
func (g *GitRepo) otherRefs(ctx context.Context, not ...string) ([]string, error) {
	out, err := g.query(ctx, "for-each-ref", "--format=%(refname)", "refs/heads", "refs/remotes", "refs/tags")
	if err != nil {
		return nil, err
	}
	var refs []string
	for _, r := range strings.Fields(out) {
		if !slices.Contains(not, r) && !strings.HasSuffix(r, "/HEAD") {
			refs = append(refs, r)
		}
	}
	return refs, nil
}

func (g *GitRepo) oneLines(ctx context.Context, args ...string) ([]string, error) {
	out, err := g.query(ctx, append([]string{"log", "--format=%h %s"}, args...)...)
	if err != nil {
		return nil, err
	}
	var list []string
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			list = append(list, l)
		}
	}
	return list, nil
}

// LostWithBranch lists the commits only the named branch reaches.
func (g *GitRepo) LostWithBranch(ctx context.Context, name string) ([]string, error) {
	refs, err := g.otherRefs(ctx, "refs/heads/"+name)
	if err != nil {
		return nil, err
	}
	args := []string{"refs/heads/" + name, "--not"}
	args = append(args, refs...)
	// A detached HEAD keeps its commits for now; HEAD on this branch doesn't count.
	if current, _ := g.query(ctx, "symbolic-ref", "-q", "HEAD"); strings.TrimSpace(current) != "refs/heads/"+name {
		if _, err := g.query(ctx, "rev-parse", "--verify", "-q", "HEAD"); err == nil {
			args = append(args, "HEAD")
		}
	}
	return g.oneLines(ctx, append(args, "--")...)
}

// DeleteBranch removes a local branch, merged or not.
func (g *GitRepo) DeleteBranch(ctx context.Context, name string) error {
	if strings.HasPrefix(name, "-") {
		return fmt.Errorf("%q isn't a branch", name)
	}
	_, err := g.git(ctx, "branch", "-q", "-D", name)
	return err
}

// Remote is the remote of the current branch, else origin, else the only one.
func (g *GitRepo) Remote(ctx context.Context, branch string) (string, error) {
	out, err := g.query(ctx, "remote")
	if err != nil {
		return "", err
	}
	remotes := strings.Fields(out)
	if branch != "" {
		if r, err := g.query(ctx, "config", "--get", "branch."+branch+".remote"); err == nil {
			if r = strings.TrimSpace(r); slices.Contains(remotes, r) {
				return r, nil
			}
		}
	}
	switch {
	case slices.Contains(remotes, "origin"):
		return "origin", nil
	case len(remotes) == 1:
		return remotes[0], nil
	case len(remotes) == 0:
		return "", errors.New("this repository has no remote; add one with `git remote add origin <url>`")
	}
	return "", errors.New("several remotes and none is called origin; set the branch's upstream in a terminal")
}

// Fetch updates the remote branches of every remote.
func (g *GitRepo) Fetch(ctx context.Context) error {
	_, err := g.run(ctx, gitCmd{long: true}, "fetch", "--prune", "--all", "--quiet")
	return err
}

// FastForward moves the current branch to its upstream, only if that needs no merge. Fetch first.
func (g *GitRepo) FastForward(ctx context.Context) error {
	_, err := g.git(ctx, "merge", "--ff-only", "--no-overwrite-ignore", "--quiet", "@{upstream}")
	return err
}

// PushTarget is where Push would send the branch.
func (g *GitRepo) PushTarget(ctx context.Context, branch string) (remote, target string, setUpstream bool, err error) {
	if branch == "" {
		return "", "", false, errors.New("HEAD is detached: create a branch to push these commits")
	}
	if remote, err = g.Remote(ctx, branch); err != nil {
		return
	}
	merge, _ := g.query(ctx, "config", "--get", "branch."+branch+".merge")
	// An upstream of another name (a branch made from origin/main, say) is not a push target.
	if strings.TrimSpace(merge) == "refs/heads/"+branch {
		return remote, branch, false, nil
	}
	return remote, branch, true, nil
}

// Push sends the branch to the branch of the same name, setting the upstream the first time.
// It never forces.
func (g *GitRepo) Push(ctx context.Context, branch string) error {
	remote, target, setUpstream, err := g.PushTarget(ctx, branch)
	if err != nil {
		return err
	}
	args := []string{"push", "--quiet", "--no-follow-tags"}
	if setUpstream {
		args = append(args, "--set-upstream")
	}
	args = append(args, "--", remote, "refs/heads/"+branch+":refs/heads/"+target)
	_, err = g.run(ctx, gitCmd{long: true}, args...)
	return err
}

// ResetLoss is what moving the current branch to a commit would take away.
type ResetLoss struct {
	Leaving     []string // commits that will no longer be in the branch
	Orphaned    []string // of those, the ones nothing else keeps
	Overwritten []string // --hard: files whose uncommitted changes (or content) will be gone
}

// WouldReset works out what a reset to id would lose.
func (g *GitRepo) WouldReset(ctx context.Context, id, branch string) (ResetLoss, error) {
	var l ResetLoss
	var err error
	if l.Leaving, err = g.oneLines(ctx, id+"..HEAD", "--"); err != nil {
		return l, err
	}
	refs, err := g.otherRefs(ctx, "refs/heads/"+branch)
	if err != nil {
		return l, err
	}
	if l.Orphaned, err = g.oneLines(ctx, append(append([]string{"HEAD", "--not", id}, refs...), "--")...); err != nil {
		return l, err
	}
	st, err := g.Status(ctx)
	if err != nil {
		return l, err
	}
	seen := map[string]bool{}
	for _, f := range st.Files {
		if !f.Untracked {
			l.Overwritten, seen[f.Path] = append(l.Overwritten, f.Path), true
		}
	}
	// Files the target has and HEAD doesn't: whatever is on disk there, untracked or ignored,
	// is replaced without a word.
	added, err := g.query(ctx, "diff", "--name-only", "--no-renames", "--diff-filter=A", "-z", "HEAD", id, "--")
	if err != nil {
		return l, err
	}
	for _, p := range strings.Split(added, "\x00") {
		if p == "" || seen[p] {
			continue
		}
		if _, err := os.Lstat(filepath.Join(g.Top, filepath.FromSlash(p))); err == nil {
			l.Overwritten = append(l.Overwritten, p)
		}
	}
	return l, nil
}

// Reset moves the current branch to id; mode is soft, mixed or hard.
func (g *GitRepo) Reset(ctx context.Context, mode, id string) error {
	if !slices.Contains([]string{"soft", "mixed", "hard"}, mode) || strings.HasPrefix(id, "-") {
		return errors.New("bad reset")
	}
	_, err := g.git(ctx, "reset", "-q", "--"+mode, id, "--")
	return err
}

// Revert commits the opposite of a commit; a merge is reverted against its first parent. A
// conflict leaves the revert in progress.
func (g *GitRepo) Revert(ctx context.Context, c GitCommit) error {
	if strings.HasPrefix(c.ID, "-") {
		return errors.New("bad commit")
	}
	args := []string{"revert", "--no-edit"}
	if len(c.Parents) > 1 {
		args = append(args, "-m", "1")
	}
	_, err := g.git(ctx, append(args, c.ID)...)
	return err
}

// Abort gives up the merge, revert, cherry-pick or rebase in progress.
func (g *GitRepo) Abort(ctx context.Context, state string) error {
	switch state {
	case "merge", "revert", "cherry-pick", "rebase":
		_, err := g.git(ctx, state, "--abort")
		return err
	case "bisect":
		_, err := g.git(ctx, "bisect", "reset")
		return err
	}
	return errors.New("nothing to abort")
}

// StashPush puts all local changes, untracked files included, aside.
func (g *GitRepo) StashPush(ctx context.Context, message string) error {
	args := []string{"stash", "push", "--include-untracked", "--quiet"}
	if message != "" {
		args = append(args, "-m", message)
	}
	_, err := g.git(ctx, args...)
	return err
}

// stashNow finds s again: another program may have pushed or dropped entries since it was listed.
func (g *GitRepo) stashNow(ctx context.Context, s GitStash) (string, error) {
	list, err := g.Stashes(ctx)
	if err != nil {
		return "", err
	}
	for _, e := range list {
		if e.ID == s.ID {
			return e.Ref, nil
		}
	}
	return "", errors.New("that stash entry is gone")
}

// StashPop applies a stash and drops it; on a conflict git keeps it.
func (g *GitRepo) StashPop(ctx context.Context, s GitStash) error {
	ref, err := g.stashNow(ctx, s)
	if err != nil {
		return err
	}
	_, err = g.git(ctx, "stash", "pop", "--quiet", ref)
	return err
}

// StashDrop deletes a stash.
func (g *GitRepo) StashDrop(ctx context.Context, s GitStash) error {
	ref, err := g.stashNow(ctx, s)
	if err != nil {
		return err
	}
	_, err = g.git(ctx, "stash", "drop", "--quiet", ref)
	return err
}

// Ahead counts the commits of the branch that base on the remote doesn't have.
func (g *GitRepo) Ahead(ctx context.Context, remote, base string) (int, error) {
	out, err := g.query(ctx, "rev-list", "--count", "refs/remotes/"+remote+"/"+base+"..HEAD", "--")
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(out))
}
