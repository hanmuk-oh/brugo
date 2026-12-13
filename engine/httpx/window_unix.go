//go:build !windows

package httpx

import (
	"os"
	"os/exec"
)

// startBrowser runs exe with in and out as its fds 3 and 4.
func startBrowser(exe string, args []string, in, out *os.File) (kill, exited func(), err error) {
	cmd := exec.Command(exe, args...)
	cmd.ExtraFiles = []*os.File{in, out}
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	return func() { cmd.Process.Kill() }, func() { cmd.Wait() }, nil
}
