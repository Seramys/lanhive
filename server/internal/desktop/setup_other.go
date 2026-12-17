//go:build !windows

package desktop

import (
	"errors"
	"net/http"
)

// SetupOptions configures one wizard run. On non-Windows platforms the setup
// wizard is not built; this stub keeps the shared command package compiling so
// the server module can be cross-compiled.
type SetupOptions struct {
	Mode    string
	Dir     string
	Quiet   bool
	Width   int
	Height  int
	Payload []byte
	Launch  bool
}

// SetSetupWebHandler accepts the embedded UI handler. It is a no-op outside
// Windows because RunSetup never opens a window there.
func SetSetupWebHandler(http.Handler) {}

// RunSetup reports that the Lanhive installer is only available on Windows.
func RunSetup(SetupOptions) error {
	return errors.New("Lanhive 安装程序仅支持 Windows")
}
