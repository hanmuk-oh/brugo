package collection

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Operations on whole collection folders.

// NameOf is the collection's display name; ok is false if dir isn't a collection any more.
func NameOf(dir string) (string, bool) {
	for _, f := range []Format{OpenCollection, Bru} {
		b, err := os.ReadFile(filepath.Join(dir, f.marker()))
		if err != nil {
			continue
		}
		name := ""
		if f == OpenCollection {
			name = ymlMeta(string(b)).name
		} else {
			name = jsonName(b)
		}
		if name == "" {
			name = filepath.Base(dir)
		}
		return name, true
	}
	return "", false
}

// FindCollections lists the collection folders in dir, at most depth levels down.
func FindCollections(dir string, depth int) []string {
	if _, ok := NameOf(dir); ok {
		return []string{dir}
	}
	if depth <= 0 {
		return nil
	}
	var out []string
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") && e.Name() != "node_modules" {
			out = append(out, FindCollections(filepath.Join(dir, e.Name()), depth-1)...)
		}
	}
	return out
}

// FolderName turns a display name into a folder name that works on every platform.
func FolderName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || strings.ContainsRune(`\/:*?"<>|`, r) {
			return '-'
		}
		return r
	}, name)
	return strings.Trim(name, ". ")
}

func jsonName(b []byte) string {
	var v struct{ Name string }
	_ = json.Unmarshal(b, &v)
	return v.Name
}

// within reports whether path is dir or inside it.
func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func resolved(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	return filepath.Clean(path)
}

// isUsersFolder recognises where home directories live, Windows' one seen from WSL included.
func isUsersFolder(dir string) bool {
	p := filepath.ToSlash(strings.TrimPrefix(dir, filepath.VolumeName(dir)))
	if p == "/home" || p == "/Users" {
		return true
	}
	ok, _ := path.Match("/mnt/?/Users", p)
	return ok
}

// CheckDelete says why the folder of a collection may not be removed from disk. home is the
// user's home directory.
func CheckDelete(root, home string) error {
	if root == "" || !filepath.IsAbs(root) {
		return errors.New("not an absolute folder path")
	}
	st, err := os.Lstat(root)
	if err != nil {
		return err
	}
	if st.Mode()&fs.ModeSymlink != 0 || !st.IsDir() {
		return fmt.Errorf("%s is a link, not the collection folder itself", root)
	}
	real := resolved(root)
	if filepath.Dir(real) == real {
		return errors.New("refusing to delete a filesystem root")
	}
	if isUsersFolder(filepath.Dir(real)) {
		return errors.New("refusing to delete a user's home directory")
	}
	if home != "" && within(real, resolved(home)) {
		return errors.New("refusing to delete a home directory or a folder that contains it")
	}
	if isWorkspace(real) {
		return fmt.Errorf("%s is also a workspace folder", root)
	}
	if _, ok := NameOf(real); !ok {
		return fmt.Errorf("%s is not a Bruno collection folder", root)
	}
	return nil
}

// Delete removes the collection folder from disk, after CheckDelete.
func Delete(root string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("can't tell where the home directory is: %w", err)
	}
	if err := CheckDelete(root, home); err != nil {
		return err
	}
	return os.RemoveAll(root)
}

// Copy duplicates the collection folder src as dst, which must not exist. Version control data
// and dependencies stay behind.
func Copy(src, dst string) error {
	if _, ok := NameOf(src); !ok {
		return fmt.Errorf("%s is not a Bruno collection folder", src)
	}
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("%s already exists", dst)
	}
	if within(resolved(src), filepath.Join(resolved(filepath.Dir(dst)), filepath.Base(dst))) {
		return errors.New("can't copy a collection into itself")
	}
	src = resolved(src)
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		to := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			if d.Name() == ".git" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return os.Mkdir(to, 0o755)
		case d.Type()&fs.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, to)
		case d.Type().IsRegular():
			return copyFile(path, to)
		}
		return nil
	})
	if err != nil {
		_ = os.RemoveAll(dst) // ours: it did not exist
	}
	return err
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, st.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// RepoName is the folder git would make for url.
func RepoName(url string) string {
	url = strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(url), `\`, "/"), "/")
	url = strings.TrimSuffix(strings.TrimSuffix(url, "/.git"), ".git")
	if i := strings.LastIndexByte(url, ':'); i >= 0 {
		url = url[i+1:]
	}
	if url == "" {
		return ""
	}
	return FolderName(path.Base(url))
}
