package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/hanmuk-oh/brugo/internal/collection"
	"github.com/hanmuk-oh/brugo/internal/runner"
)

// What can be done with a whole collection: rename, clone, remove, delete, import, export and
// git clone.

// job runs work in the background and applies then on the UI goroutine.
func (u *UI) job(work func(), then func()) {
	u.mgr.jobs++
	go func() {
		work()
		u.post(func() {
			u.mgr.jobs--
			then()
		})
	}()
}

// waitJobs blocks until no job is in flight (tests).
func (u *UI) waitJobs() {
	for u.mgr.jobs > 0 || u.pending > 0 {
		(<-u.events)()
	}
}

// convert runs a conversion after the file operations queued so far.
func (u *UI) convert(op string, args map[string]any, then func(runner.Converted, error)) {
	u.mgr.jobs++
	u.inOrder(func() {
		out, err := runner.Convert(op, args)
		u.post(func() {
			u.mgr.jobs--
			then(out, err)
		})
	})
}

func nameOr(root string) string {
	if name, ok := collection.NameOf(root); ok {
		return name
	}
	return filepath.Base(root)
}

// newHome is the suggested folder for new things.
func (u *UI) newHome() string {
	if ws := u.workspaceDir(); ws != "" {
		return ws
	}
	if u.col != nil {
		return filepath.Dir(u.col.Root)
	}
	return homeDir()
}

// browseField fills a form field from our file browser, or Explorer for folders on Windows.
func (u *UI) browseField(f *formField) {
	if u.invalidate == nil { // headless
		return
	}
	if u.dialog != nil {
		u.dialog.raise()
		return
	}
	set := func(path string) {
		f.ed.SetText(path)
		f.ed.SetCaret(f.ed.Len(), f.ed.Len())
	}
	start := f.value()
	if st, err := os.Stat(start); err != nil {
		start = u.newHome()
	} else if !st.IsDir() {
		start = filepath.Dir(start)
	}
	if f.browse == pickFolder && hasNativePicker {
		if u.picking {
			return
		}
		u.picking = true
		owner := u.hwnd
		go func() {
			path, ok, err := pickFolderNative(owner, "Choose a folder", start)
			u.post(func() {
				u.picking = false
				if err != nil {
					u.summary = "Folder dialog failed: " + err.Error()
				} else if ok {
					set(path)
				}
			})
		}()
		return
	}
	u.showDialog(f.browse, start, set)
}

func folderField(label, value string) *formField {
	f := newField(label, "Folder path", value)
	f.browse = pickFolder
	return f
}

// existingDir resolves what was typed into a folder field.
func existingDir(typed string) (string, error) {
	if typed == "" {
		return "", errors.New("choose a folder")
	}
	if rest, ok := strings.CutPrefix(typed, "~"); ok {
		typed = filepath.Join(homeDir(), rest)
	}
	dir, err := filepath.Abs(typed)
	if err != nil {
		return "", err
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return "", fmt.Errorf("folder not found: %s", dir)
	}
	return dir, nil
}

// ---------------------------------------------------------------- rename, clone, remove, delete

func (u *UI) renameCollection(root string) {
	old := nameOr(root)
	u.prompt("Rename Collection", old, "Rename", func(name string) {
		if name == old {
			return
		}
		u.setName(root, name, func() { u.summary = "Renamed to " + name })
	})
}

// setName writes a collection's name to its files and lists.
func (u *UI) setName(root, name string, then func()) {
	u.convert("rename", map[string]any{"root": root, "name": name}, func(_ runner.Converted, err error) {
		if err != nil {
			u.summary = "Error: " + err.Error()
			return
		}
		if ws := u.workspaceDir(); ws != "" {
			if err := collection.RenameMember(ws, root, name); err != nil {
				u.summary = "Error: " + err.Error()
				return
			}
		}
		if u.col != nil && u.col.Root == root {
			u.refresh(u.selected)
			u.checkDisk()
		}
		u.relist()
		then()
	})
}

