//go:build windows

package api

import "syscall"

// setReuseAddr marks a socket address/port reusable. syscall.Handle is the
// Windows socket type; the Unix build uses a plain int (socket_other.go).
func setReuseAddr(fd uintptr) error {
	return syscall.SetsockoptInt(syscall.Handle(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1)
}
