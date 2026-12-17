//go:build windows

package setup

import (
	"syscall"
)

var (
	kernel32wait    = syscall.NewLazyDLL("kernel32.dll")
	procOpenProcess = kernel32wait.NewProc("OpenProcess")
)

const processQueryLimitedInformation = 0x1000

// processAlive reports whether a PID still exists.
func processAlive(pid int) bool {
	h, _, _ := procOpenProcess.Call(processQueryLimitedInformation, 0, uintptr(pid))
	if h == 0 {
		return false
	}
	syscall.CloseHandle(syscall.Handle(h))
	return true
}
