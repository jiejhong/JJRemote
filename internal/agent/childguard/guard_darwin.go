//go:build darwin

// Package childguard owns only dedicated macOS Agent child process groups.
package childguard

import (
	"errors"
	"os"
	"os/exec"
	"sync"
	"syscall"
)

// Darwin has no Linux Pdeathsig. A close-on-exec pipe keeps a small guardian
// alive in the same private process group as the native CLI. Gateway process
// exit closes the write end, so the guardian stops that group even after a hard
// kill. The group leader execs the actual native executable with its original
// arguments, environment, cwd and stdio; no user shell commands are evaluated.
const guardScript = `group=$$
(
    IFS= read -r unused <&3 || :
    kill -KILL -- "-$group" 2>/dev/null || :
) </dev/null >/dev/null 2>&1 &
exec 3<&-
exec "$@"`

type pending struct{ read, write *os.File }

var prepared sync.Map // *exec.Cmd => pending

func Prepare(cmd *exec.Cmd) error {
	if len(cmd.ExtraFiles) != 0 || cmd.Path == "" || len(cmd.Args) == 0 {
		return errors.New("invalid private Darwin child invocation")
	}
	r, w, e := os.Pipe()
	if e != nil {
		return e
	}
	original := append([]string{cmd.Path}, cmd.Args[1:]...)
	cmd.Path = "/bin/sh"
	cmd.Args = append([]string{"/bin/sh", "-c", guardScript, "jjremote-child"}, original...)
	cmd.ExtraFiles = []*os.File{r}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	prepared.Store(cmd, pending{r, w})
	return nil
}

// Abort releases descriptors if process start or ownership acquisition fails.
func Abort(cmd *exec.Cmd) {
	if v, ok := prepared.LoadAndDelete(cmd); ok {
		p := v.(pending)
		_ = p.read.Close()
		_ = p.write.Close()
	}
}

func Own(cmd *exec.Cmd) (func(), error) {
	v, ok := prepared.LoadAndDelete(cmd)
	if !ok || cmd.Process == nil {
		if ok {
			p := v.(pending)
			_ = p.read.Close()
			_ = p.write.Close()
		}
		return nil, errors.New("private Darwin child preparation missing")
	}
	p := v.(pending)
	_ = p.read.Close()
	var once sync.Once
	return func() { once.Do(func() { _ = p.write.Close() }) }, nil
}
