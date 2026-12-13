package tui

// Import and export, with Bruno's own converters (package convert).

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/hanmuk-oh/brugo/internal/collection"
	"github.com/hanmuk-oh/brugo/internal/runner"
)

// convert runs a conversion in the background; then runs on the UI goroutine.
func (m *Model) convert(op string, args map[string]any, f *colForm, then func(runner.Converted, error)) {
	f.busy = true
	go func() {
		out, err := runner.Convert(op, args)
		m.post(func() {
			f.busy = false
			then(out, err)
		})
	}()
}

func (m *Model) issues(title string, list []string) {
	if len(list) > 0 {
		m.reader(title, clean("Some of it could not be brought over:\n\n"+strings.Join(list, "\n")))
	}
}

func (m *Model) importCollection() {
	file := newColField("File to import", "", "Postman, Insomnia, OpenAPI, WSDL or Bruno", pickFile)
	where := newColField("Create in", m.newHome(), "Folder", pickFolder)
	name := newColField("Name (optional)", "", "Taken from the file", pickNothing)
	f := &colForm{title: "Import a collection", fields: []*colField{file, where, name}}
	f.note = func() string { return "Converted with Bruno's own converters." }
	f.ok = func() error {
		source := expandHome(file.value())
		if st, err := os.Stat(source); err != nil || st.IsDir() {
			return errors.New("choose the file to import")
		}
		source, err := filepath.Abs(source)
		if err != nil {
			return err
		}
		parent, err := existingDir(where.value())
		if err != nil {
			return err
		}
		args := map[string]any{"source": source, "parent": parent, "name": name.value()}
		m.convert("import", args, f, func(out runner.Converted, err error) {
			if err != nil {
				f.err = err.Error()
				m.status = "Import failed"
				return
			}
			if m.screen != screen(f) { // left meanwhile: list it without pulling the user away
				m.join(out.Root)
				m.status = "Imported to " + out.Root
				return
			}
			m.screen = nil
			m.switchTo(out.Root)
			m.join(out.Root)
			m.status = "Imported to " + out.Root
			m.issues("Imported with warnings", out.Issues)
		})
		return nil
	}
	m.openForm(f)
}

var exportFormats = []struct{ id, label, suffix string }{
	{"bruno", "Bruno (single JSON)", ".json"},
	{"postman", "Postman v2.1", ".postman_collection.json"},
}

func (m *Model) exportCollection() {
	root := m.col.Root
	name, ok := collection.NameOf(root)
	if !ok {
		name = filepath.Base(root)
	}
	where := newColField("Save in", filepath.Dir(root), "Folder", pickFolder)
	file := newColField("File name", "", "", pickNothing)
	f := &colForm{title: "Export " + name, fields: []*colField{where, file}, choices: []string{exportFormats[0].label, exportFormats[1].label}}
	fileName := func() string {
		if v := file.value(); v != "" {
			return v
		}
		return collection.FolderName(name) + exportFormats[f.choice].suffix
	}
	f.note = func() string {
		file.in.Placeholder = fileName()
		if m.dirtyCount() > 0 {
			return fmt.Sprintf("Unsaved changes in %d file(s) are not included.", m.dirtyCount())
		}
		return "Secret environment values are left out."
	}
	f.note()
	f.ok = func() error {
		dir, err := existingDir(where.value())
		if err != nil {
			return err
		}
		if strings.ContainsAny(fileName(), `/\`) {
			return errors.New("the file name can't contain a path")
		}
		target := filepath.Join(dir, fileName())
		format := exportFormats[f.choice].id
		run := func(overwrite bool) {
			args := map[string]any{"root": root, "format": format, "file": target, "overwrite": overwrite}
			m.convert("export", args, f, func(out runner.Converted, err error) {
				if err != nil {
					f.err = err.Error()
					m.status = "Export failed"
					return
				}
				if m.screen == screen(f) {
					m.screen = nil
					m.issues("Exported to "+out.File, out.Issues)
				}
				m.status = "Exported to " + out.File
			})
		}
		if st, err := os.Stat(target); err == nil {
			if st.IsDir() {
				return fmt.Errorf("%s is a folder", target)
			}
			m.confirm(clean("Replace "+filepath.Base(target)+"?"), func() tea.Cmd { run(true); return nil })
			return nil
		}
		run(false)
		return nil
	}
	m.openForm(f)
}

func init() {
	register(func(m *Model) []command {
		do := func(title string, f func()) command {
			return command{title: title, do: func() tea.Cmd { f(); return nil }}
		}
		return []command{do("Import Collection…", m.importCollection), do("Export Collection…", m.exportCollection)}
	})
}
