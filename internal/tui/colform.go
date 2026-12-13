package tui

// A form of a few fields, and the folder browser its path fields open.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/hanmuk-oh/brugo/internal/collection"
)

const (
	pickNothing = iota
	pickFolder
	pickFile
)

type colField struct {
	label  string
	browse int
	in     textinput.Model
}

func newColField(label, value, hint string, browse int) *colField {
	in := textinput.New()
	in.Prompt, in.Placeholder = "", hint
	in.SetValue(value)
	in.CursorEnd()
	return &colField{label, browse, in}
}

func (f *colField) value() string { return strings.TrimSpace(f.in.Value()) }

type colForm struct {
	m       *Model
	title   string
	fields  []*colField
	choices []string
	choice  int
	note    func() string
	ok      func() error // closes or replaces the form itself, or leaves it busy
	at      int          // focused field; len(fields) is the choice
	err     string
	busy    bool
	abort   func() // stops the work it is busy with when it is dismissed
	back    screen
}

func (m *Model) openForm(f *colForm) {
	f.m, f.back = m, m.screen
	m.enterScreen(f)
	f.focus(0)
}

func (f *colForm) rows() int {
	if len(f.choices) > 0 {
		return len(f.fields) + 1
	}
	return len(f.fields)
}

func (f *colForm) focus(i int) tea.Cmd {
	f.at = (i + f.rows()) % f.rows()
	var cmd tea.Cmd
	for j, x := range f.fields {
		x.in.Blur()
		if j == f.at {
			cmd = x.in.Focus()
		}
	}
	return cmd
}

func (f *colForm) resize(w, h int) {
	for _, x := range f.fields {
		x.in.SetWidth(max(w-36, 10))
	}
}

func (f *colForm) cancel() tea.Cmd {
	if f.abort != nil {
		f.abort()
	}
	if f.back == nil {
		f.m.screen = nil
	} else {
		f.m.show(f.back)
	}
	return nil
}

func (f *colForm) submit() tea.Cmd {
	if f.busy {
		return nil
	}
	f.err = ""
	if err := f.ok(); err != nil {
		f.err = err.Error()
	}
	return nil
}

func (f *colForm) browse(i int) tea.Cmd {
	x := f.fields[i]
	f.focus(i)
	start := expandHome(x.value())
	if st, err := os.Stat(start); err != nil {
		start = f.m.newHome()
	} else if !st.IsDir() {
		start = filepath.Dir(start)
	}
	f.m.browse(x.label, start, x.browse, f, func(path string) {
		x.in.SetValue(path)
		x.in.CursorEnd()
		f.m.show(f)
	})
	return nil
}

func (f *colForm) buttons() []zbutton {
	out := []zbutton{{"formok", "OK ⏎", f.submit}, {"formcancel", "Cancel Esc", f.cancel}}
	for i, x := range f.fields {
		if x.browse != pickNothing {
			out = append(out, zbutton{"formbrowse" + strconv.Itoa(i), "Browse", func() tea.Cmd { return f.browse(i) }})
		}
	}
	return out
}

func (f *colForm) view(w, h int) string {
	m := f.m
	out := []string{accent.Render(" " + cut(clean(f.title), w-4)), ""}
	browse := f.buttons()[2:]
	for i, x := range f.fields {
		label := muted.Render(pad(x.label, 18))
		if i == f.at {
			label = accent.Render(pad(x.label, 18))
		}
		line := " " + label + " " + m.z.Mark("formfield"+strconv.Itoa(i), pad(x.in.View(), max(w-36, 10)))
		if x.browse != pickNothing {
			line += " " + m.z.Mark(browse[0].id, button.Render("Browse ^B"))
			browse = browse[1:]
		}
		out = append(out, line, "")
	}
	if len(f.choices) > 0 {
		label := muted.Render(pad("Format", 18))
		if f.at == len(f.fields) {
			label = accent.Render(pad("Format", 18))
		}
		line := " " + label
		for i, c := range f.choices {
			mark := "( ) "
			if i == f.choice {
				mark = "(•) "
			}
			line += " " + m.z.Mark("formchoice"+strconv.Itoa(i), mark+c)
		}
		out = append(out, line, "")
	}
	wrap := func(s string, st lipgloss.Style) {
		if s != "" {
			out = append(out, strings.Split(st.Width(w-4).Render(" "+limit(clean(s))), "\n")...)
		}
	}
	if f.busy {
		out = append(out, accent.Render(" Working…"))
	} else {
		out = append(out, m.zoneButtons(f.buttons()[:2]))
	}
	out = append(out, "")
	wrap(f.err, lipgloss.NewStyle().Foreground(cFail))
	if f.note != nil {
		wrap(f.note(), muted)
	}
	return box(out, w, h, true)
}

