//go:build !windows

package api

import "syscall"

// setReuseAddr marks a socket address/port reusable. Unix sockets are plain
// ints; Windows uses syscall.Handle (socket_windows.go).
func setReuseAddr(fd uintptr) error {
	return syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1)
}
