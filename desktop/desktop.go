// Package desktop hands things to the system's own programs: a file to its default one, a path to the
// file manager. It knows about Windows from inside WSL.
package desktop

import (
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// OnWSL reports Linux under Windows.
var OnWSL = sync.OnceValue(func() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	b, err := os.ReadFile("/proc/sys/kernel/osrelease")
	return err == nil && strings.Contains(strings.ToLower(string(b)), "microsoft")
})

// Openable are the types a body may be opened as. Anything else gets .bin or .txt, so that a
// server can't have its response run by the file manager (.exe, .js, .bat, .lnk…).
var Openable = map[string]string{
	"application/pdf": "pdf", "application/zip": "zip", "application/gzip": "gz",
	"application/json": "json", "application/xml": "xml", "text/xml": "xml", "text/csv": "csv",
	"text/plain": "txt", "text/html": "html",
	"image/png": "png", "image/jpeg": "jpg", "image/gif": "gif", "image/webp": "webp",
	"image/bmp": "bmp", "image/svg+xml": "svg", "image/x-icon": "ico", "image/tiff": "tiff",
	"audio/mpeg": "mp3", "audio/mp3": "mp3", "audio/wav": "wav", "audio/x-wav": "wav", "audio/wave": "wav",
	"audio/ogg": "ogg", "audio/flac": "flac", "audio/aac": "aac", "audio/mp4": "m4a", "audio/webm": "weba",
	"video/mp4": "mp4", "video/webm": "webm", "video/ogg": "ogv", "video/quicktime": "mov",
	"video/x-msvideo": "avi", "video/x-matroska": "mkv",
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document":   "docx",
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         "xlsx",
	"application/vnd.openxmlformats-officedocument.presentationml.presentation": "pptx",
}

// Extension is the one a body of this type is written with before it is opened.
func Extension(contentType string, binary bool) string {
	if ext := Openable[contentType]; ext != "" {
		return ext
	}
	if binary {
		return "bin"
	}
	return "txt"
}

// OpenCommand is how this system opens a file with its default program.
func OpenCommand(path string) (*exec.Cmd, error) {
	switch {
	case runtime.GOOS == "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", path), nil
	case runtime.GOOS == "darwin":
		return exec.Command("open", path), nil
	case OnWSL():
		win, err := exec.Command("wslpath", "-w", path).Output()
		if err == nil {
			if explorer, err := exec.LookPath("explorer.exe"); err == nil {
				return exec.Command(explorer, strings.TrimSpace(string(win))), nil
			}
		}
	}
	if p, err := exec.LookPath("xdg-open"); err == nil {
		return exec.Command(p, path), nil
	}
	return nil, errors.New("no program to open files with (xdg-open is not installed)")
}

// WindowsRevealLine is explorer's whole command line. It splits on commas outside quotes, and
// wants the quotes around the path alone, which Go's own quoting of "/select,path" doesn't do.
// Windows paths can't contain quotes.
func WindowsRevealLine(path string, isDir bool) string {
	if isDir {
		return `explorer.exe "` + path + `"`
	}
	return `explorer.exe /select,"` + path + `"`
}

// WSLRevealArgs is the same for explorer started from WSL, where the command line is made for
// us and only an argument with a space or tab gets quotes. A path with a comma and neither is
// given a trailing space, which Windows drops from a file name.
func WSLRevealArgs(win string, isDir bool) []string {
	if strings.ContainsAny(win, ",;=") && !strings.ContainsAny(win, " \t") {
		win += " "
	}
	if isDir {
		return []string{win}
	}
	return []string{"/select,", win}
}

// RevealCommands are what may show path, the preferred first. None of them opens a file.
func RevealCommands(path string, isDir bool) ([]*exec.Cmd, error) {
	switch {
	case runtime.GOOS == "windows":
		cmd := exec.Command("explorer.exe")
		setCommandLine(cmd, WindowsRevealLine(path, isDir))
		return []*exec.Cmd{cmd}, nil
	case runtime.GOOS == "darwin":
		if isDir { // a plain "open" would launch a folder named like an app
			return []*exec.Cmd{exec.Command("open", "-a", "Finder", path)}, nil
		}
		return []*exec.Cmd{exec.Command("open", "-R", path)}, nil
	case OnWSL():
		win, err := exec.Command("wslpath", "-w", path).Output()
		if err == nil {
			if explorer, err := exec.LookPath("explorer.exe"); err == nil {
				args := WSLRevealArgs(strings.TrimRight(string(win), "\r\n"), isDir)
				return []*exec.Cmd{exec.Command(explorer, args...)}, nil
			}
		}
	}
	var cmds []*exec.Cmd
	dir := path
	if !isDir {
		dir = filepath.Dir(path)
		if p, err := exec.LookPath("dbus-send"); err == nil {
			uri := (&url.URL{Scheme: "file", Path: path}).String()
			cmds = append(cmds, exec.Command(p, "--session", "--print-reply", "--dest=org.freedesktop.FileManager1",
				"/org/freedesktop/FileManager1", "org.freedesktop.FileManager1.ShowItems",
				"array:string:"+strings.ReplaceAll(uri, ",", "%2C"), "string:")) // dbus-send splits arrays on commas
		}
	}
	if p, err := exec.LookPath("xdg-open"); err == nil {
		cmds = append(cmds, exec.Command(p, dir))
	}
	if len(cmds) == 0 {
		return nil, errors.New("no program to show files with (xdg-open is not installed)")
	}
	return cmds, nil
}

// StartFirst starts the first command that works.
func StartFirst(cmds []*exec.Cmd) error {
	cmd, rest := cmds[0], cmds[1:]
	if err := cmd.Start(); err != nil {
		if len(rest) > 0 {
			return StartFirst(rest)
		}
		return err
	}
	go func() { // explorer.exe reports failure even when it worked, and has nothing to fall back to
		if cmd.Wait() != nil && len(rest) > 0 {
			_ = StartFirst(rest)
		}
	}()
	return nil
}
