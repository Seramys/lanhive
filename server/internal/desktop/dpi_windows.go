//go:build windows

package desktop

import (
	"syscall"
)

// DPI awareness must be set before any window exists, otherwise Windows
// bitmap-stretches the whole window on a scaled display and every glyph looks
// soft. Per-monitor v2 is what modern apps use.
func init() {
	shcore := syscall.NewLazyDLL("shcore.dll")
	if proc := shcore.NewProc("SetProcessDpiAwareness"); proc.Find() == nil {
		const perMonitorAware = 2
		if r, _, _ := proc.Call(perMonitorAware); r == 0 {
			return
		}
	}
	// Fallback for older Windows: system DPI aware.
	user32 := syscall.NewLazyDLL("user32.dll")
	if proc := user32.NewProc("SetProcessDPIAware"); proc.Find() == nil {
		proc.Call()
	}
}
