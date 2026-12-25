//go:build !windows && !linux && !darwin

package codex

import (
	"errors"
	"os/exec"
)

func prepareChild(_ *exec.Cmd) error { return nil }
func ownChild(_ *exec.Cmd) (func(), error) {
	return nil, errors.New("native Codex lifecycle only verified on Windows/Linux")
}

func abortChild(_ *exec.Cmd) {}
