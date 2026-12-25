//go:build linux || darwin

package handoff

import (
	"errors"
	"syscall"
)

func processExited(pid int) bool { return pid > 0 && errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) }
