//go:build linux || darwin

package main

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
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
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		f.Close()
		return nil, errors.New("JJRemote data directory already locked")
	}
	return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); _ = f.Close() }, nil
}