func (u *UI) cloneCollection(root string) {
	name := newField("Name", "Collection name", nameOr(root)+" copy")
	where := folderField("Create in", filepath.Dir(root))
	f := &form{fields: []*formField{name, where}}
	f.note = func() string {
		s := ""
		if folder := collection.FolderName(name.value()); folder != "" {
			s = "Creates " + filepath.Join(where.value(), folder)
		}
		if n := u.unsavedIn(root); n > 0 {
			s += fmt.Sprintf("\nUnsaved changes in %d tab(s) are not copied.", n)
		}
		return s
	}
	u.form("Clone Collection", "", "Clone", false, f, func() error {
		folder := collection.FolderName(name.value())
		if folder == "" {
			return errors.New("enter a name for the copy")
		}
		parent, err := existingDir(where.value())
		if err != nil {
			return err
		}
		dst := filepath.Join(parent, folder)
		if u.col != nil && u.col.Root == root {
			u.waitOps() // a save still on its way belongs in the copy
		}
		if err := collection.Copy(root, dst); err != nil {
			return err
		}
		u.setName(dst, name.value(), func() {
			u.openGuarded(dst)
			u.summary = "Cloned to " + dst
		})
		return nil
	})
}

func (u *UI) removeCollection(root string) {
	if n := u.unsavedIn(root); n > 0 {
		u.confirm("Unsaved changes", fmt.Sprintf("%d open tab(s) of %q have unsaved changes. Remove it anyway? The files stay on disk.", n, nameOr(root)),
			"Discard and remove", true, func() { u.forget(root, false) })
		return
	}
	u.forget(root, false)
}

func (u *UI) deleteCollection(root string) {
	if err := collection.CheckDelete(root, homeDir()); err != nil {
		u.report("Can't delete this collection", err.Error(), nil)
		return
	}
	message := fmt.Sprintf("Delete %q and everything in this folder?\n\n%s\n\nThis can't be undone.", nameOr(root), root)
	if _, err := os.Stat(filepath.Join(root, ".git")); err == nil {
		message += " The folder is a git repository; its history goes too."
	}
	if n := u.unsavedIn(root); n > 0 {
		message += fmt.Sprintf(" %d tab(s) have unsaved changes.", n)
	}
	u.confirm("Delete Collection", message, "Delete", true, func() {
		if u.col != nil && u.col.Root == root {
			u.waitOps()
			if u.run != nil {
				u.run.Cancel()
			}
		}
		if err := collection.Delete(root); err != nil {
			u.report("Couldn't delete the collection", err.Error(), nil)
			return
		}
		u.forget(root, true)
		u.summary = "Deleted " + root
	})
}

// ---------------------------------------------------------------- import and export

func (u *UI) importCollection() {
	file := newField("File to import", "Postman, Insomnia, OpenAPI, WSDL or Bruno export", "")
	file.browse = pickFile
	where := folderField("Create in", u.newHome())
	name := newField("Name (optional)", "Taken from the file", "")
	f := &form{fields: []*formField{file, where, name}}
	u.form("Import Collection", "", "Import", false, f, func() error {
		source := file.value()
		if rest, ok := strings.CutPrefix(source, "~"); ok {
			source = filepath.Join(homeDir(), rest)
		}
		if st, err := os.Stat(source); err != nil || st.IsDir() {
			return errors.New("choose the file to import")
		}
		parent, err := existingDir(where.value())
		if err != nil {
			return err
		}
		args := map[string]any{"source": source, "parent": parent, "name": name.value()}
		progress := u.progress("Importing…", filepath.Base(source), func() []string { return []string{"Converting…"} })
		var out runner.Converted
		u.job(func() { out, err = runner.Convert("import", args) }, func() {
			shown := u.modal == progress
			if err != nil {
				if shown {
					f.err, u.modal = err.Error(), f.modal
				} else {
					u.summary = "Import failed: " + err.Error()
				}
				return
			}
			if !shown { // dismissed: list it without pulling the user away
				u.join(out.Root)
				u.summary = "Imported to " + out.Root
				return
			}
			u.modal = nil
			u.openGuarded(out.Root)
			u.summary = "Imported to " + out.Root
			if len(out.Issues) > 0 {
				u.report("Imported with warnings", "Some of the file could not be brought over:", out.Issues)
			}
		})
		return nil
	})
}

var exportFormats = []struct{ id, label, suffix string }{
	{"bruno", "Bruno (single JSON)", ".json"},
	{"postman", "Postman v2.1", ".postman_collection.json"},
}

