//go:build windows

package desktop

// System tray support, following the design used in the Chronos project.
//
// ## Why closing does not exit
//
// The coordinator keeps serving requests for the whole cluster. Closing the
// window and killing the process would silently take the gateway down, so the
// close button hides the window and the process keeps running with its icon in
// the notification area. Exiting is a deliberate choice made from the tray
// menu.
//
// ## Why the menu is a window, not a native menu
//
// A native tray context menu is drawn by the shell: no rounded corners, no
// custom colours, no hover states. Instead the tray opens a borderless,
// always-on-top window that renders the menu in HTML with the app's own
// tokens. DWM rounds its corners, so the card stays crisp at every DPI.

import (
	"sync"
	"syscall"
	"time"
	"unsafe"

	webview "github.com/jchv/go-webview2"
)

const (
	trayOpenAppID = 1001
	trayExitID    = 1002

	// Menu card size in device-independent pixels. The width matches the CSS in
	// TrayMenu.tsx; the height is only the size the window is created at before
	// the page reports its real height, so a card whose text wraps to two lines
	// is never clipped.
	menuW = 216.0
	menuH = 210.0

	trayCardTimer = 7 // WM_TIMER id for the "is the card still wanted" watch

	hwndTopmost   = ^uintptr(0) // HWND_TOPMOST == -1
	swpShowWindow = 0x0040
	gwlExStyle    = ^uintptr(19) // GWL_EXSTYLE == -20
)

var tray struct {
	mu          sync.Mutex
	creating    bool // a card window is being built; a second click must not start another
	mainWnd     uintptr
	icon        uintptr
	oldProc     uintptr
	onOpen      func()
	onExit      func()
	card        webview.WebView
	cardWnd     uintptr
	cardShown   bool
	cardArmed   bool // a press after opening has been released
	pendingShow bool
}

var mainWndProc = syscall.NewCallback(appWindowProc)

var (
	cardWndProc uintptr
	cardOldProc uintptr
)

// appWindowProc subclasses the webview window: WM_CLOSE hides to the tray, the
// tray icon's clicks are handled here, and WM_NCHITTEST turns the page's top
// strip into a drag region (the borderless window has no native title bar, so
// without this the window cannot be moved at all).
func appWindowProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case uintptr(wmClose):
		HideWindow(hwnd)
		return 0
	case trayCallback:
		switch uint32(lp) & 0xffff {
		case wmLButtonUp, wmLButtonDbl:
			tray.mu.Lock()
			open := tray.onOpen
			tray.mu.Unlock()
			if open != nil {
				open()
			}
		case wmRButtonUp:
			openTrayMenu()
		}
		return 0
	case wmCommand:
		switch wp & 0xffff {
		case trayOpenAppID:
			tray.mu.Lock()
			open := tray.onOpen
			tray.mu.Unlock()
			if open != nil {
				open()
			}
		case trayExitID:
			tray.mu.Lock()
			exit := tray.onExit
			tray.mu.Unlock()
			if exit != nil {
				exit()
			}
		}
		return 0
	}
	r, _, _ := procCallWindowProc.Call(tray.oldProc, hwnd, msg, wp, lp)
	return r
}

// loadAppIcon loads the icon embedded in the executable as resource 1.
func loadAppIcon() uintptr {
	hinst, _, _ := procGetModuleHandle.Call(0)
	h, _, _ := procLoadImage.Call(hinst, 1, imageIcon, 0, 0, lrDefaultSize|lrShared)
	return h
}

func trayNotify(hwnd, icon uintptr, tip string) {
	nid := notIconData{
		CbSize:           uint32(unsafe.Sizeof(notIconData{})),
		Hwnd:             hwnd,
		UID:              1,
		UFlags:           nifIcon | nifTip | nifMessage,
		UCallbackMessage: trayCallback,
		HIcon:            icon,
	}
	if u, err := syscall.UTF16FromString(tip); err == nil {
		if len(u) > len(nid.SzTip) {
			u = append(u[:len(nid.SzTip)-1], 0)
		}
		copy(nid.SzTip[:], u)
	}
	procShellNotifyIcon.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
}

// startTray installs the tray icon and subclasses the main window so its close
// button hides instead of quitting. onOpen shows the window, onExit quits.
func startTray(hwnd uintptr, onOpen, onExit func()) {
	tray.mu.Lock()
	tray.mainWnd = hwnd
	tray.onOpen = onOpen
	tray.onExit = onExit
	tray.icon = loadAppIcon()
	icon := tray.icon
	tray.mu.Unlock()

	old, _, _ := procSetWindowLongPtr.Call(hwnd, uintptr(gwlpWndProc), mainWndProc)
	tray.mu.Lock()
	tray.oldProc = old
	tray.mu.Unlock()

	trayNotify(hwnd, icon, "Lanhive · 自适应模型编排器")
}

