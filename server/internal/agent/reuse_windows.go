//go:build windows

package agent

import (
	"net"
	"strconv"
	"syscall"
)

// reuseAddrControl sets SO_REUSEADDR before bind.
//
// Without it a second listener on the same UDP port fails outright, which is
// what happened when the desktop app's built-in agent and a standalone agent
// ran on one machine: the second one could not receive invitations at all.
func reuseAddrControl(network, address string, c syscall.RawConn) error {
	var serr error
	err := c.Control(func(fd uintptr) {
		serr = syscall.SetsockoptInt(syscall.Handle(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1)
	})
	if err != nil {
		return err
	}
	return serr
}

func itoa(v int) string { return strconv.Itoa(v) }

var _ = net.IPv4len
