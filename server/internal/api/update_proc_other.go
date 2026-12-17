//go:build !windows

package api

import "syscall"

// detachedProcAttr puts the installer in its own session so it outlives this
// process.
func detachedProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true}
}
