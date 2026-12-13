package tui

// Outside a text field a plain letter is enough, so most things need no Ctrl, Alt or
// function key; "?" lists them all.

import (
	tea "charm.land/bubbletea/v2"
)

// letterKey takes the single-key shortcuts of the tree and the response.
func (m *Model) letterKey(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	tree := m.focus == focusTree
	if !tree && !(m.pane == nil && m.focus == focusResp) {
		return nil, false
	}
	switch msg.String() {
	case "?":
		m.openHelp()
	case "s":
		if n := m.node(m.sel); n != nil && n.IsDir {
			return m.openRunner(n.Rel), true
		}
		m.send(nil)
	case "e":
		m.envDrop()
	case "E":
		m.globalDrop()
	case "`":
		m.toggleDevtools()
	case "g":
		m.openGit(gitChanges)
	case "i":
		return m.openHistory(m.sel), true
	case "y":
		return m.copyBody(), true
	case "u":
		if m.pane == nil && m.doc() != nil {
			return m.setFocus(focusURL), true
		}
	case "b":
		if m.pane == nil && m.doc() != nil {
			return m.setFocus(focusEditor), true
		}
	case "pgup", "pgdown", "home", "end":
		if !tree {
			return nil, false // the response scrolls itself
		}
		step := map[string]int{"pgup": -m.treeRows(), "pgdown": m.treeRows(), "home": -len(m.col.Nodes), "end": len(m.col.Nodes)}
		m.move(step[msg.String()])
	case "+", "=":
		m.growRequest(1)
	case "-":
		m.growRequest(-1)
	case ">", ".":
		m.growTree(2)
	case "<", ",":
		m.growTree(-2)
	case "[":
		m.stepPage(-1)
	case "]":
		m.stepPage(1)
	case "x":
		if m.pane == nil {
			m.closePage(m.cur)
		}
	case "1", "2", "3", "4", "5", "6", "7", "8":
		i := int(msg.String()[0] - '1')
		if m.pane != nil {
			m.pane.setTab(settingsTabs[i])
		} else {
			m.numberTab(i)
		}
	case "/":
		if tree {
			return m.openPalette(""), true
		}
		return m.openSearch(), true
	default:
		if !tree {
			if msg.String() == "t" {
				m.resTab = (m.resTab + 1) % len(respTabs)
				m.showResult()
				return nil, true
			}
			return nil, false
		}
		switch msg.String() {
		case "n":
			return m.newRequest(), true
		case "N":
			return m.newFolder(), true
		case "r":
			return m.askRename(m.sel), true
		case "d":
			m.askDelete(m.sel)
		case "c":
			return m.showCode(), true
		case "f":
			m.nextTag()
		default:
			return nil, false
		}
	}
	return nil, true
}

// numberTab picks the i-th tab of the response if it has the focus, else of the request.
func (m *Model) numberTab(i int) {
	switch {
	case m.focus == focusResp:
		if i < len(respTabs) {
			m.resTab = i
			m.showResult()
		}
	case m.doc() != nil && i < len(m.tabs()):
		m.setTab(m.tabs()[i])
	}
}

var helpKeys = []struct{ keys, does string }{
	{"", "Tree and response (no modifier needed)"},
	{"↑↓ j k / ← → h l", "move / close, open a folder"},
	{"s  Enter", "send; s on a folder runs it"},
	{"n  N", "new request / folder"},
	{"r  d  m", "rename / delete / menu"},
	{"J K  H L", "move the item down, up / out, into"},
	{"1 … 8", "request tabs; 1 … 4 in the response"},
	{"[  ]  x", "previous, next open request / close it"},
	{"e  E", "environment / global environment"},
	{"f", "list only the requests with a tag, in turn"},
	{"/", "search requests and commands; in the response, find"},
	{"t  y", "response: next tab / copy"},
	{"u  b", "type in the URL / the request"},
	{"PgUp PgDn Home End", "a page up, down / first, last"},
	{"+  -   <  >", "request bigger, smaller / tree narrower, wider"},
	{"c  i  g", "generate code / history / Git"},
	{"`  F12", "dev tools drawer (F12 also while typing)"},
	{"Alt+↓  Alt+↑", "into the open drawer, and back"},
	{"?  q", "this help / quit"},
	{"", "Anywhere, also while typing"},
	{"Tab  Shift+Tab", "next, previous part (Tab indents in a box)"},
	{"Alt+← → ↑ ↓", "to the part on that side"},
	{"Esc", "back to the tree, cancel a request"},
	{"^R  ^S  ^N", "send / save / new request"},
	{"^P", "commands (Backspace: requests too)"},
	{"^Space", "complete"},
	{"^O  ^Z", "external editor / undo"},
	{"^F  ^Y", "find in the response / copy"},
	{"Alt+Y", "copy what the focused part shows"},
	{"Alt+M  Alt+T", "method / body or auth type"},
	{"Alt+1 … 8", "the same, also while typing"},
	{"Alt+N  Alt+P  Alt+W", "next, previous, close request"},
	{"Alt+V  Alt+= Alt+-", "side by side or stacked / resize the split"},
	{"Alt+S", "GraphQL documentation"},
	{"Alt+C", "collection settings: proxy, certificates…"},
	{"^Q", "quit"},
}

type helpScreen struct {
	m   *Model
	top int
	max int // the last top the drawn size allows
}

func (m *Model) openHelp() { m.enterScreen(&helpScreen{m: m}) }

func (s *helpScreen) buttons() []zbutton {
	return []zbutton{{"helpclose", "Close Esc", func() tea.Cmd { s.m.closeScreen(); return nil }}}
}

func (s *helpScreen) view(w, h int) string {
	rows := max(h-5, 1)
	s.max = max(len(helpKeys)-rows, 0)
	s.top = min(s.top, s.max)
	out := []string{accent.Render(" Keyboard shortcuts") + muted.Render(" · "+versionLabel()), s.m.zoneButtons(s.buttons()), ""}
	for _, k := range helpKeys[s.top:min(s.top+rows, len(helpKeys))] {
		if k.keys == "" {
			out = append(out, accent.Render(" "+k.does))
			continue
		}
		out = append(out, "   "+pad(k.keys, 22)+muted.Render(k.does))
	}
	if s.top < s.max {
		out[1] += muted.Render("  ↓ more")
	}
	return box(out, w, h, true)
}

func (s *helpScreen) wheel(delta int) { s.top = max(min(s.top+delta, s.max), 0) }

func (s *helpScreen) key(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "q", "?":
		s.m.closeScreen()
	case "up", "k":
		s.wheel(-1)
	case "down", "j":
		s.wheel(1)
	case "pgup":
		s.wheel(-10)
	case "pgdown", "space":
		s.wheel(10)
	}
	return nil
}

func (s *helpScreen) click(msg tea.MouseClickMsg) tea.Cmd {
	cmd, _ := s.m.zoneClick(s.buttons(), msg)
	return cmd
}

func (s *helpScreen) update(tea.Msg) tea.Cmd { return nil }

func init() {
	register(func(m *Model) []command {
		return []command{{title: "Keyboard Shortcuts", detail: "?", do: func() tea.Cmd { m.openHelp(); return nil }}}
	})
}
