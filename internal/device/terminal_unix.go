//go:build !windows

package device

import (
	"github.com/creack/pty"
	"os"
	"syscall"
)

func openTerminal(t Target, work string) (transport, error) {
	cmd, e := terminalCmd(t, work)
	if e != nil {
		return nil, e
	}
	p, e := pty.StartWithSize(cmd, &pty.Winsize{Rows: 24, Cols: 80})
	if e != nil {
		return nil, e
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	_ = os.Chmod(work, 0700)
	return &terminalTransport{reader: p, writer: p, stop: func() {
		select {
		case <-done:
		default:
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		p.Close()
	}}, nil
}
