//go:build !windows && !linux

package runner

import "os/exec"

func hideWindow(*exec.Cmd) {}
