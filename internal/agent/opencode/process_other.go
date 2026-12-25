//go:build !windows && !linux

package opencode

import (
	"errors"
	"os/exec"
)

func prepareChild(_ *exec.Cmd) {}
func ownChild(_ *exec.Cmd) (func(), error) {
	return nil, errors.New("native OpenCode lifecycle only verified on Windows/Linux")
}
