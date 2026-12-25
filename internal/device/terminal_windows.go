//go:build windows

package device

import (
	"golang.org/x/sys/windows"
	"io"
	"os/exec"
	"unsafe"
)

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
func openTerminal(t Target, work string) (transport, error) {
	cmd, e := terminalCmd(t, work)
	if e != nil {
		return nil, e
	}
	stdin, e := cmd.StdinPipe()
	if e != nil {
		return nil, e
	}
	reader, writer := io.Pipe()
	cmd.Stdout = writer
	cmd.Stderr = writer
	if e = cmd.Start(); e != nil {
		reader.Close()
		writer.Close()
		stdin.Close()
		return nil, e
	}
	release, e := ownChild(cmd)
	if e != nil {
		cmd.Process.Kill()
		stdin.Close()
		reader.Close()
		writer.Close()
		cmd.Wait()
		return nil, e
	}
	go func() { _ = cmd.Wait(); writer.Close() }()
	return &terminalTransport{reader: reader, writer: stdin, stop: func() { release(); stdin.Close(); reader.Close(); writer.Close() }}, nil
}
