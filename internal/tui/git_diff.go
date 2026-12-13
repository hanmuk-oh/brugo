package tui

// The diff of the Git screen: both versions of a file, read off the UI goroutine and compared by
// the gitdiff package, the desktop app's: line by line, and field by field for Bruno's files.
import (
	"context"
	"github.com/hanmuk-oh/brugo/internal/gitdiff"
	"slices"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// gitSide is one version of a file.
type gitSide struct {
	exists bool
	work   bool   // the working tree
	rev    string // else this revision, "" = the index
	path   string
}

type gitSpec struct {
	key           string // identifies the pane, to keep the scroll position
	old, new      gitSide
	title, status string
}

type gitDiff struct {
	key, title, status string
	gitLoaded
	loading        bool
	raw            bool // show the text of a file that has a field view
	seq, top, left int
}

// gitLoaded is a comparison as read.
type gitLoaded struct {
	name   gitdiff.Name
	path   string // shown under the name
	notes  []string
	lines  []gitdiff.Line
	fields []gitdiff.Row // nil when there is no field view
}

// byField reports whether the fields are what is shown.
func (d *gitDiff) byField() bool { return d.fields != nil && !d.raw }

func (d *gitDiff) rows() int {
	if d.byField() {
		return len(d.notes) + len(d.fields)
	}
	return len(d.notes) + len(d.lines)
}

func (d *gitDiff) clear() { *d = gitDiff{seq: d.seq + 1} }

func (d *gitDiff) scroll(n int) { d.top = max(min(d.top+n, d.rows()-1), 0) }

func itoa(n int) string { return strconv.Itoa(n) }

func statusWords(code byte) string {
	switch code {
	case 'A':
		return "Added"
	case 'D':
		return "Deleted"
	case 'R':
		return "Renamed"
	case 'C':
		return "Copied"
	case 'U':
		return "Conflict"
	case '?':
		return "Untracked"
	}
	return "Modified"
}

func (s *gitScreen) specFor(f runner.GitFile, staged bool) gitSpec {
	from := f.Path
	if f.Orig != "" {
		from = f.Orig
	}
	code := f.Work
	spec := gitSpec{title: s.rel(f.Path)}
	switch {
	case f.Conflict:
		code = 'U'
		spec.old = gitSide{exists: true, rev: "HEAD", path: f.Path}
		spec.new = gitSide{exists: true, work: true, path: f.Path}
	case staged:
		code = f.Index
		spec.old = gitSide{exists: code != 'A', rev: "HEAD", path: from}
		spec.new = gitSide{exists: code != 'D', path: f.Path}
	case f.Untracked:
		code = '?'
		spec.old = gitSide{path: f.Path}
		spec.new = gitSide{exists: true, work: true, path: f.Path}
	default:
		if code != 'R' {
			from = f.Path
		}
		spec.old = gitSide{exists: code != 'A', path: from}
		spec.new = gitSide{exists: code != 'D', work: true, path: f.Path}
	}
	spec.status = statusWords(code)
	switch {
	case staged:
		spec.status += " · staged"
	case !f.Conflict && !f.Untracked:
		spec.status += " · not staged"
	}
	if !s.inside(f) {
		spec.status += " · outside the collection"
	}
	spec.key = "file:" + strconv.FormatBool(staged) + ":" + f.Path
	return spec
}

// revSpec are the two versions of a file a commit or stash changed.
func revSpec(rev string, f runner.GitChange) gitSpec {
	from := f.Path
	if f.Orig != "" {
		from = f.Orig
	}
	return gitSpec{key: "rev:" + rev + ":" + f.Path, title: gitLine(f.Path), status: statusWords(f.Status),
		old: gitSide{exists: f.Old != "", rev: f.Old, path: from},
		new: gitSide{exists: f.New != "", rev: f.New, path: f.Path}}
}

// showDiff loads a comparison into the pane, leaving what is there until it arrives.
func (s *gitScreen) showDiff(spec gitSpec) {
	d := &s.diff
	if d.key != spec.key {
		d.clear()
		d.key, d.title, d.status = spec.key, spec.title, spec.status
	}
	d.seq++
	d.loading = true
	seq, repo := d.seq, s.repo
	parser := s.m.eng
	s.bg(func() func() {
		loaded := loadDiff(context.Background(), repo, parser, spec)
		return func() {
			if s.diff.seq == seq {
				s.diff.gitLoaded, s.diff.loading = loaded, false
				s.diff.title, s.diff.status = spec.title, spec.status
				s.diff.scroll(0)
			}
		}
	})
}

func (s gitSide) shared() gitdiff.Side {
	return gitdiff.Side{Exists: s.exists, Work: s.work, Rev: s.rev, Path: s.path}
}

func loadDiff(ctx context.Context, repo *runner.GitRepo, parser gitdiff.Parser, spec gitSpec) (d gitLoaded) {
	say := func(s string) { d.notes = append(d.notes, s) }
	old, err := gitdiff.Read(ctx, repo, spec.old.shared())
	var cur runner.GitContent
	if err == nil {
		cur, err = gitdiff.Read(ctx, repo, spec.new.shared())
	}
	if err != nil {
		say("Couldn't read the file: " + err.Error())
		return d
	}
	d.name = gitdiff.NameFile(spec.old.path, spec.new.path, old.Data, cur.Data)
	sizes := func() string {
		switch {
		case !old.Exists:
			return size(int(cur.Size))
		case !cur.Exists:
			return size(int(old.Size))
		}
		return size(int(old.Size)) + " → " + size(int(cur.Size))
	}
	switch {
	case old.Submodule != "" || cur.Submodule != "":
		say("A submodule or nested repository · " + strings.Trim(old.Submodule+" → "+cur.Submodule, " →"))
		return d
	case old.TooBig || cur.TooBig:
		say("Too large to show (" + sizes() + ").")
		return d
	case gitdiff.Binary(old.Data) || gitdiff.Binary(cur.Data):
		say("Binary file · " + sizes())
		return d
	case !old.Exists && !cur.Exists:
		say("The file is no longer there.")
		return d
	}
	a, b := string(old.Data), string(cur.Data)
	linesA, linesB := gitdiff.TextLines(a), gitdiff.TextLines(b)
	if old.Exists && cur.Exists {
		switch {
		case a == b && spec.old.path != spec.new.path:
			say("Renamed; the contents are the same.")
		case a == b:
			say("The contents are the same (the file mode may differ).")
		case slices.Equal(linesA, linesB):
			say("Only the line endings differ.")
		}
	} else if a+b == "" {
		say("An empty file.")
	}

	var r gitdiff.Redactor
	p := spec.new.path
	if !cur.Exists {
		p = spec.old.path
	}
	kind, format := gitdiff.Kind(p, a, b)
	parsed := false
	if kind != "" {
		oldDoc, newDoc, problem := gitdiff.ParseSides(parser, kind, format, old, cur)
		if problem != "" {
			say(problem + " Showing the text instead.")
		} else {
			parsed = true
			changes, reordered := gitdiff.Docs(kind, oldDoc, newDoc, &r, gitAuth)
			d.fields = gitdiff.Rows(changes)
			switch {
			case reordered:
				d.fields = []gitdiff.Row{{Text: "Only the order of entries changed. The text view shows where."}}
			case len(changes) == 0 && a != b:
				d.fields = []gitdiff.Row{{Text: "No field changed: only formatting, comments or keys brugo doesn't read. See the text view."}}
			}
		}
	}

	how := gitdiff.MaskingFor(p, kind, parsed)
	if how == gitdiff.EnvFile && strings.HasSuffix(p, ".bru") {
		how = gitdiff.DotEnv // `name: value` there
	}
	shownA, shownB := r.Lines(linesA, how), r.Lines(linesB, how)
	d.lines = gitdiff.Hunks(gitdiff.Lines(linesA, linesB), 3) // compared as they are, shown cleaned
	for i, l := range d.lines {
		switch {
		case l.Old > 0 && l.Op != '+':
			d.lines[i].Text = gitLine(shownA[l.Old-1])
		case l.New > 0:
			d.lines[i].Text = gitLine(shownB[l.New-1])
		}
	}
	return d
}

// gitAuth names authentication fields as the editor does.
func gitAuth(mode, key string) (string, bool, bool) {
	for _, a := range authFields[mode] {
		if a.key == key {
			return a.label, a.secret, true
		}
	}
	return "", false, false
}

// view draws the pane into at most h lines of width w.
func (d *gitDiff) view(w, h int) []string {
	if d.key == "" {
		return nil
	}
	title := d.title
	if label := d.name.Label(); label != "" {
		title = strings.TrimSpace(d.name.Method + " " + gitLine(label))
	}
	out := []string{accent.Render(cut(title, w)), muted.Render(cut(d.status, w))}
	if d.name.Label() != "" {
		out = append(out, muted.Render(cut(d.title, w)))
	}
	n := max(h-len(out), 0)
	total := d.rows()
	for i := d.top; i < total && i < d.top+n; i++ {
		switch {
		case i < len(d.notes):
			out = append(out, cut(muted.Render(gitLine(d.notes[i])), w))
		case d.byField():
			out = append(out, cut(d.fieldLine(d.fields[i-len(d.notes)], w), w))
		default:
			l := d.lines[i-len(d.notes)]
			num := l.New
			if l.Op == '-' {
				num = l.Old
			}
			if l.Op == '@' {
				out = append(out, muted.Render("    ⋯"))
				continue
			}
			out = append(out, cut(muted.Render(pad(itoa(num), 4))+" "+d.signed(l, w-7), w))
		}
	}
	if d.loading && total == 0 {
		out = append(out, muted.Render("Reading…"))
	}
	return out
}

// signed is a line of a diff with its mark and colour.
func (d *gitDiff) signed(l gitdiff.Line, w int) string {
	s := string(l.Op) + " " + ansi.Cut(l.Text, d.left, d.left+max(w, 1))
	switch l.Op {
	case '+':
		return lipgloss.NewStyle().Foreground(cOK).Render(s)
	case '-':
		return lipgloss.NewStyle().Foreground(cFail).Render(s)
	}
	return s
}

func (d *gitDiff) fieldLine(r gitdiff.Row, w int) string {
	switch r.Kind {
	case gitdiff.RowSection:
		return muted.Bold(true).Render(strings.ToUpper(gitLine(r.Text)))
	case gitdiff.RowField:
		word, c := "changed", cPut
		switch r.Change {
		case '+':
			word, c = "added", cOK
		case '-':
			word, c = "removed", cFail
		}
		s := " " + lipgloss.NewStyle().Foreground(c).Render(pad(word, 8)) + accent.Render(gitLine(r.Text))
		if r.Note != "" {
			s += muted.Render("  " + r.Note)
		}
		return s
	case gitdiff.RowLine:
		if r.Line.Op == '@' {
			return muted.Render("   ⋯")
		}
		l := r.Line
		l.Text = gitLine(l.Text)
		return "  " + d.signed(l, w-4)
	}
	return muted.Render(gitLine(r.Text)) // a note in place of the fields
}
