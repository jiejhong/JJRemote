//go:build !linux && !darwin && !windows

package handoff

func processExited(pid int) bool { return false }
