//go:build windows

package agent

import (
	"context"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows/registry"

	"github.com/seramys/lanhive/server/internal/model"
)

func detectGPUs() []model.GPU {
	// nvidia-smi is present wherever CUDA is installed; it is the most
	// reliable cross-vendor-independent source on Windows.
	//
	// It must be looked up and time-boxed first. On a machine without an
	// NVIDIA driver, Windows' "app execution alias" stub makes the bare name
	// resolve to a Store redirector that hangs for minutes; the probe then
	// never returned and the whole agent stalled before its first heartbeat.
	path, err := exec.LookPath("nvidia-smi")
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path,
		"--query-gpu=index,name,memory.total,memory.used,clocks.max.memory",
		"--format=csv,noheader,nounits").Output()
	if err != nil {
		return nil
	}
	var gpus []model.GPU
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		parts := strings.Split(line, ",")
		if len(parts) < 4 {
			continue
		}
		idx, _ := strconv.Atoi(strings.TrimSpace(parts[0]))
		total, _ := strconv.Atoi(strings.TrimSpace(parts[2]))
		used, _ := strconv.Atoi(strings.TrimSpace(parts[3]))
		// mem clock is in MHz; approximate bandwidth is not derivable without
		// bus width, so leave it zero and let the coordinator use a default.
		gpus = append(gpus, model.GPU{
			Index:       idx,
			Name:        strings.TrimSpace(parts[1]),
			VRAMTotalMB: total,
			VRAMUsedMB:  used,
			MemBWGBps:   estimateBW(strings.TrimSpace(parts[1])),
		})
	}
	return gpus
}

// estimateBW maps common consumer/datacenter parts to published bandwidths.
func estimateBW(name string) float64 {
	n := strings.ToLower(name)
	switch {
	case strings.Contains(n, "5090"):
		return 1792
	case strings.Contains(n, "4090"):
		return 1008
	case strings.Contains(n, "4080"):
		return 717
	case strings.Contains(n, "4070"):
		return 504
	case strings.Contains(n, "4060"):
		return 272
	case strings.Contains(n, "3090"):
		return 936
	case strings.Contains(n, "3080"):
		return 760
	case strings.Contains(n, "h100"):
		return 3350
	case strings.Contains(n, "a100"):
		return 2039
	case strings.Contains(n, "l40"):
		return 864
	default:
		return 500
	}
}

// System facts come from Win32 directly.
//
// These used to shell out to PowerShell (`Get-CimInstance`, `Get-PSDrive`).
// Every heartbeat re-ran them, and each PowerShell start flashed a console
// window on screen, which looked like the app was spawning processes in the
// background. The calls below use the same APIs PowerShell wraps, so nothing
// is spawned at all.
func memInfo() (totalMB, usedMB int) {
	var st memoryStatusEx
	st.Length = uint32(unsafe.Sizeof(st))
	if ok, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&st))); ok == 0 {
		return 0, 0
	}
	totKB := st.TotalPhys / 1024
	availKB := st.AvailPhys / 1024
	return int(totKB / 1024), int((totKB - availKB) / 1024)
}

// diskFreeGB reports free space on the volume that holds path.
func diskFreeGB(path string) float64 {
	if path == "" {
		path = "."
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return 0
	}
	root := filepath.VolumeName(abs) + `\`
	p, err := syscall.UTF16PtrFromString(root)
	if err != nil {
		return 0
	}
	var free, total, totalFree uint64
	ok, _, _ := procGetDiskFreeSpaceEx.Call(uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&free)),
		uintptr(unsafe.Pointer(&total)),
		uintptr(unsafe.Pointer(&totalFree)))
	if ok == 0 {
		return 0
	}
	return float64(free) / (1024 * 1024 * 1024)
}

// cpuModel reads the processor brand string from the registry, which is where
// Win32_Processor gets it; no process is started.
func cpuModel() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE,
		`HARDWARE\DESCRIPTION\System\CentralProcessor\0`, registry.QUERY_VALUE)
	if err != nil {
		return "unknown"
	}
	defer k.Close()
	name, _, err := k.GetStringValue("ProcessorNameString")
	if err != nil || strings.TrimSpace(name) == "" {
		return "unknown"
	}
	return strings.TrimSpace(name)
}

// memoryStatusEx mirrors MEMORYSTATUSEX.
type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

var (
	kernel32agent            = syscall.NewLazyDLL("kernel32.dll")
	procGlobalMemoryStatusEx = kernel32agent.NewProc("GlobalMemoryStatusEx")
	procGetDiskFreeSpaceEx   = kernel32agent.NewProc("GetDiskFreeSpaceExW")
)
