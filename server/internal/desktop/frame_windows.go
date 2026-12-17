//go:build windows

package desktop

import (
	"syscall"
	"unsafe"
)

// Borderless window support. WebView2's default host draws a native title bar;
// the product wants the page itself to be the whole window with only three
// buttons, so the frame is removed and the page's top strip becomes the drag
// region (see drag_windows.go).

// makeBorderless removes the caption and resize frame from the window handle.
func makeBorderless(hwnd uintptr) {
	style, _, _ := procGetWindowLongPtr.Call(hwnd, uintptr(gwlStyle))
	if style == 0 {
		return
	}
	// Keep WS_POPUP and WS_VISIBLE; drop the caption, menu, and resize border.
	newStyle := style &^ (wsCaption | wsSysMenu | wsMinimizeBox | wsMaximizeBox | wsBorder | wsThickFrame)
	newStyle |= wsPopup | wsVisible
	procSetWindowLongPtr.Call(hwnd, uintptr(gwlStyle), newStyle)
	procSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0,
		swpNoMove|swpNoSize|swpNoZOrder|swpFrameChanged)

	// Square off the DWM shadow so no ghost frame shows at the edges.
	type margins struct{ l, r, t, b int32 }
	m := margins{1, 1, 1, 1}
	procDwmExtendFrame.Call(hwnd, uintptr(unsafe.Pointer(&m)))

	roundCorners(hwnd)
}

// DWMWINDOWATTRIBUTE values for the corner preference.
const (
	dwmwaWindowCornerPreference = 33
	dwmcpRound                  = 2 // DWMWCP_ROUND: the standard 8px radius
)

// roundCorners asks DWM to clip the window to rounded corners.
//
// A WS_POPUP with no caption is not rounded by Windows on its own, so the app,
// the installer and the tray card all came out as hard squares. Setting the
// corner preference gives them the same soft corners as a native Windows 11
// window, and DWM clips the page to match, so no white square shows through.
func roundCorners(hwnd uintptr) {
	pref := uint32(dwmcpRound)
	procDwmSetWindowAttribute.Call(hwnd, dwmwaWindowCornerPreference,
		uintptr(unsafe.Pointer(&pref)), unsafe.Sizeof(pref))
}

// fitToWorkArea scales a window to the screen it will appear on.
//
// A fixed pixel size is wrong on most machines: 880x620 of installer is
// cramped on a 4K display and almost full-screen on a 1366x768 laptop. The
// window is instead a fraction of the work area — the size the design was
// drawn at, applied proportionally — with hard minimums so it never becomes
// unusable, and a hard cap so it never overflows.
func fitToWorkArea(w, h, availW, availH int32) (int32, int32) {
	// Reference work area the fixed sizes were designed against (1080p).
	const refW, refH = 1920, 1080
	scale := float64(availW) / refW
	if s := float64(availH) / refH; s < scale {
		scale = s
	}
	// Do not shrink below the design's minimums, and do not grow past a
	// comfortable fraction of a huge screen.
	if scale < 0.62 {
		scale = 0.62
	}
	if scale > 1.15 {
		scale = 1.15
	}
	nw := int32(float64(w) * scale)
	nh := int32(float64(h) * scale)

	// Never exceed the work area, with a small margin for the shadow.
	margin := int32(32)
	if nw > availW-margin {
		nw = availW - margin
	}
	if nh > availH-margin {
		nh = availH - margin
	}
	return nw, nh
}

