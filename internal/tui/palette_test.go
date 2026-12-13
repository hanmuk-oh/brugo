package tui

import (
	"image/color"
	"testing"

	"charm.land/lipgloss/v2"
)

// The terminal takes the colours of the desktop app's dark theme, which follow the app icon.
func TestPaletteMatchesTheDesktopApp(t *testing.T) {
	for what, c := range map[string]struct {
		got  color.Color
		want string
	}{
		"accent": {cAccent, "#9d72ff"}, "line": {cLine, "#3a365a"}, "muted": {cMuted, "#a6a2c3"},
		"ok": {cOK, "#3fd08a"}, "fail": {cFail, "#ff7069"}, "put": {cPut, "#6aadff"},
		"post": {methodStyle("POST").GetForeground(), "#f2c14e"},
	} {
		if c.got != lipgloss.Color(c.want) {
			t.Errorf("%s = %v, want %s", what, c.got, c.want)
		}
	}
}
