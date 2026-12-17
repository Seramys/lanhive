//go:build !windows

package agent

import (
	"strconv"
	"syscall"
)

// reuseAddrControl sets SO_REUSEADDR before bind, so a desktop app and a
// separately installed agent on one machine can both listen.
func reuseAddrControl(network, address string, c syscall.RawConn) error {
	var serr error
	err := c.Control(func(fd uintptr) {
		serr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1)
	})
	if err != nil {
		return err
	}
	return serr
}

func itoa(v int) string { return strconv.Itoa(v) }
