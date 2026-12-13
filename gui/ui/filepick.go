package ui

import (
	"path/filepath"
	"strings"
)

// Choosing a file or folder for a setting.

// relPath is how a chosen path is stored: relative when it is inside the collection, so the
// collection still works on another machine.
func relPath(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return path
	}
	return filepath.ToSlash(rel)
}

// choosePath asks for a file (or a folder) and gives done the path to store.
func (u *UI) choosePath(folder bool, done func(string)) {
	if u.col == nil {
		return
	}
	root, gen := u.col.Root, u.gen
	finish := func(path string) {
		if gen == u.gen {
			done(relPath(root, path))
		}
	}
	if u.pathPicker != nil {
		u.pathPicker(folder, finish)
		return
	}
	if u.invalidate == nil { // headless
		return
	}
	mode, title := pickAny, "Choose File"
	if folder {
		mode, title = pickFolder, "Choose Folder"
	}
	if !hasNativePicker {
		if u.dialog != nil {
			u.dialog.raise()
			return
		}
		u.showDialog(mode, root, finish)
		return
	}
	if u.picking {
		return
	}
	u.picking = true
	owner := u.hwnd
	go func() {
		path, ok, err := pickNative(owner, title, root, folder)
		u.post(func() {
			u.picking = false
			switch {
			case err != nil:
				u.summary = "File dialog failed: " + err.Error()
			case ok:
				finish(path)
			}
		})
	}()
}
