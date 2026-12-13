//go:build !linux

package runner

import (
	"os/exec"
	"runtime"
	"strconv"
)

func ownGroup(cmd *exec.Cmd) { hideWindow(cmd) }

func untie(*exec.Cmd) {}

// killTree kills cmd and, on Windows, its children (bru.cmd starts node).
func killTree(cmd *exec.Cmd) {
	if runtime.GOOS == "windows" {
		k := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
		hideWindow(k)
		if k.Run() == nil {
			return
		}
	}
	_ = cmd.Process.Kill()
}
