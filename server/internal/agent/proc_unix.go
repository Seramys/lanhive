//go:build !windows

package agent

import (
	"os"
	"os/exec"
	"syscall"
)

// setProcAttrs puts the child in its own process group so the whole tree can
// be signalled at once.
func setProcAttrs(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killTree sends SIGKILL to the child's process group.
func killTree(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	pgid, err := syscall.Getpgid(cmd.Process.Pid)
	if err == nil {
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
	}
	_ = cmd.Process.Kill()
}

// attachJobObject is a Windows-only concept; a no-op elsewhere.
func attachJobObject(pid int) { _ = pid; _ = os.Getpid }
