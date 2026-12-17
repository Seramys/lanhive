//go:build windows

package desktop

// Dragging a borderless window.
//
// The window has no native caption, and WebView2's child window covers the
// whole client area, so the parent never receives WM_NCHITTEST and a
// caption-style drag region cannot work. The page's top strip calls
// `startDrag`, and this posts WM_NCLBUTTONDOWN with HTCAPTION: Windows then
// enters its own modal move loop, which reads the mouse directly from the
// system rather than through the child window. That gives smooth dragging,
// snapping and double-click-to-maximize for free.

import (
	"unsafe"
)

const (
	wmNCLButtonDown = 0x00A1
	vkLeftButton    = 0x01
)

// startWindowDrag begins a native window move. It is safe to call from the
// webview bridge goroutine: SendMessage marshals onto the window's thread,
// where the modal loop runs.
func startWindowDrag(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	procReleaseCapture.Call()
	var pt trayPoint
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	lp := uintptr(uint32(pt.X)) | uintptr(uint32(pt.Y))<<16
	procSendMessageW.Call(hwnd, wmNCLButtonDown, htCaption, lp)
}
