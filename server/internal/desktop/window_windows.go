//go:build windows

package desktop

import (
	"fmt"
	"os"
	"runtime"

	webview "github.com/jchv/go-webview2"
)

// openWindow hosts the UI in a borderless native WebView2 window. The page
// draws its own top strip and the three window buttons, which call back into
// Go through the `lanhive` bridge.
//
// Closing the window hides it to the system tray instead of quitting; only the
// tray's "退出" (or the app shutting down some other way) ends the process.
func openWindow(url, title string, width, height int) error {
	// One desktop app per machine: a second launch focuses the first window
	// and exits, instead of starting a second coordinator over the same state.
	if !acquireSingleInstance(title) {
		return nil
	}
	// The webview creates its window on this goroutine and dispatches all
	// window messages to the thread that made it. Pinning the goroutine keeps
	// the window and its message loop on one thread, which the tray and the
	// borderless window both depend on.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	w := webview.NewWithOptions(webview.WebViewOptions{
		// DevTools stay off in release builds: they expose a console inside the
		// app that can call the bound bridge functions. Set LANHIVE_DEBUG=1 to
		// enable them while developing.
		Debug: os.Getenv("LANHIVE_DEBUG") != "",
		WindowOptions: webview.WindowOptions{
			Title: title,
			// IconId 1 is the icon embedded by tools/iconres.go, so the window,
			// taskbar and Alt-Tab all show the product mark from first paint.
			IconId: 1,
			// Centering is done by centerWindow below, after the borderless
			// frame is applied and the size is clamped to the work area.
			Center: false,
		},
	})
	if w == nil {
		return fmt.Errorf("无法创建窗口：请确认已安装 WebView2 运行时")
	}
	defer w.Destroy()

	w.SetTitle(title)
	// No SetSize here: go-webview2's SetSize adds WS_OVERLAPPEDWINDOW and calls
	// AdjustWindowRect, which fought the borderless frame applied below and
	// left the window maximized. centerWindow sets the exact size after the
	// frame is gone.

	setMenuURL(url + "?tray=1")

	hwnd := uintptr(w.Window())
	if hwnd != 0 {
		makeBorderless(hwnd)
		centerWindow(hwnd, width, height)
		setWindowIcon(hwnd)

		// The tray's "退出" is the only real quit. It tears down the tray,
		// then ends the webview loop so Run returns and shutdown runs.
		// Tray callbacks arrive on the tray window's own thread, so window
		// operations are marshalled onto the UI thread via Dispatch.
		startTray(hwnd,
			func() { w.Dispatch(func() { ShowWindowForTray(hwnd) }) },
			func() {
				stopTray()
				w.Dispatch(func() { w.Terminate() })
			},
		)

		_ = w.Bind("windowMinimize", func() { windowMinimize(hwnd) })
		_ = w.Bind("windowToggleMaximize", func() { windowToggleMaximize(hwnd) })
		_ = w.Bind("windowClose", func() { windowClose(hwnd) })
		// The page's top strip starts the drag; a borderless window has no
		// native caption to move it by.
		_ = w.Bind("startDrag", func() { startWindowDrag(hwnd) })

		// Expose the bridge under the name the frontend looks for.
		w.Init(`window.lanhive = {
			windowMinimize: () => window.windowMinimize(),
			windowToggleMaximize: () => window.windowToggleMaximize(),
			windowClose: () => window.windowClose(),
			startDrag: () => window.startDrag(),
		};`)
	}

	w.Navigate(url)
	w.Run()
	stopTray()
	return nil
}
