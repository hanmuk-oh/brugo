package runner

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// CheckGitURL refuses what git would not treat as a repository address.
func CheckGitURL(url string) error {
	switch {
	case strings.TrimSpace(url) == "":
		return errors.New("enter the repository URL")
	case strings.HasPrefix(strings.TrimSpace(url), "-"):
		return errors.New("a repository URL can't start with \"-\"")
	}
	return nil
}

// GitClone runs the system git to clone url into target, which must not exist yet. progress gets
// each line git prints. There is no shell and no terminal to prompt on.
func GitClone(ctx context.Context, url, target string, progress func(string)) error {
	if err := CheckGitURL(url); err != nil {
		return err
	}
	// Checked before git makes the target, which may be that very path.
	if local := strings.TrimSpace(url); filepath.IsAbs(local) {
		if _, err := os.Stat(local); err != nil {
			return fmt.Errorf("fatal: repository '%s' does not exist", local) // as git words it
		}
	}
	if _, err := os.Lstat(target); err == nil {
		return fmt.Errorf("%s already exists", target)
	}
	cmd := exec.CommandContext(ctx, "git", "-c", "protocol.ext.allow=never", "clone", "--progress", "--", strings.TrimSpace(url), target)
	ownGroup(cmd)
	untie(cmd)
	cmd.Cancel = func() error { killTree(cmd); return nil }
	cmd.WaitDelay = 2 * time.Second
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	// ssh must not wait for a password nobody can type, unless the user chose their own command.
	if os.Getenv("GIT_SSH_COMMAND") == "" && os.Getenv("GIT_SSH") == "" && !hasSSHCommand(ctx) {
		cmd.Env = append(cmd.Env, "GIT_SSH_COMMAND=ssh -o BatchMode=yes")
	}
	w := &lineWriter{line: progress}
	cmd.Stdout, cmd.Stderr = w, w
	err := cmd.Run()
	w.flush()
	if err == nil {
		return nil
	}
	_ = os.RemoveAll(target) // ours: it did not exist
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if len(w.errors) > 0 {
		return errors.New(strings.Join(w.errors, "\n"))
	}
	return fmt.Errorf("git clone: %w", err)
}

func hasSSHCommand(ctx context.Context) bool {
	cmd := exec.CommandContext(ctx, "git", "config", "--get", "core.sshCommand")
	ownGroup(cmd)
	untie(cmd)
	return cmd.Run() == nil
}

// lineWriter splits git's output on newlines and on the carriage returns of its progress meter.
type lineWriter struct {
	buf    []byte
	line   func(string)
	errors []string
}

func splitLines(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	if i := bytes.LastIndexAny(w.buf, "\r\n"); i >= 0 {
		w.emit(w.buf[:i+1])
		w.buf = append([]byte(nil), w.buf[i+1:]...)
	}
	return len(p), nil
}

func (w *lineWriter) flush() {
	w.emit(w.buf)
	w.buf = nil
}

func (w *lineWriter) emit(b []byte) {
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Split(splitLines)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if l == "" {
			continue
		}
		if strings.HasPrefix(l, "fatal:") || strings.HasPrefix(l, "error:") {
			w.errors = append(w.errors, l)
		}
		if w.line != nil {
			w.line(l)
		}
	}
}
