package tui

// Renaming, cloning, deleting and git-cloning collections, from the collections list. Mirrors
// ui/actions.go.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/hanmuk-oh/brugo/internal/collection"
	"github.com/hanmuk-oh/brugo/internal/runner"
)

func collectionName(root string) string {
	if name, ok := collection.NameOf(root); ok {
		return name
	}
	return filepath.Base(root)
}

// unsavedIn counts what would be lost with the collection, open now or before.
func (m *Model) unsavedIn(root string) int {
	if root != m.col.Root {
		n := 0
		if s := m.stashed[root]; s != nil {
			for _, d := range s.docs {
				if d.dirty() {
					n++
				}
			}
		}
		return n
	}
	m.commit()
	return m.dirtyCount()
}

// selected is the collection under the cursor of the list.
func (s *listScreen) selected() (listRow, bool) {
	if s.workspaces || s.p.at < 0 || s.p.at >= len(s.rows) {
		return listRow{}, false
	}
	if r := s.rows[s.p.at]; !r.missing {
		return r, true
	}
	s.m.status = "No collection at " + s.rows[s.p.at].path + " any more"
	return listRow{}, false
}

func (s *listScreen) manageButtons() []zbutton {
	m := s.m
	with := func(f func(root string)) func() tea.Cmd {
		return func() tea.Cmd {
			if r, ok := s.selected(); ok {
				f(r.path)
			}
			return nil
		}
	}
	return []zbutton{
		{"colrename", "Rename (r)", func() tea.Cmd {
			if r, ok := s.selected(); ok {
				return s.renameCollection(r.path)
			}
			return nil
		}},
		{"colclone", "Clone (c)", with(m.cloneCollection)},
		{"coldelete", "Delete (D)", with(s.deleteCollection)},
		{"colgit", "Git clone (g)", func() tea.Cmd { m.gitCloneForm(); return nil }},
		{"colreveal", "Files (f)", with(m.revealPath)},
	}
}

// setName writes a collection's name to its files and lists, off the UI goroutine.
func (m *Model) setName(root, name string, then func()) {
	ws := m.activeWorkspace()
	go func() {
		_, err := runner.Convert("rename", map[string]any{"root": root, "name": name})
		m.post(func() {
			if err == nil && ws != "" {
				err = collection.RenameMember(ws, root, name)
			}
			if err != nil {
				m.status = "Error: " + err.Error()
				return
			}
			if m.col.Root == root {
				m.reloadAll()
			}
			then()
		})
	}()
}

func (s *listScreen) renameCollection(root string) tea.Cmd {
	m, old := s.m, collectionName(root)
	return m.prompt("Rename collection", old, func(name string) {
		if name == old {
			return
		}
		m.setName(root, name, func() {
			s.reload()
			m.status = "Renamed to " + name
		})
	})
}

func (m *Model) cloneCollection(root string) {
	name := newColField("Name", collectionName(root)+" copy", "Collection name", pickNothing)
	where := newColField("Create in", filepath.Dir(root), "Folder", pickFolder)
	f := &colForm{title: "Clone collection", fields: []*colField{name, where}}
	f.note = func() string {
		s := ""
		if folder := collection.FolderName(name.value()); folder != "" {
			s = "Creates " + filepath.Join(where.value(), folder)
		}
		if n := m.unsavedIn(root); n > 0 {
			s += fmt.Sprintf("\nUnsaved changes in %d file(s) are not copied.", n)
		}
		return s
	}
	f.ok = func() error {
		folder := collection.FolderName(name.value())
		if folder == "" {
			return errors.New("enter a name for the copy")
		}
		parent, err := existingDir(where.value())
		if err != nil {
			return err
		}
		dst := filepath.Join(parent, folder)
		if err := collection.Copy(root, dst); err != nil {
			return err
		}
		f.busy = true
		m.setName(dst, name.value(), func() {
			f.busy = false
			shown := m.screen == screen(f)
			if shown {
				m.screen = nil
				m.switchTo(dst)
			}
			m.join(dst)
			m.status = "Cloned to " + dst
		})
		return nil
	}
	m.openForm(f)
}

