//go:build linux

package opencode

import (
	"os/exec"
	"syscall"
)

func prepareChild(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	return nil
}
func ownChild(cmd *exec.Cmd) (func(), error) {
	// Only the private process group created by prepareChild is stopped.
	pid := cmd.Process.Pid
	return func() { _ = syscall.Kill(-pid, syscall.SIGKILL) }, nil
}

func abortChild(_ *exec.Cmd) {}
