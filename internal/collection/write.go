package collection

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// WriteKeepingMode replaces path atomically, following a symlink and keeping the permissions.
// A new file is private: .env usually holds credentials.
func WriteKeepingMode(path string, b []byte) error {
	mode := fs.FileMode(0o600)
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	tmp := fmt.Sprintf("%s.tmp-%d", path, os.Getpid())
	if err := os.WriteFile(tmp, b, mode); err != nil {
		return err
	}
	// The umask applied to the new file; put the old permissions back.
	if err := os.Chmod(tmp, mode); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
