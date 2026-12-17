//go:build windows

package main

import "syscall"

// detachedSetup starts a child with no console and its own process group, so
// the relaunched uninstaller can outlive the one that started it.
//
// HideWindow must stay false: it makes Go pass STARTF_USESHOWWINDOW with
// SW_HIDE, and Windows then applies SW_HIDE to the child's first ShowWindow
// call regardless of the nCmdShow argument. go-webview2's first ShowWindow is
// the one that shows the wizard window, so the WebView2 controller was created
// inside a hidden window, Chromium kept the page hidden and never painted, and
// the uninstaller opened as an empty transparent frame. The process is built as
// a GUI app (-H windowsgui) and runs with CREATE_NO_WINDOW, so no console
// appears without HideWindow.
func detachedSetup() *syscall.SysProcAttr {
	const (
		createNewProcessGroup = 0x00000200
		createNoWindow        = 0x08000000
		detachedProcess       = 0x00000008
	)
	return &syscall.SysProcAttr{
		CreationFlags: createNewProcessGroup | createNoWindow | detachedProcess,
	}
}
