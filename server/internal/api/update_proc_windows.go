//go:build windows

package api

import "syscall"

// detachedProcAttr starts the installer in its own process group with no
// console window, so it survives this process exiting.
func detachedProcAttr() *syscall.SysProcAttr {
	const (
		createNewProcessGroup = 0x00000200
		createNoWindow        = 0x08000000
	)
	return &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNewProcessGroup | createNoWindow,
	}
}
