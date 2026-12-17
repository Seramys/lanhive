//go:build !windows

package desktop

import "time"

var quitFunc func()

func setQuitFunc(f func()) { quitFunc = f }

func sleepBrief() { time.Sleep(500 * time.Millisecond) }

// quitAfterUpdate ends the app so the installer can replace its files.
func quitAfterUpdate() {
	if quitFunc != nil {
		quitFunc()
	}
	sleepBrief()
}
