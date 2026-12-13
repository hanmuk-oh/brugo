package collection

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// Bruno's workspace.yml lists the collections of a workspace. It is read and edited line by line,
// so that everything brugo doesn't touch stays byte for byte as Bruno (or the user) wrote it.

// Member is one collection listed in a workspace.
type Member struct {
	Name, Path string // as written
	Dir        string // Path resolved on this machine
	from, to   int    // the entry's lines
}

// IsWorkspace reports whether dir holds a workspace.yml.
func IsWorkspace(dir string) bool { return isWorkspace(dir) }

// WorkspaceName is the workspace's display name.
func WorkspaceName(dir string) string {
	b, _ := os.ReadFile(filepath.Join(dir, "workspace.yml"))
	if name := ymlMeta(string(b)).name; name != "" {
		return name
	}
	return filepath.Base(dir)
}

// CreateWorkspace makes a workspace folder called name in parent.
func CreateWorkspace(parent, name string) (string, error) {
	name = strings.TrimSpace(name)
	folder := FolderName(name)
	if folder == "" {
		return "", errors.New("enter a name for the workspace")
	}
	if st, err := os.Stat(parent); err != nil || !st.IsDir() {
		return "", fmt.Errorf("folder not found: %s", parent)
	}
	dir := filepath.Join(parent, folder)
	if err := os.Mkdir(dir, 0o755); err != nil {
		return "", err
	}
	if err := os.Mkdir(filepath.Join(dir, "environments"), 0o755); err != nil {
		return "", err
	}
	text := "opencollection: 1.0.0\ninfo:\n  name: " + yamlString(name) + "\n  type: workspace\n\ncollections:\n\nspecs:\n\ndocs: ''\n"
	return dir, os.WriteFile(filepath.Join(dir, "workspace.yml"), []byte(text), 0o644)
}

// yamlString quotes s; a JSON string is a valid YAML double-quoted scalar.
func yamlString(s string) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

type workspaceFile struct {
	path  string
	lines []string
	eol   string
	head  int // the "collections:" line, -1 = none
	end   int // first line after the section
	items []Member
}

func readWorkspace(dir string) (*workspaceFile, error) {
	w := &workspaceFile{path: filepath.Join(dir, "workspace.yml"), eol: "\n", head: -1}
	b, err := os.ReadFile(w.path)
	if err != nil {
		return nil, err
	}
	if strings.Contains(string(b), "\r\n") {
		w.eol = "\r\n"
	}
	w.lines = strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	for i, l := range w.lines {
		rest, ok := strings.CutPrefix(l, "collections:")
		if !ok {
			continue
		}
		switch strings.TrimSpace(rest) {
		case "", "[]":
		default:
			return nil, fmt.Errorf("%s: unsupported layout of \"collections\"", w.path)
		}
		w.head, w.end = i, i+1
		break
	}
	if w.head < 0 {
		return w, nil
	}
	itemIndent := -1
	for i := w.head + 1; i < len(w.lines); i++ {
		t := strings.TrimLeft(w.lines[i], " ")
		indent := len(w.lines[i]) - len(t)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		dash := t == "-" || strings.HasPrefix(t, "- ")
		if indent == 0 && !dash {
			break // the next top-level key
		}
		if dash && (itemIndent < 0 || indent == itemIndent) {
			itemIndent = indent
			w.items = append(w.items, Member{from: i})
			t = strings.TrimSpace(t[1:])
		}
		if len(w.items) == 0 {
			continue
		}
		m := &w.items[len(w.items)-1]
		m.to, w.end = i+1, i+1
		if k, v, ok := strings.Cut(t, ":"); ok {
			switch strings.TrimSpace(k) {
			case "name":
				m.Name = unquote(v)
			case "path":
				m.Path = unquote(v)
			}
		}
	}
	for i := range w.items {
		w.items[i].Dir = resolveMember(dir, w.items[i].Path)
	}
	return w, nil
}

func (w *workspaceFile) write() error {
	tmp := w.path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(w.lines, w.eol)), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, w.path)
}

// Members lists the collections of the workspace in dir.
func Members(dir string) ([]Member, error) {
	w, err := readWorkspace(dir)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(w.items, func(m Member) bool { return m.Path == "" }), nil
}

