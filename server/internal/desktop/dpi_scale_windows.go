//go:build windows

package desktop

// DPI helpers shared by the window frame and the tray.

import "unsafe"

// dpiScaleAtCursor returns the DPI scale of the monitor under the cursor.
//
// GetDpiForMonitor is the primary source, but it can fail on some shells; the
// main window's own DPI and the system DPI are used as fallbacks so the card
// is never laid out at 100% on a scaled display (which made it tiny and
// clipped).
func dpiScaleAtCursor() float32 {
	if s := dpiScaleFromMonitor(); s > 0 {
		return s
	}
	tray.mu.Lock()
	main := tray.mainWnd
	tray.mu.Unlock()
	if main != 0 {
		if dpi, _, _ := procGetDpiForWindow.Call(main); dpi != 0 {
			return float32(dpi) / 96
		}
	}
	if dpi, _, _ := procGetDpiForSystem.Call(); dpi != 0 {
		return float32(dpi) / 96
	}
	return 1
}

// dpiScaleFromMonitor queries the DPI of the monitor under the cursor.
func dpiScaleFromMonitor() float32 {
	var pt trayPoint
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	mon, _, _ := procMonitorFromPoint.Call(uintptr(int64(uint32(pt.X))|int64(uint32(pt.Y))<<32), 2)
	if mon != 0 {
		var dx, dy uint32
		if st, _, _ := procGetDpiForMonitor.Call(mon, 0, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy))); st == 0 && dx != 0 {
			return float32(dx) / 96
		}
	}
	return 0
}