// stopTray removes the icon and restores the original window procedure.
func stopTray() {
	tray.mu.Lock()
	mainWnd, icon, oldProc, cardWnd := tray.mainWnd, tray.icon, tray.oldProc, tray.cardWnd
	tray.mu.Unlock()
	if cardWnd != 0 {
		procKillTimer.Call(cardWnd, trayCardTimer)
		procDestroyWindowW.Call(cardWnd)
	}
	if mainWnd == 0 {
		return
	}
	nid := notIconData{
		CbSize: uint32(unsafe.Sizeof(notIconData{})),
		Hwnd:   mainWnd,
		UID:    1,
	}
	procShellNotifyIcon.Call(nimDel, uintptr(unsafe.Pointer(&nid)))
	if icon != 0 {
		procDestroyIcon.Call(icon)
	}
	if oldProc != 0 {
		procSetWindowLongPtr.Call(mainWnd, uintptr(gwlpWndProc), oldProc)
	}
}

// HideWindow hides the app window without destroying it.
func HideWindow(hwnd uintptr) { procShowWindow.Call(hwnd, swHide) }

// ShowWindowForTray restores and focuses a hidden window.
func ShowWindowForTray(hwnd uintptr) {
	procShowWindow.Call(hwnd, swRestore)
	procShowWindow.Call(hwnd, swShow)
	procSetForegroundWnd.Call(hwnd)
}

// menuURL is the page route that renders only the tray card.
var menuURL string

// setMenuURL records the URL the tray window loads. The caller passes the same
// origin the main window uses so the card shares the app's assets.
func setMenuURL(u string) { menuURL = u }

// openTrayMenu shows the HTML card next to the tray icon.
//
// The card is a borderless WebView2 window styled like the app: no caption, not
// in the taskbar, always on top, DWM-rounded corners.
//
// It is created once and then only shown and hidden. Building a WebView2 for
// every right-click was the source of the lag: a fresh browser process takes a
// noticeable moment to start and paint, so the menu felt sticky. Keeping one
// window means a click shows an already-rendered card.
func openTrayMenu() {
	tray.mu.Lock()
	card := tray.card
	showing := tray.cardShown
	tray.mu.Unlock()

	if card == nil {
		// First click: build the window. It shows itself as soon as the page
		// has reported its height, so the click is not swallowed. Building a
		// WebView2 takes a few hundred milliseconds, and a second click in
		// that window used to start a second card (and a second Run loop).
		tray.mu.Lock()
		if tray.creating {
			tray.mu.Unlock()
			return
		}
		tray.creating = true
		tray.pendingShow = true
		tray.mu.Unlock()
		go runTrayCard()
		scheduleTrayFallback()
		return
	}
	if showing {
		hideTrayCard()
		return
	}
	showTrayCard()
}

// scheduleTrayFallback shows the card even if the page never reports its
// height. Without this, a page that failed to load, or a slow WebView2 start,
// left the tray menu permanently invisible: the right-click did nothing.
func scheduleTrayFallback() {
	go func() {
		time.Sleep(900 * time.Millisecond)
		tray.mu.Lock()
		pending := tray.pendingShow
		shown := tray.cardShown
		hwnd := tray.cardWnd
		if pending && !shown && hwnd != 0 {
			tray.pendingShow = false
		} else {
			pending = false
		}
		tray.mu.Unlock()
		if pending {
			showTrayCard()
		}
	}()
}

// runTrayCard owns the card window for the life of the process.
func runTrayCard() {
	card := webview.New(false)
	if card == nil {
		tray.mu.Lock()
		tray.creating = false
		tray.pendingShow = false
		tray.mu.Unlock()
		return
	}
	card.SetTitle("Lanhive")
	card.SetSize(int(menuW), int(menuH), webview.HintNone)

	hwnd := uintptr(card.Window())
	if hwnd != 0 {
		styleTrayCard(hwnd)
		tray.mu.Lock()
		tray.card = card
		tray.cardWnd = hwnd
		tray.mu.Unlock()
	}

	_ = card.Bind("trayOpenApp", func() {
		tray.mu.Lock()
		f := tray.onOpen
		tray.mu.Unlock()
		if f != nil {
			f()
		}
	})
	_ = card.Bind("trayQuit", func() {
		tray.mu.Lock()
		f := tray.onExit
		tray.mu.Unlock()
		if f != nil {
			f()
		}
	})
	_ = card.Bind("trayClose", func() { hideTrayCard() })
	// The page reports its natural height so the window fits the content
	// exactly, however the text wraps at the user's font scaling.
	_ = card.Bind("trayResize", func(h int) { resizeTrayCard(h) })
	card.Init(`window.lanhive = {
		trayOpenApp: () => window.trayOpenApp(),
		trayQuit: () => window.trayQuit(),
		trayClose: () => window.trayClose(),
		trayResize: (h) => window.trayResize(h),
	};`)

	card.Navigate(menuURL)
	card.Run()
	card.Destroy()

	tray.mu.Lock()
	tray.card = nil
	tray.cardWnd = 0
	tray.creating = false
	tray.mu.Unlock()
}