func (u *UI) exportCollection(root string) {
	name := nameOr(root)
	where := folderField("Save in", filepath.Dir(root))
	file := newField("File name", "", "")
	f := &form{fields: []*formField{where, file}, choices: []string{exportFormats[0].label, exportFormats[1].label}}
	fileName := func() string {
		if v := file.value(); v != "" {
			return v
		}
		return collection.FolderName(name) + exportFormats[f.choice].suffix
	}
	f.note = func() string {
		file.hint = fileName()
		if n := u.unsavedIn(root); n > 0 {
			return fmt.Sprintf("Unsaved changes in %d tab(s) are not included.", n)
		}
		return "Secret environment values are left out."
	}
	file.hint = fileName()
	u.form("Export "+name, "", "Export", false, f, func() error {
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
			u.convert("export", args, func(out runner.Converted, err error) {
				if err != nil {
					u.report("Export failed", err.Error(), nil)
					return
				}
				u.summary = "Exported to " + out.File
				if len(out.Issues) > 0 {
					u.report("Exported", out.File, out.Issues)
				}
			})
		}
		if st, err := os.Stat(target); err == nil {
			if st.IsDir() {
				return fmt.Errorf("%s is a folder", target)
			}
			u.confirm("Replace file?", target+" already exists.", "Replace", true, func() { run(true) })
			return nil
		}
		run(false)
		return nil
	})
}

// ---------------------------------------------------------------- git clone

type cloneJob struct {
	modal  *modal
	cancel context.CancelFunc

	mu    sync.Mutex
	lines []string
}

func (j *cloneJob) add(line string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	// The progress meter repeats its line with a new percentage.
	if n := len(j.lines); n > 0 && strings.Contains(line, "%") {
		if head, _, ok := strings.Cut(line, ":"); ok && strings.HasPrefix(j.lines[n-1], head+":") {
			j.lines[n-1] = line
			return
		}
	}
	j.lines = append(j.lines, line)
}

func (j *cloneJob) tail() []string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.Clone(j.lines)
}

func (u *UI) gitClone() {
	url := newField("Repository URL", "https://… or git@host:team/repo.git", "")
	where := folderField("Clone into", u.newHome())
	name := newField("Folder name (optional)", "Taken from the URL", "")
	f := &form{fields: []*formField{url, where, name}}
	f.note = func() string {
		folder := name.value()
		if folder == "" {
			folder = collection.RepoName(url.value())
		}
		if folder == "" {
			return ""
		}
		return "Creates " + filepath.Join(where.value(), folder)
	}
	u.form("Clone Git Repository", "", "Clone", false, f, func() error {
		if err := runner.CheckGitURL(url.value()); err != nil {
			return err
		}
		parent, err := existingDir(where.value())
		if err != nil {
			return err
		}
		folder := name.value()
		if folder == "" {
			folder = collection.RepoName(url.value())
		}
		if folder == "" || folder != collection.FolderName(folder) {
			return errors.New("enter a folder name without slashes")
		}
		target := filepath.Join(parent, folder)
		if _, err := os.Lstat(target); err == nil {
			return fmt.Errorf("%s already exists", target)
		}
		u.runClone(url.value(), target, f)
		return nil
	})
}

func (u *UI) runClone(url, target string, f *form) {
	ctx, cancel := context.WithCancel(context.Background())
	j := &cloneJob{cancel: cancel}
	j.modal = u.progress("Cloning…", url, j.tail)
	u.mgr.clone = j
	var err error
	u.job(func() {
		err = runner.GitClone(ctx, url, target, func(line string) {
			j.add(line)
			if u.invalidate != nil {
				u.invalidate()
			}
		})
	}, func() {
		cancel()
		if u.mgr.clone != j { // dismissed
			return
		}
		u.mgr.clone = nil
		if err != nil {
			f.err, u.modal = err.Error(), f.modal
			return
		}
		u.modal = nil
		u.openCloned(target)
	})
}

// openCloned lists what a fresh clone contains and opens the first of it.
func (u *UI) openCloned(target string) {
	if collection.IsWorkspace(target) {
		u.useWorkspace(target)
		u.summary = "Cloned the workspace into " + target
		return
	}
	found := collection.FindCollections(target, 3)
	if len(found) == 0 {
		u.report("No Bruno collection found", "The repository was cloned to "+target+", but it has no opencollection.yml or bruno.json.", nil)
		return
	}
	for _, root := range found[1:] {
		u.join(root)
	}
	u.openGuarded(found[0])
	u.summary = "Cloned into " + target
	if len(found) > 1 {
		u.summary += fmt.Sprintf(" · %d collections", len(found))
	}
}
