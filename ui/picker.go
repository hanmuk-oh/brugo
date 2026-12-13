package ui

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"
)

// The file browser model: folder listing and Open / New Collection logic, no drawing.

type pickMode int

const (
	pickOpen pickMode = iota
	pickNew
	pickFolder // any folder, for a form field
	pickFile   // a file to import
	pickAny    // any file
)

type pickEntry struct {
	name, path string
	collection bool
	file       bool // only listed when choosing a file
	click      widget.Clickable
}

type pickPlace struct {
	name, path string
	click      widget.Clickable
}

type picker struct {
	mode     pickMode
	dir      string
	entries  []*pickEntry
	places   []*pickPlace
	selected int // index into entries, -1 = none
	err      string
	result   string // the chosen collection folder, once set the window closes
	closed   bool   // cancelled

	// create makes a collection and returns its root; it may block.
	create   func(parent, name string) (string, error)
	creating bool
	done     chan func()
	notify   func()

	pathEd, nameEd         widget.Editor
	upBtn, okBtn, cancel   widget.Clickable
	browseBtn              widget.Clickable
	browsing               bool    // the Explorer dialog is up
	hwnd                   uintptr // this window, owner of the Explorer dialog
	list                   widget.List
	focused, scrollToStart bool
}

func newPicker(mode pickMode, start string, create func(parent, name string) (string, error)) *picker {
	p := &picker{mode: mode, selected: -1, create: create, done: make(chan func(), 1)}
	p.pathEd.SingleLine, p.pathEd.Submit = true, true
	p.nameEd.SingleLine, p.nameEd.Submit = true, true
	p.list.Axis = layout.Vertical
	p.places = defaultPlaces(start)
	if abs, err := filepath.Abs(start); err == nil {
		start = abs
	}
	p.cd(start)
	if p.dir == "" {
		if home, err := os.UserHomeDir(); err == nil {
			p.cd(home)
		}
	}
	return p
}

func isCollection(dir string) bool {
	for _, marker := range []string{"opencollection.yml", "bruno.json"} {
		if st, err := os.Stat(filepath.Join(dir, marker)); err == nil && !st.IsDir() {
			return true
		}
	}
	return false
}

// cd shows dir. If it can't be read the current folder stays and err says why.
func (p *picker) cd(dir string) {
	dir = filepath.Clean(dir)
	list, err := os.ReadDir(dir)
	if err != nil {
		p.err = "Can't open " + dir
		var pe *fs.PathError
		if errors.As(err, &pe) {
			p.err += ": " + pe.Err.Error()
		}
		return
	}
	var out []*pickEntry
	for _, e := range list {
		name := e.Name()
		if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "$") {
			continue
		}
		full := filepath.Join(dir, name)
		isDir := e.IsDir()
		if e.Type()&fs.ModeSymlink != 0 {
			st, err := os.Stat(full)
			isDir = err == nil && st.IsDir()
		}
		if isDir {
			out = append(out, &pickEntry{name: name, path: full, collection: isCollection(full)})
		} else if p.mode == pickFile && importable(name) || p.mode == pickAny {
			out = append(out, &pickEntry{name: name, path: full, file: true})
		}
	}
	slices.SortFunc(out, func(a, b *pickEntry) int {
		if a.file != b.file { // folders first
			if a.file {
				return 1
			}
			return -1
		}
		return strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name))
	})
	p.dir, p.entries, p.selected, p.err = dir, out, -1, ""
	p.pathEd.SetText(dir)
	p.scrollToStart = true
}

func (p *picker) up() { p.cd(filepath.Dir(p.dir)) }

func (p *picker) move(delta int) {
	if len(p.entries) == 0 {
		return
	}
	if p.selected < 0 {
		p.selected = 0
		return
	}
	p.selected = min(max(p.selected+delta, 0), len(p.entries)-1)
}

func (p *picker) selectedEntry() *pickEntry {
	if p.selected < 0 || p.selected >= len(p.entries) {
		return nil
	}
	return p.entries[p.selected]
}

// okLabel is what the primary button will do right now.
func (p *picker) okLabel() string {
	if label, ok := p.fieldLabel(); ok {
		return label
	}
	switch {
	case p.mode == pickNew && p.creating:
		return "Creating…"
	case p.mode == pickNew:
		return "Create"
	case p.selectedEntry() != nil && !p.selectedEntry().collection:
		return "Enter folder"
	}
	return "Open"
}

// doubleClick opens a collection, otherwise enters the folder. In New mode it only navigates.
func (p *picker) doubleClick(e *pickEntry) {
	if e.file || p.mode == pickOpen && e.collection {
		p.result = e.path
		return
	}
	p.cd(e.path)
}

// accept is the primary button / Enter.
func (p *picker) accept() {
	if p.mode == pickNew {
		p.startCreate()
		return
	}
	if p.mode == pickFolder || p.mode == pickFile || p.mode == pickAny {
		p.acceptField()
		return
	}
	switch e := p.selectedEntry(); {
	case e != nil && e.collection:
		p.result = e.path
	case e != nil:
		p.cd(e.path)
	case isCollection(p.dir):
		p.result = p.dir
	default:
		p.err = "Pick a collection folder (marked COLLECTION)"
	}
}

func (p *picker) startCreate() {
	if p.creating || p.browsing {
		return
	}
	name, parent := strings.TrimSpace(p.nameEd.Text()), p.dir
	if name == "" {
		p.err = "Enter a name for the collection"
		return
	}
	p.creating, p.err = true, ""
	go func() {
		root, err := p.create(parent, name)
		p.done <- func() {
			p.creating = false
			if err != nil {
				p.err = err.Error()
				return
			}
			p.result = root
		}
		if p.notify != nil {
			p.notify()
		}
	}()
}

// browseNative picks the location with the Explorer dialog (Windows).
func (p *picker) browseNative() {
	if p.browsing || p.creating {
		return
	}
	p.browsing = true
	owner, start := p.hwnd, p.dir
	go func() {
		path, ok, err := pickFolderNative(owner, "Choose a location", start)
		p.done <- func() {
			p.browsing = false
			switch {
			case err != nil:
				p.err = "Folder dialog failed: " + err.Error()
			case ok:
				p.cd(path)
			}
		}
		if p.notify != nil {
			p.notify()
		}
	}()
}

// wait blocks until the pending create has finished (tests).
func (p *picker) wait() { (<-p.done)() }

func (p *picker) drain() {
	select {
	case f := <-p.done:
		f()
	default:
	}
}

// defaultPlaces are the shortcuts in the left rail.
func defaultPlaces(start string) []*pickPlace {
	var out []*pickPlace
	seen := map[string]bool{}
	add := func(name, path string) {
		abs, err := filepath.Abs(path)
		if err != nil || seen[abs] {
			return
		}
		if st, err := os.Stat(abs); err != nil || !st.IsDir() {
			return
		}
		seen[abs] = true
		out = append(out, &pickPlace{name: name, path: abs})
	}
	if home, err := os.UserHomeDir(); err == nil {
		add("Home", home)
		add("Documents", filepath.Join(home, "Documents"))
		add("Workspace", filepath.Join(home, "Workspace"))
	}
	add("Current folder", start)
	if runtime.GOOS == "windows" {
		for d := 'A'; d <= 'Z'; d++ {
			add(string(d)+": drive", string(d)+`:\`)
		}
	} else {
		add("Windows (C:)", "/mnt/c")
		add("File system", "/")
	}
	return out
}
