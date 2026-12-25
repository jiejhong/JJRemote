//go:build windows

package main

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func lockData(dir string) (func(), error) {
	p := filepath.Join(dir, "gateway.lock")
	if fi, e := os.Lstat(p); e == nil && !fi.Mode().IsRegular() {
		return nil, errors.New("unsafe data lock path")
	}
	f, e := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	var locked windows.Overlapped
	h := windows.Handle(f.Fd())
	if e = windows.LockFileEx(h, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &locked); e != nil {
		f.Close()
		return nil, errors.New("JJRemote data directory already locked")
	}
	return func() { _ = windows.UnlockFileEx(h, 0, 1, 0, &locked); _ = f.Close() }, nil
}
