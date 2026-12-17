//go:build windows

package agent

import (
	"os/exec"
	"strconv"
	"syscall"
	"unsafe"
)

// Windows process handling: engines hold VRAM, so an orphaned process is worse
// than an exited one. Every engine is started in its own process group and
// killed as a tree.

const (
	createNewProcessGroup        = 0x00000200
	jobObjectExtendedInfo        = 9
	jobObjectLimitKillOnJobClose = 0x2000
)

var (
	kernel32      = syscall.NewLazyDLL("kernel32.dll")
	procCreateJob = kernel32.NewProc("CreateJobObjectW")
	procSetInfo   = kernel32.NewProc("SetInformationJobObject")
	procAssignJob = kernel32.NewProc("AssignProcessToJobObject")
)

type jobObjectBasicLimit struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

type ioCounters struct {
	ReadOperationCount  uint64
	WriteOperationCount uint64
	OtherOperationCount uint64
	ReadTransferCount   uint64
	WriteTransferCount  uint64
	OtherTransferCount  uint64
}

type jobObjectExtendedLimit struct {
	BasicLimitInformation jobObjectBasicLimit
	IoInfo                ioCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

// setProcAttrs puts the child in its own process group.
func setProcAttrs(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNewProcessGroup}
}

// killTree terminates the process and everything it spawned.
func killTree(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	pid := cmd.Process.Pid
	// taskkill /T /F kills the whole tree; it is present on every supported
	// Windows version and handles grandchildren that Go cannot see.
	_ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid)).Run()
	_ = cmd.Process.Kill()
}

// attachJobObject is retained for callers that want kill-on-close semantics.
// It is best-effort: if the job object cannot be created, the taskkill path
// above still reaps the tree.
func attachJobObject(pid int) {
	job, _, _ := procCreateJob.Call(0, 0, 0)
	if job == 0 {
		return
	}
	var info jobObjectExtendedLimit
	info.BasicLimitInformation.LimitFlags = jobObjectLimitKillOnJobClose
	procSetInfo.Call(job, jobObjectExtendedInfo, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info))

	const processAllAccess = 0x1F0FFF
	h, err := syscall.OpenProcess(processAllAccess, false, uint32(pid))
	if err != nil {
		return
	}
	defer syscall.CloseHandle(h)
	procAssignJob.Call(job, uintptr(h))
}
