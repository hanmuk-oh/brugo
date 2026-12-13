package tui

import (
	"strings"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
)

// Small parts the screens share: a row of buttons, and a screen that shows a text.

type zbutton struct {
	id, label string
	do        func() tea.Cmd
}

func (m *Model) zoneButtons(list []zbutton) string {
	var out []string
	for _, b := range list {
		out = append(out, m.z.Mark(b.id, button.Render(b.label)))
	}
	return " " + strings.Join(out, " ")
}

func (m *Model) zoneClick(list []zbutton, msg tea.MouseClickMsg) (tea.Cmd, bool) {
	for _, b := range list {
		if msg.Button == tea.MouseLeft && m.in(b.id, msg) {
			return b.do(), true
		}
	}
	return nil, false
}

// enterScreen is show, but asks first when the screen being left has unsaved work.
func (m *Model) enterScreen(s screen) {
	if u, ok := m.screen.(unsaved); ok && u.dirty() {
		m.confirm("Discard the unsaved changes?", func() tea.Cmd { m.screen = nil; m.show(s); return nil })
		return
	}
	m.show(s)
}

// readerScreen shows a long text; Esc goes back to where it was opened from.
type readerScreen struct {
	m     *Model
	title string
	vp    viewport.Model
	back  screen
	dock  bool // opened from the drawer, which gets the keys again
}

// read shows text, which must be clean already.
func (m *Model) reader(title, text string) {
	s := &readerScreen{m: m, title: title, back: m.screen, dock: m.dockFocus, vp: viewport.New()}
	s.vp.SoftWrap = true
	m.show(s)
	s.vp.SetContent(limit(text))
}

func (s *readerScreen) resize(w, h int) {
	s.vp.SetWidth(w - 2)
	s.vp.SetHeight(max(h-4, 1))
}

func (s *readerScreen) close() tea.Cmd {
	if s.back == nil {
		s.m.screen = nil
	} else {
		s.m.show(s.back)
	}
	s.m.dockFocus = s.dock
	return nil
}

func (s *readerScreen) buttons() []zbutton {
	return []zbutton{
		{"readcopy", "Copy (c)", func() tea.Cmd { s.m.status = "Copied"; return tea.SetClipboard(s.vp.GetContent()) }},
		{"readback", "Back Esc", s.close},
	}
}

func (s *readerScreen) view(w, h int) string {
	head := []string{accent.Render(" " + cut(clean(s.title), w-4)), s.m.zoneButtons(s.buttons())}
	return box(append(head, strings.Split(s.vp.View(), "\n")...), w, h, true)
}

func (s *readerScreen) key(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "q", "enter":
		return s.close()
	case "c", "ctrl+y":
		return s.buttons()[0].do()
	}
	return s.update(msg)
}

func (s *readerScreen) update(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	s.vp, cmd = s.vp.Update(msg)
	return cmd
}

func (s *readerScreen) click(msg tea.MouseClickMsg) tea.Cmd {
	cmd, _ := s.m.zoneClick(s.buttons(), msg)
	return cmd
}

func (s *readerScreen) wheel(delta int) { s.vp.SetYOffset(s.vp.YOffset() + delta) }
