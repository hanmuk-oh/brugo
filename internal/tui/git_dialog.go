package tui

// The Git screen's own questions: unlike m.confirm they say exactly what is concerned, in a
// list that scrolls, and can offer choices.

import (
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

type gitAskButton struct {
	id, label, key string
	text           func() string // a label that changes
	on             func() bool   // of a choice: ticked
	do             func()
}

type gitAsk struct {
	title   string
	message func() string
	lines   func() []string
	input   *textinput.Model
	choices []gitAskButton // change what will happen; the question stays
	buttons []gitAskButton // answer it; the first is what Enter (and y) do
	top     int
}

// confirm asks yes or no, listing what the action concerns.
func (s *gitScreen) confirm(title, message string, lines []string, ok string, yes func()) {
	s.typing = false
	s.msg.Blur()
	s.ask = &gitAsk{title: title, message: func() string { return message }, lines: func() []string { return lines },
		buttons: []gitAskButton{{id: "ok", label: ok + " (y)", do: yes}}}
}

// answer closes the question and does what the button does.
func (s *gitScreen) answer(b gitAskButton) {
	s.ask = nil
	b.do()
}

func (s *gitScreen) askKey(msg tea.KeyPressMsg) tea.Cmd {
	a := s.ask
	k := msg.String()
	switch k {
	case "esc":
		s.ask = nil
		return nil
	case "enter":
		if len(a.buttons) > 0 {
			s.answer(a.buttons[0])
		}
		return nil
	case "up":
		a.top = max(a.top-1, 0)
		return nil
	case "down":
		a.top++
		return nil
	case "pgup":
		a.top = max(a.top-8, 0)
		return nil
	case "pgdown":
		a.top += 8
		return nil
	}
	if a.input != nil {
		return s.update(msg)
	}
	switch k {
	case "n":
		s.ask = nil
	case "y":
		if len(a.buttons) > 0 {
			s.answer(a.buttons[0])
		}
	default:
		for _, c := range a.choices {
			if c.key == k {
				c.do()
				return nil
			}
		}
		for _, b := range a.buttons {
			if b.key == k {
				s.answer(b)
				return nil
			}
		}
	}
	return nil
}

func (s *gitScreen) askClick(msg tea.MouseClickMsg) tea.Cmd {
	a, m := s.ask, s.m
	if msg.Button != tea.MouseLeft {
		return nil
	}
	for _, c := range a.choices {
		if m.in("gita:"+c.id, msg) {
			c.do()
			return nil
		}
	}
	for _, b := range a.buttons {
		if m.in("gita:"+b.id, msg) {
			s.answer(b)
			return nil
		}
	}
	if m.in("gita:cancel", msg) || !m.in("gitask", msg) {
		s.ask = nil
	}
	return nil
}

func (s *gitScreen) askView(w, h int) string {
	a, m := s.ask, s.m
	bw := min(w-2, 72)
	in := bw - 4
	var out []string
	add := func(l string) { out = append(out, " "+l) }
	for _, l := range wrapped(a.title, in, 2) {
		add(accent.Render(l))
	}
	if a.message != nil {
		if text := a.message(); text != "" {
			for _, l := range wrapped(text, in, 6) {
				add(l)
			}
		}
	}
	row := func(list []gitAskButton, extra string) []string {
		var rows []string
		line := ""
		put := func(b string) {
			if line != "" && lipgloss.Width(line)+1+lipgloss.Width(b) > in {
				rows, line = append(rows, line), ""
			}
			if line != "" {
				line += " "
			}
			line += b
		}
		for _, b := range list {
			label := b.label
			if b.text != nil {
				label = b.text()
			}
			style := button
			if b.on != nil && b.on() {
				style = button.Background(cAccent).Foreground(lipgloss.Color("#000000"))
			}
			put(m.z.Mark("gita:"+b.id, style.Render(label)))
		}
		if extra != "" {
			put(extra)
		}
		return append(rows, line)
	}
	if a.choices != nil {
		add("")
		for _, l := range row(a.choices, "") {
			add(l)
		}
	}
	if a.input != nil {
		a.input.SetWidth(in - 3)
		add("")
		add(a.input.View())
	}
	cancel := "Cancel (n)"
	if a.input != nil {
		cancel = "Cancel Esc"
	}
	foot := row(a.buttons, m.z.Mark("gita:cancel", button.Render(cancel)))
	if a.lines != nil {
		if lines := a.lines(); len(lines) > 0 {
			var all []string
			for _, l := range lines {
				all = append(all, strings.Split(clean(l), "\n")...)
			}
			// What is left of the height, less the borders, the blank lines and the buttons.
			n := max(h-2-len(out)-len(foot)-3, 2)
			a.top = max(min(a.top, len(all)-n), 0)
			add("")
			for _, l := range all[a.top:min(a.top+n, len(all))] {
				add(muted.Render(cut(l, in)))
			}
			if len(all) > n {
				add(muted.Render(cut("↑↓ scroll · "+itoa(min(a.top+n, len(all)))+" of "+itoa(len(all)), in)))
			}
		}
	}
	add("")
	for _, l := range foot {
		add(l)
	}
	return m.z.Mark("gitask", box(out, bw, min(len(out)+2, h), true))
}
