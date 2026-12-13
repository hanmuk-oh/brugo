package tui

// Which external editor the text areas open in.

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// editorCommand is the editor of the preferences, else $VISUAL or $EDITOR,
// else vi (Notepad on Windows).
func editorCommand(pref string) []string {
	for _, v := range []string{pref, os.Getenv("VISUAL"), os.Getenv("EDITOR")} {
		if argv := splitCommand(v); len(argv) > 0 {
			// VS Code returns at once unless told to wait for the file.
			name := strings.TrimSuffix(strings.ToLower(filepath.Base(argv[0])), ".cmd")
			name = strings.TrimSuffix(name, ".exe")
			if (name == "code" || name == "code-insiders" || name == "codium") && !slices.Contains(argv, "--wait") && !slices.Contains(argv, "-w") {
				argv = append(argv, "--wait")
			}
			return argv
		}
	}
	if runtime.GOOS == "windows" {
		return []string{"notepad"}
	}
	return []string{"vi"}
}

// splitCommand splits at spaces; "double quotes" keep a path with spaces whole.
func splitCommand(s string) []string {
	var argv []string
	var word strings.Builder
	quoted, started := false, false
	for _, r := range s {
		switch {
		case r == '"':
			quoted, started = !quoted, true
		case !quoted && (r == ' ' || r == '\t'):
			if started {
				argv = append(argv, word.String())
				word.Reset()
				started = false
			}
		default:
			word.WriteRune(r)
			started = true
		}
	}
	if started {
		argv = append(argv, word.String())
	}
	return argv
}

type editorChoice struct{ command, label string }

// editorChoices are the editors offered by name.
func editorChoices() []editorChoice {
	list := []editorChoice{{"", "Default ($EDITOR, else vi)"}, {"code --wait", "VS Code"}, {"vim", "Vim"}, {"nano", "Nano"}}
	if runtime.GOOS == "windows" {
		list = []editorChoice{{"", "Default ($EDITOR, else Notepad)"}, {"code --wait", "VS Code"}, {"notepad", "Notepad"}}
	}
	return list
}
