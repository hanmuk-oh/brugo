package tui

// Screens that are a short list or form open as a window over the request, so it and the
// dev tools drawer stay in sight. The others take the whole area above the drawer.

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// floating marks a screen that fits in a window. It must not type through completion,
// which places its list by the screen's position.
type floating interface{ floats() }

func (*runScreen) floats()    {}
func (*loadScreen) floats()   {}
func (*sentScreen) floats()   {}
func (*prefScreen) floats()   {}
func (*helpScreen) floats()   {}
func (*cookieScreen) floats() {}
func (*varsScreen) floats()   {}
func (*codeScreen) floats()   {}

const floatX, floatY = 4, 1

// screenSize is what a screen is drawn into, and whether it is a window over the request.
func (m *Model) screenSize(s screen, l layout) (w, h int, float bool) {
	w, h = l.treeW+l.rightW, l.mainH
	if _, ok := s.(floating); !ok || w < 70 || h < 16 {
		return w, h, false
	}
	return w - 2*floatX, h - 2*floatY, true
}

// dim is the screen behind a window: its text without colors, muted, and nothing to click.
func dim(s string) string {
	lines := strings.Split(ansi.Strip(s), "\n")
	for i, l := range lines {
		lines[i] = muted.Render(l)
	}
	return strings.Join(lines, "\n")
}
