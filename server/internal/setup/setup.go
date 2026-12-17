// Package setup implements Lanhive's own installer and uninstaller.
//
// What an install actually does depends on the platform. On Windows the setup
// executable draws its own wizard (a WebView2 window rendering the app's React
// bundle), copies Lanhive.exe into %LOCALAPPDATA%\Lanhive (or the chosen
// directory), installs itself as uninstall.exe, creates shortcuts and
// registers an entry under HKCU ...\Uninstall. On other platforms only the
// payload is copied and removed; native installers handle the rest there.
package setup

import (
	"fmt"
	"os"
	"time"
)

// Options describes one install run.
type Options struct {
	// Dir is the target directory chosen by the user.
	Dir string
	// Payload is the Lanhive.exe bytes embedded in the setup executable.
	Payload []byte
	// CreateDesktopShortcut adds a desktop icon.
	CreateDesktopShortcut bool
	// LaunchAfter installs and then starts the app.
	LaunchAfter bool
}

// Progress reports a human-readable stage and a 0..100 percentage.
type Progress func(stage string, pct int)

const appExeName = "Lanhive.exe"

// writeFileAtomic replaces path with data. The install runs while the previous
// Lanhive.exe may still be shutting down, so a failed rename is retried for a
// few seconds instead of giving up silently (which made self-update report
// success while the old binary stayed in place).
func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o755); err != nil {
		return err
	}
	deadline := time.Now().Add(15 * time.Second)
	var lastErr error
	for {
		if err := os.Rename(tmp, path); err == nil {
			return nil
		} else {
			lastErr = err
		}
		// A running executable cannot be replaced on Windows; remove then
		// rename is the usual workaround once the handle is released.
		if err := os.Remove(path); err == nil {
			if err := os.Rename(tmp, path); err == nil {
				return nil
			} else {
				lastErr = err
			}
		}
		if time.Now().After(deadline) {
			_ = os.Remove(tmp)
			return fmt.Errorf("无法写入 %s（文件可能仍被占用）: %w", path, lastErr)
		}
		time.Sleep(300 * time.Millisecond)
	}
}
