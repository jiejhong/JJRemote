package device

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
)

type terminalTransport struct {
	reader io.Reader
	writer io.Writer
	stop   func()
	once   sync.Once
}

func (t *terminalTransport) Read(b []byte) (int, error) { return t.reader.Read(b) }
func (t *terminalTransport) Write(ctx context.Context, b []byte) ([]byte, error) {
	ch := make(chan error, 1)
	go func() {
		n, e := t.writer.Write(b)
		if e == nil && n != len(b) {
			e = io.ErrShortWrite
		}
		ch <- e
	}()
	select {
	case e := <-ch:
		return nil, e
	case <-ctx.Done():
		go t.Close()
		return nil, ctx.Err()
	}
}
func (t *terminalTransport) Close() error { t.once.Do(t.stop); return nil }
func terminalCmd(t Target, work string) (*exec.Cmd, error) {
	if !filepath.IsAbs(work) {
		return nil, errors.New("invalid terminal work directory")
	}
	if e := os.MkdirAll(work, 0700); e != nil {
		return nil, e
	}
	actual, e := filepath.EvalSymlinks(work)
	if e != nil || actual != filepath.Clean(work) {
		return nil, errors.New("terminal workspace must be private canonical directory")
	}
	cmd := exec.Command(t.Executable, t.Args...)
	cmd.Dir = work
	// Only a dedicated workspace and minimal system variables, never inherit keys.
	for _, k := range []string{"PATH", "SystemRoot", "WINDIR", "SystemDrive", "COMSPEC", "PATHEXT", "LANG", "LC_ALL"} {
		if v, ok := os.LookupEnv(k); ok {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	cmd.Env = append(cmd.Env, "HOME="+work, "USERPROFILE="+work, "APPDATA="+work, "LOCALAPPDATA="+work, "TERM=xterm")
	return cmd, nil
}
