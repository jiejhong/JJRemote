//go:build windows

package artifact

import (
	"fmt"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"strings"
	"unsafe"
)

func fileIdentity(f *os.File) (fileMeta, error) {
	var x windows.ByHandleFileInformation
	if e := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &x); e != nil {
		return fileMeta{}, e
	}
	if x.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return fileMeta{}, ErrDenied
	}
	dir := x.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0
	if !dir && (x.NumberOfLinks != 1 || x.FileAttributes&windows.FILE_ATTRIBUTE_DEVICE != 0) {
		return fileMeta{}, ErrDenied
	}
	// Disk files only; never named pipes or character devices.
	k, e := windows.GetFileType(windows.Handle(f.Fd()))
	if e != nil || k != windows.FILE_TYPE_DISK {
		return fileMeta{}, ErrDenied
	}
	size := int64(uint64(x.FileSizeHigh)<<32 | uint64(x.FileSizeLow))
	return fileMeta{fmt.Sprintf("%d:%d:%d", x.VolumeSerialNumber, x.FileIndexHigh, x.FileIndexLow), size, x.LastWriteTime.Nanoseconds(), dir}, nil
}

// The path begins at a local drive root, not a UNC share. Every subsequent
// component is opened relative to the actual parent HANDLE with reparse denied.
func openAbsolute(path string) (*os.File, error) {
	v := filepath.VolumeName(path)
	if len(v) != 2 || v[1] != ':' {
		return nil, ErrDenied
	}
	start := v + "\\"
	name, e := windows.UTF16PtrFromString(start)
	if e != nil {
		return nil, e
	}
	if drive := windows.GetDriveType(name); drive != windows.DRIVE_FIXED && drive != windows.DRIVE_REMOVABLE && drive != windows.DRIVE_RAMDISK {
		return nil, ErrDenied
	}
	h, e := windows.CreateFile(name, windows.FILE_GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return nil, e
	}
	f := os.NewFile(uintptr(h), start)
	if m, e := fileIdentity(f); e != nil || !m.dir {
		closeFile(f)
		return nil, ErrDenied
	}
	rest := strings.TrimPrefix(filepath.Clean(path), v)
	for _, p := range strings.Split(strings.Trim(rest, "\\"), "\\") {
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
	n, e := windows.NewNTUnicodeString(name)
	if e != nil {
		return nil, e
	}
	oa := windows.OBJECT_ATTRIBUTES{RootDirectory: windows.Handle(parent.Fd()), ObjectName: n, Attributes: windows.OBJ_CASE_INSENSITIVE | windows.OBJ_DONT_REPARSE}
	oa.Length = uint32(unsafe.Sizeof(oa))
	var h windows.Handle
	var ios windows.IO_STATUS_BLOCK
	opts := uint32(windows.FILE_OPEN_REPARSE_POINT | windows.FILE_SYNCHRONOUS_IO_NONALERT)
	if dir {
		opts |= windows.FILE_DIRECTORY_FILE
	} else {
		opts |= windows.FILE_NON_DIRECTORY_FILE
	}
	e = windows.NtCreateFile(&h, windows.FILE_GENERIC_READ, &oa, &ios, nil, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.FILE_OPEN, opts, 0, 0)
	if e != nil {
		return nil, e
	}
	f := os.NewFile(uintptr(h), name)
	m, e := fileIdentity(f)
	if e != nil || m.dir != dir {
		closeFile(f)
		return nil, ErrDenied
	}
	return f, nil
}
