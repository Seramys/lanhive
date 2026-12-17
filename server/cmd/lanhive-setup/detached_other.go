//go:build !windows

package main

import "syscall"

// detachedSetup puts the child in its own session so it survives this process.
func detachedSetup() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true}
}
