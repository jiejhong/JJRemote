//go:build windows

package opencode

import (
	"os/exec"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The job is private, non-inheritable, and contains only the exact child
// process started by this Adapter. A Gateway crash closes the job handle
// and kills the child tree without touching any independently running OpenCode.
func prepareChild(_ *exec.Cmd) error { return nil }
func ownChild(cmd *exec.Cmd) (func(), error) {
	job, e := windows.CreateJobObject(nil, nil)
	if e != nil {
		return nil, e
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, e = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); e != nil {
		windows.CloseHandle(job)
		return nil, e
	}
	child, e := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if e != nil {
		windows.CloseHandle(job)
		return nil, e
	}
	defer windows.CloseHandle(child)
	if e = windows.AssignProcessToJobObject(job, child); e != nil {
		windows.CloseHandle(job)
		return nil, e
	}
	return func() { _ = windows.CloseHandle(job) }, nil
}

func abortChild(_ *exec.Cmd) {}
