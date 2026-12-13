package tui

// The request as code, from what the engine would send.

import (
	"strconv"
	"strings"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"

	"github.com/hanmuk-oh/brugo/internal/codegen"
)

type codeScreen struct {
	m    *Model
	req  codegen.Request
	lang int
	vp   viewport.Model
	note string
}

func (s *codeScreen) code() string { return s.req.Code(codegen.Langs[s.lang]) }

func (m *Model) showCode() tea.Cmd {
	d := m.doc()
	if d == nil {
		return nil
	}
	m.commit()
	out, err := m.eng.Call("prepare", map[string]any{"path": m.cur})
	if err != nil {
		m.status = err.Error()
		return nil
	}
	s := &codeScreen{m: m, req: codegen.From(mapOf(out, "request")), vp: viewport.New()}
	s.vp.SoftWrap = true
	if d.dirty() {
		s.note = "from the saved file: unsaved edits are not in it"
	}
	m.show(s)
	s.pick(0)
	return nil
}

func (s *codeScreen) pick(lang int) {
	s.lang = lang
	s.vp.SetContent(limit(clean(s.code())))
	s.vp.GotoTop()
}

func (s *codeScreen) resize(w, h int) {
	s.vp.SetWidth(w - 2)
	s.vp.SetHeight(max(h-4, 1))
}

func (s *codeScreen) copy() tea.Cmd {
	s.m.status = "Copied the code"
	return tea.SetClipboard(s.code())
}

func (s *codeScreen) key(msg tea.KeyPressMsg) tea.Cmd {
	n := len(codegen.Langs)
	switch k := msg.String(); k {
	case "esc", "f10":
		s.m.closeScreen()
	case "enter", "c", "ctrl+y":
		return s.copy()
	case "right", "tab":
		s.pick((s.lang + 1) % n)
	case "left", "shift+tab":
		s.pick((s.lang + n - 1) % n)
	case "1", "2", "3", "4", "alt+1", "alt+2", "alt+3", "alt+4":
		s.pick(int(k[len(k)-1] - '1'))
	default:
		return s.update(msg)
	}
	return nil
}

func (s *codeScreen) update(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	s.vp, cmd = s.vp.Update(msg)
	return cmd
}

func (s *codeScreen) click(msg tea.MouseClickMsg) tea.Cmd {
	for i := range codegen.Langs {
		if s.m.in("lang:"+strconv.Itoa(i), msg) {
			s.pick(i)
			return nil
		}
	}
	switch {
	case s.m.in("codecopy", msg):
		return s.copy()
	case s.m.in("codeclose", msg):
		s.m.closeScreen()
	}
	return nil
}

func (s *codeScreen) wheel(delta int) { s.vp.SetYOffset(s.vp.YOffset() + delta) }

func (s *codeScreen) view(w, h int) string {
	m := s.m
	bar := m.tabBar(codegen.Langs, s.lang, func(i int) string { return "lang:" + strconv.Itoa(i) })
	bar += "   " + m.z.Mark("codecopy", button.Render("Copy c")) + " " + m.z.Mark("codeclose", button.Render("Close Esc"))
	lines := append([]string{" " + accent.Render("Generate code") + "  " + muted.Render(s.note), bar}, strings.Split(s.vp.View(), "\n")...)
	return box(lines, w, h, true)
}
