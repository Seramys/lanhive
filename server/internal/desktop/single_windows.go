//go:build windows

package desktop

// Single-instance guard.
//
// Two copies of the desktop app mean two coordinators, two local agents and
// two tray icons on the same machine, each with its own state file — the second
// one silently fights the first. A named kernel mutex makes the second launch
// hand off to the first instead: it shows the existing window and exits.

import (
	"syscall"
	"unsafe"
)

var (
	kernel32Desktop   = syscall.NewLazyDLL("kernel32.dll")
	procCreateMutexW  = kernel32Desktop.NewProc("CreateMutexW")
	procGetLastError  = kernel32Desktop.NewProc("GetLastError")
	procFindWindowW   = user32.NewProc("FindWindowW")
	instanceMutexName = "Global\\Lanhive.SingleInstance"
)

const errorAlreadyExists = 183

// acquireSingleInstance returns true when this process owns the app. When
// another instance already holds the mutex, it asks the existing window to
// come to the front and returns false.
func acquireSingleInstance(title string) bool {
	name, err := syscall.UTF16PtrFromString(instanceMutexName)
	if err != nil {
		return true // cannot check; do not block the app over it
	}
	h, _, _ := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(name)))
	if h == 0 {
		return true
	}
	lastErr, _, _ := procGetLastError.Call()
	if uint32(lastErr) == errorAlreadyExists {
		// A previous copy is running: bring its window forward if we can find
		// it by title, then let the caller exit.
		if t, err := syscall.UTF16PtrFromString(title); err == nil {
			if wnd, _, _ := procFindWindowW.Call(0, uintptr(unsafe.Pointer(t))); wnd != 0 {
				ShowWindowForTray(wnd)
			}
		}
		return false
	}
	// Keep the handle for the life of the process; the mutex is released when
	// the process exits.
	_ = h
	return true
}