func (f *colForm) key(msg tea.KeyPressMsg) tea.Cmd {
	switch k := msg.String(); k {
	case "esc":
		return f.cancel()
	case "tab", "down":
		return f.focus(f.at + 1)
	case "shift+tab", "up":
		return f.focus(f.at - 1)
	case "enter":
		if f.at < f.rows()-1 {
			return f.focus(f.at + 1)
		}
		return f.submit()
	case "ctrl+s":
		return f.submit()
	case "ctrl+b":
		if f.at < len(f.fields) && f.fields[f.at].browse != pickNothing {
			return f.browse(f.at)
		}
		return nil
	case "left", "right", "space":
		if f.at == len(f.fields) {
			step := 1
			if k == "left" {
				step = len(f.choices) - 1
			}
			f.choice = (f.choice + step) % len(f.choices)
			return nil
		}
	}
	return f.update(msg)
}

func (f *colForm) update(msg tea.Msg) tea.Cmd {
	if f.at >= len(f.fields) {
		return nil
	}
	var cmd tea.Cmd
	x := f.fields[f.at]
	x.in, cmd = x.in.Update(msg)
	return cmd
}

func (f *colForm) click(msg tea.MouseClickMsg) tea.Cmd {
	if cmd, ok := f.m.zoneClick(f.buttons(), msg); ok {
		return cmd
	}
	for i := range f.fields {
		if f.m.in("formfield"+strconv.Itoa(i), msg) {
			return f.focus(i)
		}
	}
	for i := range f.choices {
		if f.m.in("formchoice"+strconv.Itoa(i), msg) {
			f.choice = i
			f.focus(len(f.fields))
		}
	}
	return nil
}

func (f *colForm) wheel(delta int) {}

// ---------------------------------------------------------------- browser

type dirEntry struct {
	name       string
	dir        bool
	collection string // its name, when the folder holds one
}

type dirBrowser struct {
	m       *Model
	title   string
	dir     string
	mode    int
	entries []dirEntry
	problem string
	p       picker
	back    screen
	pick    func(path string)
	// opening makes a collection folder a choice rather than a folder to look into.
	opening bool
}

// maxEntries bounds what one folder lists.
const maxEntries = 2000

func (m *Model) browse(title, start string, mode int, back screen, pick func(string)) *dirBrowser {
	b := &dirBrowser{m: m, title: title, mode: mode, back: back, pick: pick, p: picker{id: "dirrow"}}
	b.enter(start)
	m.enterScreen(b)
	return b
}

func (b *dirBrowser) enter(dir string) {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	list, err := os.ReadDir(dir)
	b.dir, b.problem, b.p.at, b.p.top = dir, "", 0, 0
	b.entries = []dirEntry{{name: "..", dir: true}}
	if err != nil {
		b.problem = err.Error()
	}
	var files []dirEntry
	for _, e := range list {
		if len(b.entries)+len(files) > maxEntries {
			b.problem = "Too many entries to list them all; type the path instead"
			break
		}
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		isDir := e.IsDir()
		if e.Type()&os.ModeSymlink != 0 {
			st, err := os.Stat(p)
			isDir = err == nil && st.IsDir()
		}
		if isDir {
			name, _ := collection.NameOf(p)
			b.entries = append(b.entries, dirEntry{name: e.Name(), dir: true, collection: name})
		} else if b.mode == pickFile {
			files = append(files, dirEntry{name: e.Name()})
		}
	}
	b.entries = append(b.entries, files...)
}

