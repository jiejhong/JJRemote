//go:build !windows && !linux

package codex

import (
	"errors"
	"os/exec"
)

func prepareChild(_ *exec.Cmd) {}
func ownChild(_ *exec.Cmd) (func(), error) {
	return nil, errors.New("native Codex lifecycle only verified on Windows/Linux")
}
