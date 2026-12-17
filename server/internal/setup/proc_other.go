//go:build !windows

package setup

import "syscall"

func hiddenProcAttr() *syscall.SysProcAttr { return nil }