func (b *dirBrowser) open(i int) tea.Cmd {
	if i < 0 || i >= len(b.entries) {
		return nil
	}
	e := b.entries[i]
	p := filepath.Join(b.dir, e.name)
	switch {
	case !e.dir || (b.opening && e.collection != ""):
		b.pick(p)
	default:
		from := filepath.Base(b.dir)
		b.enter(p)
		if e.name == ".." {
			b.p.at = max(slices.IndexFunc(b.entries, func(x dirEntry) bool { return x.name == from }), 0)
		}
	}
	return nil
}

func (b *dirBrowser) typePath() tea.Cmd {
	return b.m.prompt("Path", b.dir+string(filepath.Separator), func(s string) {
		p := expandHome(s)
		if st, err := os.Stat(p); err != nil {
			b.problem = err.Error()
		} else if !st.IsDir() {
			if b.mode == pickFile {
				b.pick(p)
			}
		} else if _, ok := collection.NameOf(p); ok && b.opening {
			b.pick(p)
		} else {
			b.enter(p)
		}
	})
}

func (b *dirBrowser) cancel() tea.Cmd {
	if b.back == nil {
		b.m.screen = nil
	} else {
		b.m.show(b.back)
	}
	return nil
}

func (b *dirBrowser) buttons() []zbutton {
	out := []zbutton{}
	if b.mode == pickFolder {
		label := "Choose this folder (s)"
		if b.opening {
			label = "Open this folder (s)"
		}
		out = append(out, zbutton{"dirhere", label, func() tea.Cmd { b.pick(b.dir); return nil }})
	}
	return append(out, zbutton{"dirpath", "Type a path (/)", b.typePath}, zbutton{"dircancel", "Cancel Esc", b.cancel})
}

func (b *dirBrowser) view(w, h int) string {
	m := b.m
	where := clean(b.dir)
	if n := len([]rune(where)) - (w - 6); n > 0 {
		where = "…" + string([]rune(where)[n+1:])
	}
	out := []string{accent.Render(" " + cut(clean(b.title), w-4)), " " + muted.Render(where), m.zoneButtons(b.buttons())}
	if b.problem != "" {
		out = append(out, " "+lipgloss.NewStyle().Foreground(cFail).Render(cut(clean(b.problem), w-4)))
	}
	out = append(out, b.p.view(m, len(b.entries), w-2, max(h-2-len(out), 1), func(i int) string {
		e := b.entries[i]
		s := " " + clean(e.name)
		if e.dir {
			s += string(filepath.Separator)
		}
		if e.collection != "" {
			s += accent.Render(fmt.Sprintf("  ● %s", clean(e.collection)))
		}
		return s
	})...)
	return box(out, w, h, true)
}

func (b *dirBrowser) key(msg tea.KeyPressMsg) tea.Cmd {
	switch k := msg.String(); k {
	case "esc":
		return b.cancel()
	case "enter", "right", "l":
		return b.open(b.p.at)
	case "left", "h", "backspace":
		return b.open(0)
	case "s":
		if b.mode == pickFolder {
			b.pick(b.dir)
		}
	case "/":
		return b.typePath()
	default:
		b.p.key(k, len(b.entries))
	}
	return nil
}

func (b *dirBrowser) click(msg tea.MouseClickMsg) tea.Cmd {
	if cmd, ok := b.m.zoneClick(b.buttons(), msg); ok {
		return cmd
	}
	if i, ok := b.p.click(b.m, msg, len(b.entries)); ok {
		return b.open(i)
	}
	return nil
}

func (b *dirBrowser) wheel(delta int)        { b.p.wheel(delta, len(b.entries)) }
func (b *dirBrowser) update(tea.Msg) tea.Cmd { return nil }

// ---------------------------------------------------------------- paths

func homeDir() string {
	h, _ := os.UserHomeDir()
	return h
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		return filepath.Join(homeDir(), p[1:])
	}
	return p
}

// existingDir resolves what was typed into a folder field.
func existingDir(typed string) (string, error) {
	if typed == "" {
		return "", errors.New("choose a folder")
	}
	dir, err := filepath.Abs(expandHome(typed))
	if err != nil {
		return "", err
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return "", fmt.Errorf("folder not found: %s", dir)
	}
	return dir, nil
}