// cardSize is the height the page last reported, in CSS pixels.
var cardSize struct {
	mu sync.Mutex
	h  int
}

// resizeTrayCard applies the page's natural height and, if the card is on
// screen, re-fits it around the cursor.
func resizeTrayCard(h int) {
	if h <= 0 || h > 900 {
		return
	}
	cardSize.mu.Lock()
	cardSize.h = h
	cardSize.mu.Unlock()

	tray.mu.Lock()
	shown := tray.cardShown
	pending := tray.pendingShow
	tray.mu.Unlock()
	if pending && !shown {
		tray.mu.Lock()
		tray.pendingShow = false
		tray.mu.Unlock()
		showTrayCard()
		return
	}
	if shown {
		positionTrayCard()
	}
}

// trayCardHeight returns the height to use, defaulting until the page reports.
func trayCardHeight() int {
	cardSize.mu.Lock()
	defer cardSize.mu.Unlock()
	if cardSize.h > 0 {
		return cardSize.h
	}
	return int(menuH)
}

// showTrayCard positions the card at the cursor and makes it visible.
func showTrayCard() {
	tray.mu.Lock()
	hwnd := tray.cardWnd
	tray.mu.Unlock()
	if hwnd == 0 {
		return
	}
	positionTrayCard()
	procShowWindow.Call(hwnd, swShow)
	procSetForegroundWnd.Call(hwnd)

	tray.mu.Lock()
	tray.cardShown = true
	tray.mu.Unlock()

	// The card must also close when the user clicks the desktop or another
	// app: WM_ACTIVATE alone is unreliable for a tool window that never takes
	// focus, which is why it used to stay on screen. A timer watches the
	// foreground window and hides the card as soon as it is not ours.
	tray.mu.Lock()
	tray.cardArmed = false // ignore the press that opened the card
	tray.mu.Unlock()
	procSetTimer.Call(hwnd, trayCardTimer, 120, 0)
}

// hideTrayCard hides the card and stops the watch.
func hideTrayCard() {
	tray.mu.Lock()
	hwnd := tray.cardWnd
	tray.mu.Unlock()
	if hwnd == 0 {
		return
	}
	procKillTimer.Call(hwnd, trayCardTimer)
	procShowWindow.Call(hwnd, swHide)
	tray.mu.Lock()
	tray.cardShown = false
	tray.mu.Unlock()
}

// positionTrayCard puts the card just above the cursor, kept on screen.
func positionTrayCard() {
	tray.mu.Lock()
	hwnd := tray.cardWnd
	tray.mu.Unlock()
	if hwnd == 0 {
		return
	}
	hpx := trayCardHeight()

	// Standard tray-menu placement: the card's bottom-left corner sits on the
	// icon's top-right corner, so the menu opens up and to the right of the
	// icon the way every other notification-area menu does.
	//
	// The icon's real rectangle comes from the shell; the cursor is only a
	// fallback for shells that do not answer.
	iconX, iconTop := 0, 0
	haveIcon := false
	var pt trayPoint
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	var ir rect
	id := notifyIconIdentifier{
		CbSize: uint32(unsafe.Sizeof(notifyIconIdentifier{})),
		Hwnd:   tray.mainWnd,
		UID:    1,
	}
	if ok, _, _ := procNotifyIconGetRect.Call(uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&ir))); ok == 0 {
		iconX = int(ir.Right)
		iconTop = int(ir.Top)
		haveIcon = true
	}
	if !haveIcon {
		iconX = int(pt.X)
		iconTop = int(pt.Y)
	}

	// The card's layout is in CSS pixels but the coordinates here are physical,
	// so every size used for placement and clamping is scaled once.
	scale := windowScale(hwnd)
	wPhys := int(float64(menuW)*scale + 0.5)
	hPhys := int(float64(hpx)*scale + 0.5)

	x := iconX
	y := iconTop - hPhys

	mi := monitorInfo{CbSize: uint32(unsafe.Sizeof(monitorInfo{}))}
	mon, _, _ := procMonitorFromPoint.Call(uintptr(int64(uint32(iconX))|int64(uint32(iconTop))<<32), 2)
	procGetMonitorInfo.Call(mon, uintptr(unsafe.Pointer(&mi)))
	// Near the top of the screen there is no room above the icon, so the card
	// flips below it rather than being clamped over the icon.
	if y < int(mi.RcWork.Top)+8 {
		y = iconTop + hPhys/6
	}
	if x < int(mi.RcWork.Left)+8 {
		x = int(mi.RcWork.Left) + 8
	}
	if x+wPhys > int(mi.RcWork.Right)-8 {
		x = int(mi.RcWork.Right) - wPhys - 8
	}
	if y+hPhys > int(mi.RcWork.Bottom)-8 {
		y = int(mi.RcWork.Bottom) - hPhys - 8
	}
	procSetWindowPos.Call(hwnd, hwndTopmost, uintptr(x), uintptr(y),
		uintptr(wPhys), uintptr(hPhys), swpNoActivate)
}

