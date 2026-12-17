//go:build windows

package desktop

import (
	"os"
	"time"
)

// quitFunc is the shell's normal shutdown path, installed by Run once the
// server exists.
var quitFunc func()

func setQuitFunc(f func()) { quitFunc = f }

func sleepBrief() { time.Sleep(500 * time.Millisecond) }

// quitAfterUpdate ends the app so the installer can replace its files.
//
// It runs the normal shutdown first (state flush, calibration flush, RPC
// teardown) and only then exits. Exiting directly left llama-server processes
// orphaned and holding VRAM, and dropped the last second of state.
func quitAfterUpdate() {
	if quitFunc != nil {
		quitFunc()
	}
	stopTray()
	// shutdown flushes asynchronously (HTTP server drain); give it a moment
	// before the process disappears.
	sleepBrief()
	os.Exit(0)
}
