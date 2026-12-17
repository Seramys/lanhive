//go:build !windows

package agent

import (
	"context"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/seramys/lanhive/server/internal/model"
)

func detectGPUs() []model.GPU {
	// Time-boxed like the Windows probe: a stuck vendor tool must not stall
	// the agent's first heartbeat.
	path, lerr := exec.LookPath("nvidia-smi")
	if lerr != nil {
		return appleGPU()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path,
		"--query-gpu=index,name,memory.total,memory.used",
		"--format=csv,noheader,nounits").Output()
	if err != nil {
		return appleGPU()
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
		name := strings.TrimSpace(parts[1])
		gpus = append(gpus, model.GPU{
			Index: idx, Name: name, VRAMTotalMB: total, VRAMUsedMB: used,
			MemBWGBps: estimateBW(name),
		})
	}
	return gpus
}

// appleGPU reports unified memory as a single logical GPU on Apple silicon.
func appleGPU() []model.GPU {
	out, err := exec.Command("sysctl", "-n", "hw.memsize").Output()
	if err != nil {
		return nil
	}
	b, _ := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	name, _ := exec.Command("sysctl", "-n", "machdep.cpu.brand_string").Output()
	// On Apple silicon the GPU can address roughly 75% of unified memory.
	return []model.GPU{{
		Index: 0, Name: strings.TrimSpace(string(name)),
		VRAMTotalMB: int(b / 1024 / 1024 * 3 / 4),
		MemBWGBps:   800,
	}}
}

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
	case strings.Contains(n, "3090"):
		return 936
	case strings.Contains(n, "3080"):
		return 760
	case strings.Contains(n, "h100"):
		return 3350
	case strings.Contains(n, "a100"):
		return 2039
	default:
		return 500
	}
}

func memInfo() (totalMB, usedMB int) {
	// Prefer /proc on Linux.
	out, err := exec.Command("sh", "-c", "free -m | awk '/Mem:/{print $2,$3}'").Output()
	if err == nil {
		f := strings.Fields(strings.TrimSpace(string(out)))
		if len(f) >= 2 {
			t, _ := strconv.Atoi(f[0])
			u, _ := strconv.Atoi(f[1])
			if t > 0 {
				return t, u
			}
		}
	}
	// macOS: total via sysctl; vm_stat provides the page counters for an
	// approximate used figure.
	if out, err := exec.Command("sysctl", "-n", "hw.memsize").Output(); err == nil {
		b, _ := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
		total := int(b / 1024 / 1024)
		used := macUsedMB()
		if used > total {
			used = total
		}
		return total, used
	}
	return 0, 0
}

// macUsedMB estimates used memory from vm_stat. Active, wired and compressed
// pages are in use; free, inactive, speculative and purgeable pages are
// reclaimable.
func macUsedMB() int {
	out, err := exec.Command("vm_stat").Output()
	if err != nil {
		return 0
	}
	pageSize := int64(4096)
	var active, wired, compressed int64
	for _, line := range strings.Split(string(out), "\n") {
		if i := strings.Index(line, "page size of"); i >= 0 {
			// Header: "Mach Virtual Memory Statistics: (page size of 16384 bytes)"
			f := strings.Fields(line[i:])
			if len(f) >= 4 {
				if n, err := strconv.ParseInt(f[3], 10, 64); err == nil && n > 0 {
					pageSize = n
				}
			}
			continue
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		n, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(val), "."), 10, 64)
		if err != nil {
			continue
		}
		switch strings.TrimSpace(key) {
		case "Pages active":
			active = n
		case "Pages wired down":
			wired = n
		case "Pages occupied by compressor":
			compressed = n
		}
	}
	return int((active + wired + compressed) * pageSize / 1024 / 1024)
}

func diskFreeGB(path string) float64 {
	// BSD/macOS df takes -g (1G blocks); Linux's POSIX df uses -Pk (1K blocks).
	args := []string{"-Pk", path}
	macOS := runtime.GOOS == "darwin"
	if macOS {
		args = []string{"-g", path}
	}
	out, err := exec.Command("df", args...).Output()
	if err != nil {
		return 0
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) < 2 {
		return 0
	}
	f := strings.Fields(lines[len(lines)-1])
	if len(f) < 4 {
		return 0
	}
	v, _ := strconv.ParseFloat(f[3], 64)
	if macOS {
		return v
	}
	// df -Pk reports 1K blocks; convert to GB.
	return v / 1024 / 1024
}

func cpuModel() string {
	if out, err := exec.Command("sh", "-c",
		"grep -m1 'model name' /proc/cpuinfo | cut -d: -f2").Output(); err == nil {
		s := strings.TrimSpace(string(out))
		if s != "" {
			return s
		}
	}
	if out, err := exec.Command("sysctl", "-n", "machdep.cpu.brand_string").Output(); err == nil {
		return strings.TrimSpace(string(out))
	}
	return "unknown"
}
