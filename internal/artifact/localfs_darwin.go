//go:build darwin

package artifact

import "golang.org/x/sys/unix"

func localVolume(fd int) bool {
	var st unix.Statfs_t
	return unix.Fstatfs(fd, &st) == nil && st.Flags&unix.MNT_LOCAL != 0
}