// styleTrayCard turns the webview window into the tray card.
func styleTrayCard(hwnd uintptr) {
	// No caption, no taskbar button, always on top, and hidden until asked for.
	style, _, _ := procGetWindowLongPtr.Call(hwnd, uintptr(gwlStyle))
	style &^= wsCaption | wsSysMenu | wsMinimizeBox | wsMaximizeBox | wsThickFrame | wsBorder
	style |= wsPopup
	procSetWindowLongPtr.Call(hwnd, uintptr(gwlStyle), style)
	exStyle, _, _ := procGetWindowLongPtr.Call(hwnd, uintptr(gwlExStyle))
	exStyle |= wsExToolWindow | wsExTopmost
	procSetWindowLongPtr.Call(hwnd, uintptr(gwlExStyle), exStyle)
	procShowWindow.Call(hwnd, swHide)

	// OS-rounded corners, matching the app window and the installer.
	roundCorners(hwnd)

	cardWndProc = syscall.NewCallback(func(h, msg, wp, lp uintptr) uintptr {
		switch msg {
		case uintptr(wmActivate):
			// Losing activation closes the card, which is the "click anywhere
			// else" behaviour.
			if wp == waInactive {
				hideTrayCard()
			}
		case trayCardTimer:
			// The card is a tool window and never becomes the foreground
			// window, so "is the card focused" is always false and hid it the
			// instant it appeared — the card just flickered. Watch the mouse
			// instead: a click that lands outside the card dismisses it, which
			// is the behaviour the user expects from a menu.
			down := mouseButtonsDown()
			tray.mu.Lock()
			armed := tray.cardArmed
			if !down {
				tray.cardArmed = true
				armed = true
			}
			tray.mu.Unlock()
			// The click that opened the card is still held for a moment; only a
			// press that starts after the card is up should dismiss it, or the
			// card vanished the instant it appeared.
			if armed && down && !cardUnderCursor(h) {
				hideTrayCard()
			}
		}
		r, _, _ := procCallWindowProc.Call(cardOldProc, h, msg, wp, lp)
		return r
	})
	old, _, _ := procSetWindowLongPtr.Call(hwnd, uintptr(gwlpWndProc), cardWndProc)
	cardOldProc = old
}

// cardUnderCursor reports whether the mouse is inside the card window.
func cardUnderCursor(hwnd uintptr) bool {
	var pt trayPoint
	if ok, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); ok == 0 {
		return false
	}
	var r rect
	if ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r))); ok == 0 {
		return false
	}
	return pt.X >= r.Left && pt.X < r.Right && pt.Y >= r.Top && pt.Y < r.Bottom
}

// mouseButtonsDown reports whether the left or right button is held.
func mouseButtonsDown() bool {
	const vkLeft, vkRight = 0x01, 0x02
	l, _, _ := procGetKeyState.Call(vkLeft)
	r, _, _ := procGetKeyState.Call(vkRight)
	// The high bit means the key is down.
	return int32(l) < 0 || int32(r) < 0
}

// windowScale is the window's DPI divided by 96.
func windowScale(hwnd uintptr) float64 {
	dpi, _, _ := procGetDpiForWindow.Call(hwnd)
	if dpi == 0 {
		return 1
	}
	return float64(dpi) / 96.0
}
