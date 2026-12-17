//go:build windows

package setup

import "syscall"

// hiddenProcAttr keeps helper processes (PowerShell, taskkill) from flashing a
// console window on screen.
func hiddenProcAttr() *syscall.SysProcAttr {
	const createNoWindow = 0x08000000
	return &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}

// detachedHidden starts a process that outlives this one, with no window at
// all: a new process group, no console, hidden. The purge helper needs this
// because it must survive the uninstaller it is deleting.
func detachedHidden() *syscall.SysProcAttr {
	const (
		createNewProcessGroup = 0x00000200
		createNoWindow        = 0x08000000
		detachedProcess       = 0x00000008
	)
	return &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNewProcessGroup | createNoWindow | detachedProcess,
	}
}
