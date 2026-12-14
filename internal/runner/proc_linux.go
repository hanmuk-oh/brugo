package runner

import (
	"os/exec"
	"syscall"
)

// ownGroup puts cmd in its own process group and ties its life to ours.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
}

// untie drops the death signal for a long-lived child. The kernel sends it when the *thread*
// that started the child exits, which in Go can happen at any time; such a child
// exits by itself when its stdin closes.
func untie(cmd *exec.Cmd) { cmd.SysProcAttr.Pdeathsig = 0 }

// killTree kills the whole group.
func killTree(cmd *exec.Cmd) { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