// AddMember lists the collection at root in the workspace, if it isn't already.
func AddMember(dir, root, name string) error {
	w, err := readWorkspace(dir)
	if err != nil {
		return err
	}
	for _, m := range w.items {
		if samePath(m.Dir, root) {
			return nil
		}
	}
	entry := []string{"  - name: " + yamlString(name), "    path: " + yamlString(memberPath(dir, root))}
	at := w.end
	switch {
	case w.head < 0:
		for len(w.lines) > 0 && w.lines[len(w.lines)-1] == "" {
			w.lines = w.lines[:len(w.lines)-1]
		}
		w.lines = append(w.lines, "", "collections:")
		w.lines = append(w.lines, entry...)
		w.lines = append(w.lines, "")
		return w.write()
	case len(w.items) == 0:
		w.lines[w.head], at = "collections:", w.head+1
	default: // match the indentation already there
		first := w.lines[w.items[0].from]
		pad := first[:len(first)-len(strings.TrimLeft(first, " "))]
		entry = []string{pad + strings.TrimPrefix(entry[0], "  "), pad + strings.TrimPrefix(entry[1], "  ")}
	}
	w.lines = slices.Insert(w.lines, at, entry...)
	return w.write()
}

// RemoveMember takes the collection at root off the workspace's list. Its files stay.
func RemoveMember(dir, root string) error {
	w, err := readWorkspace(dir)
	if err != nil {
		return err
	}
	changed := false
	for _, m := range slices.Backward(w.items) {
		if samePath(m.Dir, root) {
			w.lines = slices.Delete(w.lines, m.from, m.to)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return w.write()
}

// RenameMember updates the listed name of the collection at root.
func RenameMember(dir, root, name string) error {
	w, err := readWorkspace(dir)
	if err != nil {
		return err
	}
	changed := false
	for _, m := range w.items {
		if !samePath(m.Dir, root) {
			continue
		}
		for i := m.from; i < m.to; i++ {
			if k, _, ok := strings.Cut(w.lines[i], "name:"); ok && strings.Trim(k, " -") == "" {
				w.lines[i], changed = k+"name: "+yamlString(name), true
			}
		}
	}
	if !changed {
		return nil
	}
	return w.write()
}

func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	a, b = resolved(a), resolved(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// resolveMember turns a path from workspace.yml into one that works here. Under WSL the Windows
// app's workspace holds Windows paths (C:/…, //wsl.localhost/distro/…).
func resolveMember(workspace, p string) string {
	if p == "" {
		return ""
	}
	p = strings.ReplaceAll(p, `\`, "/")
	if runtime.GOOS == "linux" {
		for _, prefix := range []string{"//wsl.localhost/", "//wsl$/"} {
			if rest, ok := strings.CutPrefix(p, prefix); ok {
				if _, path, ok := strings.Cut(rest, "/"); ok {
					return filepath.Clean("/" + path)
				}
			}
		}
		if len(p) > 2 && p[1] == ':' && p[2] == '/' {
			return filepath.Clean("/mnt/" + strings.ToLower(p[:1]) + p[2:])
		}
	}
	p = filepath.FromSlash(p)
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(workspace, p)
}

// memberPath is what to write for root: relative inside the workspace, and in Windows form for a
// workspace on a Windows drive seen from WSL, so the Windows app can follow it.
func memberPath(workspace, root string) string {
	if rel, err := filepath.Rel(workspace, root); err == nil && within(workspace, root) && rel != "." {
		return filepath.ToSlash(rel)
	}
	if runtime.GOOS == "linux" && winDrive(workspace) != "" {
		if d := winDrive(root); d != "" {
			return strings.ToUpper(d) + ":" + root[len("/mnt/x"):]
		}
		if distro := os.Getenv("WSL_DISTRO_NAME"); distro != "" {
			return "//wsl.localhost/" + distro + root
		}
	}
	return filepath.ToSlash(root)
}

// winDrive is the drive letter of a /mnt/<letter>/ path.
func winDrive(p string) string {
	if rest, ok := strings.CutPrefix(p, "/mnt/"); ok && len(rest) > 1 && rest[1] == '/' {
		return rest[:1]
	}
	return ""
}
