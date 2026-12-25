//go:build darwin

package claude

import (
	"github.com/jiejhong/JJRemote/internal/agent/childguard"
	"os/exec"
)

func prepareChild(cmd *exec.Cmd) error       { return childguard.Prepare(cmd) }
func abortChild(cmd *exec.Cmd)               { childguard.Abort(cmd) }
func ownChild(cmd *exec.Cmd) (func(), error) { return childguard.Own(cmd) }
