//go:build linux || darwin

package artifact

import (
	"fmt"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"strings"
)

func fileIdentity(f *os.File) (fileMeta, error) {
	if !localVolume(int(f.Fd())) {
		return fileMeta{}, ErrDenied
	}
	var st unix.Stat_t
	if e := unix.Fstat(int(f.Fd()), &st); e != nil {
		return fileMeta{}, e
	}
	info, e := f.Stat()
	if e != nil {
		return fileMeta{}, e
	}
	if !info.IsDir() && (!info.Mode().IsRegular() || st.Nlink != 1) {
		return fileMeta{}, ErrDenied
	}
	return fileMeta{fmt.Sprintf("%d:%d", st.Dev, st.Ino), info.Size(), info.ModTime().UnixNano(), info.IsDir()}, nil
}

// Walk from an opened absolute root using nofollow at every component.
// A directory rename/symlink replacement cannot change an already-open parent.
func openAbsolute(path string) (*os.File, error) {
	fd, e := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if e != nil {
		return nil, e
	}
	f := os.NewFile(uintptr(fd), "/")
	for _, p := range strings.Split(strings.TrimPrefix(filepath.Clean(path), "/"), "/") {
		if p == "" {
			continue
		}
		child, e := openChild(f, p, true)
		closeFile(f)
		if e != nil {
			return nil, e
		}
		f = child
	}
	return f, nil
}
func openChild(parent *os.File, name string, dir bool) (*os.File, error) {
	// Do not even open special files discovered in the configured directory.
	// The opened descriptor is checked again (including nofollow and nlink).
	var before unix.Stat_t
	if e := unix.Fstatat(int(parent.Fd()), name, &before, unix.AT_SYMLINK_NOFOLLOW); e != nil {
		return nil, e
	}
	kind := before.Mode & unix.S_IFMT
	if (dir && kind != unix.S_IFDIR) || (!dir && (kind != unix.S_IFREG || before.Nlink != 1)) {
		return nil, ErrDenied
	}

	flags := unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK
	if dir {
		flags |= unix.O_DIRECTORY
	}
	fd, e := unix.Openat(int(parent.Fd()), name, flags, 0)
	if e != nil {
		return nil, e
	}
	f := os.NewFile(uintptr(fd), name)
	m, e := fileIdentity(f)
	if e != nil || m.dir != dir {
		closeFile(f)
		return nil, ErrDenied
	}
	return f, nil
}
