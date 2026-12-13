package tui

// The runtime variables left by scripts: see them, delete one or all.

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

func init() {
	register(func(m *Model) []command {
		return []command{{title: "Runtime Variables…", detail: "what scripts set", do: m.openRuntimeVars}}
	})
}

// secretish guesses what should not be on screen until asked for.
var secretish = regexp.MustCompile(`(?i)secret|token|passw|api.?key|auth|cookie|credential|session|_key\b|_pass\b|^eyJ`)

type varsScreen struct {
	m      *Model
	vars   []runner.RuntimeVar
	err    string
	stamp  string
	list   picker
	reveal bool
}

func (m *Model) openRuntimeVars() tea.Cmd {
	s := &varsScreen{m: m, list: picker{id: "var"}}
	m.status = ""
	s.got(m.eng.RuntimeVars())
	m.show(s)
	return nil
}

func (s *varsScreen) got(vars []runner.RuntimeVar, err error) {
	s.stamp, s.err = s.m.eng.VarsStamp(), ""
	if err != nil {
		s.vars, s.err = nil, err.Error()
		return
	}
	slices.SortFunc(vars, func(a, b runner.RuntimeVar) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	s.vars = vars
	s.list.at = max(min(s.list.at, len(vars)-1), 0)
}

func (s *varsScreen) hidden(v runner.RuntimeVar) bool {
	return !s.reveal && v.Value != "" && (secretish.MatchString(v.Name) || secretish.MatchString(v.Value))
}

func (s *varsScreen) do(action string) tea.Cmd {
	m := s.m
	switch action {
	case "close":
		m.closeScreen()
	case "reload":
		s.got(m.eng.RuntimeVars())
	case "reveal":
		s.reveal = !s.reveal
	case "delete":
		if i := s.list.at; i >= 0 && i < len(s.vars) {
			s.got(m.eng.DeleteRuntimeVar(s.vars[i].Name))
		}
	case "copy":
		if i := s.list.at; i >= 0 && i < len(s.vars) {
			m.status = "Copied the value of " + s.vars[i].Name
			return tea.SetClipboard(s.vars[i].Value)
		}
	case "clear":
		if len(s.vars) > 0 {
			m.confirm("Delete all runtime variables?", func() tea.Cmd { s.got(m.eng.ClearRuntimeVars()); return nil })
		}
	}
	return nil
}

var varKeys = map[string]string{"esc": "close", "delete": "delete", "d": "delete", "C": "clear", "v": "reveal", "y": "copy", "ctrl+y": "copy", "r": "reload"}

func (s *varsScreen) key(msg tea.KeyPressMsg) tea.Cmd {
	if a, ok := varKeys[msg.String()]; ok {
		return s.do(a)
	}
	s.list.key(msg.String(), len(s.vars))
	return nil
}

func (s *varsScreen) click(msg tea.MouseClickMsg) tea.Cmd {
	for _, a := range []string{"delete", "clear", "reveal", "copy", "reload", "close"} {
		if s.m.in("varbtn:"+a, msg) {
			return s.do(a)
		}
	}
	s.list.click(s.m, msg, len(s.vars))
	return nil
}

func (s *varsScreen) wheel(delta int)        { s.list.wheel(delta/3, len(s.vars)) }
func (s *varsScreen) update(tea.Msg) tea.Cmd { return nil }

func (s *varsScreen) view(w, h int) string {
	m := s.m
	// A send may have changed them.
	if s.m.eng.VarsStamp() != s.stamp {
		s.got(m.eng.RuntimeVars())
	}
	in := w - 2
	detail := 5
	rows := max(h-2-3-detail, 1)
	nameW := min(max(in/3, 16), 30)
	list := s.list.view(m, len(s.vars), in, rows, func(i int) string {
		v := s.vars[i]
		value := strings.ReplaceAll(clean(cut(v.Value, 500)), "\n", "⏎")
		if s.hidden(v) {
			value = "••••••"
		}
		return " " + pad(clean(v.Name), nameW) + " " + pad(v.Kind, 8) + " " + value
	})
	var full []string
	if len(s.vars) == 0 {
		msg := " None yet. Scripts set them, e.g. bru.setVar(\"token\", res.body.token)."
		if s.err != "" {
			msg = " " + clean(s.err)
		}
		list[0] = muted.Render(msg)
	} else if v := s.vars[max(min(s.list.at, len(s.vars)-1), 0)]; !s.hidden(v) {
		text := v.Value
		if len(text) > 4000 {
			text = strings.ToValidUTF8(text[:4000], "") + " …"
		}
		full = strings.Split(ansi.Hardwrap(clean(text), in-2, true), "\n")
	} else {
		full = []string{muted.Render("hidden; v shows it")}
	}
	out := []string{accent.Render(" Runtime variables (" + strconv.Itoa(len(s.vars)) + ")")}
	out = append(out, list...)
	out = append(out, muted.Render(strings.Repeat("─", in)))
	for i := range detail {
		line := ""
		if i < len(full) {
			line = " " + full[i]
		}
		out = append(out, line)
	}
	out = append(out, m.buttons("varbtn", "delete", "Delete Del", "clear", "Clear all C", "reveal", "Show v", "copy", "Copy y", "reload", "Reload r", "close", "Close Esc"))
	return box(out, w, h, true)
}