// centerWindow places the window in the middle of the monitor's work area.
//
// width and height are already physical pixels: the process is per-monitor-v2
// DPI aware, so the values handed to CreateWindowExW are not scaled again by
// Windows. Multiplying by the DPI here made a 1440x920 window 2160x1380 at
// 150%, which is larger than the screen, so it was clamped to full size.
func centerWindow(hwnd uintptr, width, height int) {
	w := int32(width)
	h := int32(height)
	// A fresh centered size is not the maximized state the button tracks.
	maximized = false
	// Drop the maximized flag first: the webview's own sizing pass could have
	// left the window zoomed, and SetWindowPos keeps that state.
	if zoomed, _, _ := procIsZoomed.Call(hwnd); zoomed != 0 {
		procShowWindow.Call(hwnd, uintptr(swRestore))
	}

	// Work area of the monitor the window is on, so the taskbar is respected.
	mi := monitorInfo{CbSize: uint32(unsafe.Sizeof(monitorInfo{}))}
	mon, _, _ := procMonitorFromWindow.Call(hwnd, 2) // MONITOR_DEFAULTTONEAREST
	if ok, _, _ := procGetMonitorInfo.Call(mon, uintptr(unsafe.Pointer(&mi))); ok != 0 {
		availW := mi.RcWork.Right - mi.RcWork.Left
		availH := mi.RcWork.Bottom - mi.RcWork.Top
		w, h = fitToWorkArea(w, h, availW, availH)
		x := mi.RcWork.Left + (availW-w)/2
		y := mi.RcWork.Top + (availH-h)/2
		procSetWindowPos.Call(hwnd, 0, uintptr(x), uintptr(y), uintptr(w), uintptr(h),
			swpNoZOrder|swpNoActivate)
		return
	}

	// Fallback: primary screen.
	sw, _, _ := procGetSystemMetrics.Call(smCXScreen)
	sh, _, _ := procGetSystemMetrics.Call(smCYScreen)
	if w > int32(sw) {
		w = int32(sw)
	}
	if h > int32(sh) {
		h = int32(sh)
	}
	x := (int32(sw) - w) / 2
	y := (int32(sh) - h) / 2
	procSetWindowPos.Call(hwnd, 0, uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		swpNoZOrder|swpNoActivate)
}

func windowMinimize(hwnd uintptr) {
	procShowWindow.Call(hwnd, uintptr(swMinimize))
}

// Borderless maximise state.
//
// The window is a WS_POPUP with no caption or maximize box, so SW_MAXIMIZE and
// IsZoomed do not reliably apply to it: the button appeared to do nothing. The
// app therefore tracks the state itself and resizes the window to the monitor's
// work area with SetWindowPos, remembering the previous rect to restore.
var (
	maximized   bool
	restoreRect rect
)

// windowToggleMaximize fills the work area of the window's monitor, or puts the
// window back where it was. A second click restores, so the button toggles.
func windowToggleMaximize(hwnd uintptr) {
	if hwnd == 0 {
		return
	}

	if maximized {
		procSetWindowPos.Call(hwnd, 0,
			uintptr(restoreRect.Left), uintptr(restoreRect.Top),
			uintptr(restoreRect.Right-restoreRect.Left),
			uintptr(restoreRect.Bottom-restoreRect.Top),
			swpNoZOrder|swpNoActivate)
		maximized = false
		return
	}

	var cur rect
	if ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&cur))); ok == 0 {
		return
	}

	mi := monitorInfo{CbSize: uint32(unsafe.Sizeof(monitorInfo{}))}
	mon, _, _ := procMonitorFromWindow.Call(hwnd, 2) // MONITOR_DEFAULTTONEAREST
	if ok, _, _ := procGetMonitorInfo.Call(mon, uintptr(unsafe.Pointer(&mi))); ok == 0 {
		return
	}

	// The work area excludes the taskbar, so the window does not cover it.
	restoreRect = cur
	procSetWindowPos.Call(hwnd, 0,
		uintptr(mi.RcWork.Left), uintptr(mi.RcWork.Top),
		uintptr(mi.RcWork.Right-mi.RcWork.Left),
		uintptr(mi.RcWork.Bottom-mi.RcWork.Top),
		swpNoZOrder|swpNoActivate)
	maximized = true
}

func windowClose(hwnd uintptr) {
	procPostMessage.Call(hwnd, uintptr(wmClose), 0, 0)
}

// setWindowIcon replaces the window's small and large icons so the taskbar and
// Alt-Tab show the product mark.
func setWindowIcon(hwnd uintptr) {
	icon := loadAppIcon()
	if icon == 0 {
		return
	}
	procSendMessageW.Call(hwnd, uintptr(wmSetIcon), iconSmall, icon)
	procSendMessageW.Call(hwnd, uintptr(wmSetIcon), iconBig, icon)
}

var _ = syscall.NewLazyDLL
