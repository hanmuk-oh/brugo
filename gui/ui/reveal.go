package ui

import (
	"os"
	"path/filepath"
	"runtime"

	"github.com/hanmuk-oh/brugo/internal/desktop"
)

// Showing a request's file or a collection's folder in the system's file manager.

func revealLabel() string {
	switch {
	case runtime.GOOS == "windows" || desktop.OnWSL():
		return "Show in Explorer"
	case runtime.GOOS == "darwin":
		return "Reveal in Finder"
	}
	return "Show in file manager"
}

// showPath is replaced by tests.
var showPath = func(path string, isDir bool) error {
	cmds, err := desktop.RevealCommands(path, isDir)
	if err != nil {
		return err
	}
	return desktop.StartFirst(cmds)
}

// reveal shows a file selected in its folder, or opens a folder.
func (u *UI) reveal(path string) {
	path, err := filepath.Abs(path)
	var info os.FileInfo
	if err == nil {
		info, err = os.Stat(path)
	}
	if err == nil {
		err = showPath(path, info.IsDir())
	}
	if err != nil {
		u.summary = "Couldn't show it: " + err.Error()
	}
}

// revealItem is the menu entry for a tree row or a tab ("" or collectionSel: the collection).
func (u *UI) revealItem(key string) *menuItem {
	return item(revealLabel(), func() {
		if u.col == nil {
			return
		}
		if key == collectionSel {
			key = ""
		}
		u.reveal(filepath.Join(u.col.Root, filepath.FromSlash(key)))
	})
}
