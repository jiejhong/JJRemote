//go:build !windows && !linux && !darwin

package claude

import (
	"errors"
	"os/exec"
)

func prepareChild(_ *exec.Cmd) error { return nil }
func ownChild(_ *exec.Cmd) (func(), error) {
	return nil, errors.New("native Claude Code lifecycle only verified on Windows/Linux")
}

func abortChild(_ *exec.Cmd) {}
