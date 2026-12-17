//go:build !windows

package desktop

import (
	"fmt"
	"os/exec"
	"runtime"
)

// openWindow falls back to the system browser where WebView2 is unavailable.
func openWindow(url, title string, width, height int) error {
	_ = title
	_ = width
	_ = height
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("无法打开浏览器，请手动访问 %s: %w", url, err)
	}
	return cmd.Wait()
}
