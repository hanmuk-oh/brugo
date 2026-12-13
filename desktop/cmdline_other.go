//go:build !windows

package desktop

import "os/exec"

func setCommandLine(*exec.Cmd, string) {} // only Windows takes a command line
