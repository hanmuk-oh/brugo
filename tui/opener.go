package tui

// Opening a web page in the person's browser, from WSL too.

import (
	"errors"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// openBrowser is what sign-in opens its page with; tests replace it.
var openBrowser = openSystem

// browserCommands are the programs to try, in order; the address becomes the last argument.
// None of them is a shell, which would cut a link at its first "&".
func browserCommands(goos string, wsl bool, own string) [][]string {
	rundll := []string{"rundll32", "url.dll,FileProtocolHandler"}
	switch {
	case own != "":
		return [][]string{{own}}
	case goos == "windows":
		return [][]string{rundll}
	case goos == "darwin":
		return [][]string{{"open"}}
	case wsl:
		// The Windows default browser. wslview goes through PowerShell, so it comes second.
		return [][]string{{"/mnt/c/Windows/System32/rundll32.exe", rundll[1]}, {"wslview"}, {"xdg-open"}}
	}
	return [][]string{{"xdg-open"}}
}

func inWSL() bool {
	if os.Getenv("WSL_DISTRO_NAME") != "" {
		return true
	}
	b, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	return strings.Contains(strings.ToLower(string(b)), "microsoft")
}

func openSystem(link string) error {
	if u, err := url.Parse(link); err != nil || u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("not a web address")
	}
	err := errors.New("no browser found")
	for _, c := range browserCommands(runtime.GOOS, inWSL(), os.Getenv("BRUGO_BROWSER")) {
		cmd := exec.Command(c[0], append(c[1:], link)...)
		if e := cmd.Start(); e != nil {
			err = e
			continue
		}
		go cmd.Wait()
		return nil
	}
	return err
}
