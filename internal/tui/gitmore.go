package tui

// The Git screen's names for Bruno files and its pull requests.

import (
	"context"
	"errors"

	tea "charm.land/bubbletea/v2"

	"github.com/hanmuk-oh/brugo/internal/gitdiff"
	"github.com/hanmuk-oh/brugo/internal/runner"
)

// nameRow puts what a file defines before its path.
func nameRow(n gitdiff.Name, path string) string {
	label := n.Label()
	if label == "" {
		return path
	}
	if n.Method != "" {
		label = muted.Render(n.Method) + " " + gitLine(label)
	} else {
		label = gitLine(label)
	}
	return label + "  " + muted.Render(path)
}

// lineName is a file as a confirmation lists it.
func (s *gitScreen) lineName(p string, staged bool) string {
	if n := s.names[gitSel{staged, p}]; n.Label() != "" && n.Kind != "dotenv" {
		return gitLine(n.Label()) + "  ·  " + s.rel(p)
	}
	return s.rel(p)
}

// loadNames names the files of the changes list. Those shown stay until the new ones arrive.
func (s *gitScreen) loadNames() {
	repo := s.repo
	if repo == nil {
		return
	}
	conflicts, staged, unstaged := s.changedFiles()
	var keys []gitSel
	var sides [][2]gitdiff.Side
	add := func(files []runner.GitFile, isStaged bool) {
		for _, f := range files {
			spec := s.specFor(f, isStaged)
			keys = append(keys, gitSel{isStaged, f.Path})
			sides = append(sides, [2]gitdiff.Side{spec.old.shared(), spec.new.shared()})
		}
	}
	add(conflicts, false)
	add(staged, true)
	add(unstaged, false)
	seq := s.seq
	s.bg(func() func() {
		names := gitdiff.Names(context.Background(), repo, sides)
		return func() {
			if seq != s.seq {
				return
			}
			s.names = map[gitSel]gitdiff.Name{}
			for i, k := range keys {
				s.names[k] = names[i]
			}
		}
	})
}

func revNames(ctx context.Context, repo *runner.GitRepo, files []runner.GitChange) map[string]gitdiff.Name {
	sides := make([][2]gitdiff.Side, len(files))
	for i, f := range files {
		spec := revSpec("", f)
		sides[i] = [2]gitdiff.Side{spec.old.shared(), spec.new.shared()}
	}
	out := map[string]gitdiff.Name{}
	for i, n := range gitdiff.Names(ctx, repo, sides) {
		out[files[i].Path] = n
	}
	return out
}

// ---------------------------------------------------------------- pull requests

// gitBrowse opens a web page; tests replace it.
var gitBrowse = func(link string) error { return openBrowser(link) }

type gitPR struct {
	web        runner.GitWeb
	remote     string
	base, head string
	needPush   bool
	noCommits  bool
}

func (s *gitScreen) prActions(can bool) []gitAct {
	act := func(id, label string, on bool, key string, do func() tea.Cmd) gitAct {
		return gitAct{id: id, label: label, keys: []string{key}, on: on, bar: 1, do: do}
	}
	out := []gitAct{act("pr", "Pull request w", can, "w", func() tea.Cmd { s.pullRequest(); return nil })}
	if link := s.link; link != "" {
		out = append(out, act("browse", "Open in browser B", true, "B", func() tea.Cmd { s.browseLink(); return nil }),
			act("copylink", "Copy link y", true, "y", func() tea.Cmd {
				s.info = "Copied the pull request link."
				return tea.SetClipboard(link)
			}))
	}
	return out
}

func (s *gitScreen) browseLink() {
	if err := gitBrowse(s.link); err != nil {
		s.err = "Couldn't open a browser: " + err.Error() + ". Copy the link instead (y)."
	}
}

// pullRequest pushes if needed, then opens the pull request page.
func (s *gitScreen) pullRequest() {
	st := s.st
	if st.Branch == "" {
		s.err = "HEAD is detached: create a branch first."
		return
	}
	s.err, s.info, s.link = "", "", ""
	s.look(func(ctx context.Context, r *runner.GitRepo) (func(), error) {
		pr, err := prepareGitPR(ctx, r, st)
		return func() {
			switch {
			case pr.head == pr.base:
				s.mainWarning("You're on "+pr.base, "A pull request goes from another branch into "+pr.base+
					". Create one, commit there, then try again.", "OK", func() {})
			case pr.noCommits:
				s.err = "There is nothing on " + pr.head + " that " + pr.remote + "/" + pr.base + " doesn't have. Commit something first."
			case pr.needPush:
				s.confirm("Push first?", "\""+pr.head+"\" has to be on "+pr.remote+" before a pull request can be opened.", nil,
					"Push and continue", func() {
						s.op("Pushing", gitOpts{network: true}, func(ctx context.Context, r *runner.GitRepo) error { return r.Push(ctx, pr.head) },
							func(err error) bool {
								if err == nil {
									s.openPR(pr)
								}
								return false
							})
					})
			default:
				s.openPR(pr)
			}
		}, err
	})
}

func prepareGitPR(ctx context.Context, repo *runner.GitRepo, st runner.GitStatus) (gitPR, error) {
	pr := gitPR{head: st.Branch}
	var err error
	if pr.remote, err = repo.Remote(ctx, st.Branch); err != nil {
		return pr, err
	}
	url := ""
	for _, r := range st.Remotes {
		if r.Name == pr.remote {
			url = r.URL
		}
	}
	web, ok := runner.ParseRemote(url)
	if !ok {
		return pr, errors.New("the remote " + pr.remote + " (" + runner.ScrubGit(url) + ") has no web address to open a pull request at")
	}
	pr.web, pr.base = web, repo.DefaultBranch(ctx, pr.remote)
	if n, err := repo.Ahead(ctx, pr.remote, pr.base); err == nil && n == 0 {
		pr.noCommits = true
	}
	pr.needPush = st.Upstream != pr.remote+"/"+st.Branch || st.UpstreamGone || st.Ahead > 0
	return pr, nil
}

// openPR sends the browser to the host's page for a new pull request.
func (s *gitScreen) openPR(pr gitPR) {
	link := pr.web.CompareURL(pr.base, pr.head)
	if link == "" {
		s.err = "brugo doesn't know " + pr.web.Host + "'s pull request page. Open it on the web yourself."
		return
	}
	s.link, s.info = link, "Finish the pull request in your browser: "+link
	if err := gitBrowse(link); err != nil {
		s.info = "Couldn't open a browser. The pull request page is " + link
	}
}