func (s *listScreen) deleteCollection(root string) {
	m := s.m
	home := homeDir()
	if err := collection.CheckDelete(root, home); err != nil {
		m.reader("Can't delete this collection", clean(err.Error()))
		return
	}
	next := ""
	if root == m.col.Root {
		if m.running != "" || m.runState.running() {
			m.status = "A request is still running; cancel it first"
			return
		}
		for _, r := range s.rows {
			if !r.missing && r.path != root {
				next = r.path
				break
			}
		}
		if next == "" {
			m.status = "That is the only collection listed; open another one first"
			return
		}
	}
	what := fmt.Sprintf("Delete %q and everything in %s? This can't be undone.", collectionName(root), root)
	if _, err := os.Stat(filepath.Join(root, ".git")); err == nil {
		what += " It is a git repository; its history goes too."
	}
	if n := m.unsavedIn(root); n > 0 {
		what += fmt.Sprintf(" %d file(s) have unsaved changes.", n)
	}
	m.confirm(clean(what), func() tea.Cmd {
		ws := m.activeWorkspace()
		if root == m.col.Root {
			to, f, ok := collection.FindRoot(next)
			if !ok {
				m.status = "No collection at " + next
				return nil
			}
			m.dropStreams("")
			m.load(to, f)
		}
		if err := collection.Delete(root); err != nil {
			m.reader("Couldn't delete the collection", clean(err.Error()))
			return nil
		}
		if ws != "" {
			if err := collection.RemoveMember(ws, root); err != nil {
				m.status = "Couldn't remove it from the workspace: " + err.Error()
			}
		}
		m.cfg.Collections = slices.DeleteFunc(m.cfg.Collections, func(d string) bool { return d == root })
		delete(m.cfg.Envs, root)
		delete(m.stashed, root)
		for k := range m.runState.hist {
			if strings.HasPrefix(k, root+"\x00") {
				delete(m.runState.hist, k)
			}
		}
		m.saveConfig()
		m.screen = nil
		m.openCollections()
		m.status = "Deleted " + root
		return nil
	})
}

// ---------------------------------------------------------------- git clone

func (m *Model) gitCloneForm() {
	url := newColField("Repository URL", "", "https://… or git@host:team/repo.git", pickNothing)
	where := newColField("Clone into", m.newHome(), "Folder", pickFolder)
	name := newColField("Folder name", "", "Taken from the URL", pickNothing)
	f := &colForm{title: "Clone a Git repository", fields: []*colField{url, where, name}}
	folder := func() string {
		if v := name.value(); v != "" {
			return v
		}
		return collection.RepoName(url.value())
	}
	var lines []string // what git last printed
	f.note = func() string {
		if f.busy {
			return strings.Join(lines, "\n") + "\nEsc cancels."
		}
		if dir := folder(); dir != "" {
			return "Creates " + filepath.Join(where.value(), dir)
		}
		return ""
	}
	f.ok = func() error {
		if err := runner.CheckGitURL(url.value()); err != nil {
			return err
		}
		parent, err := existingDir(where.value())
		if err != nil {
			return err
		}
		dir := folder()
		if dir == "" || dir != collection.FolderName(dir) {
			return errors.New("enter a folder name without slashes")
		}
		target := filepath.Join(parent, dir)
		if _, err := os.Lstat(target); err == nil {
			return fmt.Errorf("%s already exists", target)
		}
		ctx, cancel := context.WithCancel(context.Background())
		f.busy, f.abort, lines = true, cancel, nil
		source := url.value()
		go func() {
			err := runner.GitClone(ctx, source, target, func(line string) {
				m.post(func() {
					line = gitLine(runner.ScrubGit(line))
					// The progress meter repeats its line with a new percentage.
					if n := len(lines); n > 0 && strings.Contains(line, "%") {
						if head, _, ok := strings.Cut(line, ":"); ok && strings.HasPrefix(lines[n-1], head+":") {
							lines[n-1] = line
							return
						}
					}
					lines = append(lines, line)
					lines = lines[max(len(lines)-6, 0):]
				})
			})
			m.post(func() {
				cancelled := ctx.Err() != nil
				cancel()
				f.busy, f.abort = false, nil
				switch {
				case cancelled:
					m.status = "Clone cancelled"
				case err != nil:
					f.err, m.status = runner.ScrubGit(err.Error()), "Clone failed"
				default:
					m.openCloned(target, m.screen == screen(f))
				}
			})
		}()
		return nil
	}
	m.openForm(f)
}

// openCloned lists what a fresh clone contains and, if the user is still waiting, opens it.
func (m *Model) openCloned(target string, shown bool) {
	if collection.IsWorkspace(target) {
		if shown {
			m.screen = nil
			m.useWorkspace(target)
		}
		m.status = "Cloned the workspace into " + target
		return
	}
	found := collection.FindCollections(target, 3)
	if len(found) == 0 {
		m.status = "Cloned to " + target + ", but it has no opencollection.yml or bruno.json"
		if shown {
			m.screen = nil
		}
		return
	}
	if shown {
		m.screen = nil
		m.switchTo(found[0])
	}
	for _, root := range found {
		m.join(root)
	}
	m.status = "Cloned into " + target
	if len(found) > 1 {
		m.status += fmt.Sprintf(" · %d collections", len(found))
	}
}

func init() {
	register(func(m *Model) []command {
		return []command{{title: "Clone Git Repository…", do: func() tea.Cmd { m.gitCloneForm(); return nil }}}
	})
}
