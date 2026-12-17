// Package demo seeds a realistic cluster so the product is fully explorable
// before any agent is installed. It is opt-in via --demo.
package demo

import (
	"fmt"
	"math/rand"
	"time"

	"github.com/seramys/lanhive/server/internal/model"
	"github.com/seramys/lanhive/server/internal/store"
)

// Seed registers four heterogeneous nodes matching the reference design:
// dual-4090 Linux box, M2 Ultra Mac, a modest Windows laptop, and a small NAS.
func Seed(st *store.Store) {
	nodes := []model.Node{
		{
			ID: "node-a", Name: "A机 · 4090×4", OS: "Linux", Arch: "amd64",
			Host: "192.168.1.21", Status: model.NodeOnline, Sharing: true,
			CPU: "Ryzen 9 7950X", CPUCores: 32, RAMTotalMB: 131072, RAMUsedMB: 18432,
			GPUs: []model.GPU{
				{Index: 0, Name: "NVIDIA RTX 4090", VRAMTotalMB: 24576, VRAMUsedMB: 1200, MemBWGBps: 1008, ComputeCap: "8.9"},
				{Index: 1, Name: "NVIDIA RTX 4090", VRAMTotalMB: 24576, VRAMUsedMB: 800, MemBWGBps: 1008, ComputeCap: "8.9"},
				{Index: 2, Name: "NVIDIA RTX 4090", VRAMTotalMB: 24576, VRAMUsedMB: 400, MemBWGBps: 1008, ComputeCap: "8.9"},
				{Index: 3, Name: "NVIDIA RTX 4090", VRAMTotalMB: 24576, VRAMUsedMB: 400, MemBWGBps: 1008, ComputeCap: "8.9"},
			},
			DiskFreeGB: 1840, SSDGBps: 6.8,
			LinkMbps: 10000, LinkRTTms: 0.12,
			Tags: []string{"flagship", "10gbe"}, Engine: "ollama",
			EngineAddr: "http://192.168.1.21:11434",
		},
		{
			ID: "node-b", Name: "B机 · M2 Ultra", OS: "macOS", Arch: "arm64",
			Host: "192.168.1.32", Status: model.NodeOnline, Sharing: true,
			CPU: "Apple M2 Ultra", CPUCores: 24, RAMTotalMB: 196608, RAMUsedMB: 41216,
			GPUs: []model.GPU{
				{Index: 0, Name: "Apple M2 Ultra (76-core GPU)", VRAMTotalMB: 147456, VRAMUsedMB: 32000, MemBWGBps: 800},
			},
			DiskFreeGB: 3120, SSDGBps: 5.4,
			LinkMbps: 10000, LinkRTTms: 0.15,
			Tags: []string{"unified-memory", "long-context"}, Engine: "ollama",
			EngineAddr: "http://192.168.1.32:11434",
		},
		{
			ID: "node-e", Name: "E机 · 4070 笔记本", OS: "Windows", Arch: "amd64",
			Host: "192.168.1.47", Status: model.NodeSleep, Sharing: false,
			CPU: "Intel i9-13900H", CPUCores: 20, RAMTotalMB: 65536, RAMUsedMB: 12000,
			GPUs: []model.GPU{
				{Index: 0, Name: "NVIDIA RTX 4070 Laptop", VRAMTotalMB: 8192, VRAMUsedMB: 400, MemBWGBps: 256, ComputeCap: "8.9"},
			},
			DiskFreeGB: 640, SSDGBps: 3.2,
			LinkMbps: 1000, LinkRTTms: 0.6,
			Tags: []string{"laptop"}, Engine: "ollama",
			EngineAddr: "http://192.168.1.47:11434",
		},
		{
			ID: "node-d", Name: "D机 · NAS 存储节点", OS: "Linux", Arch: "amd64",
			Host: "192.168.1.10", Status: model.NodeOnline, Sharing: true,
			CPU: "Intel N100", CPUCores: 4, RAMTotalMB: 32768, RAMUsedMB: 6144,
			GPUs: []model.GPU{
				{Index: 0, Name: "NVIDIA RTX 4000 SFF Ada", VRAMTotalMB: 16384, VRAMUsedMB: 200, MemBWGBps: 320},
				{Index: 1, Name: "NVIDIA RTX 4000 SFF Ada", VRAMTotalMB: 16384, VRAMUsedMB: 200, MemBWGBps: 320},
				{Index: 2, Name: "NVIDIA RTX 4000 SFF Ada", VRAMTotalMB: 16384, VRAMUsedMB: 200, MemBWGBps: 320},
			},
			DiskFreeGB: 14200, SSDGBps: 1.1,
			LinkMbps: 2500, LinkRTTms: 0.4,
			Tags: []string{"storage", "ssd-pool"}, Engine: "ollama",
			EngineAddr: "http://192.168.1.10:11434",
		},
	}
	for _, n := range nodes {
		n.LastSeen = time.Now()
		n.Demo = true
		st.UpsertNode(n)
	}
	st.AddTrace(model.Trace{
		Kind: "node", Title: "演示集群已载入",
		Detail: "4 台设备 · 288 GB 共享显存 · 10GbE 骨干", Status: "done",
	})

	// A live wave with some texture.
	for i := 0; i < 90; i++ {
		st.AppendWave(28 + 14*float64(i%17)/17 + rand.Float64()*6)
	}
}

// Describe summarises the seeded cluster for the CLI.
func Describe(st *store.Store) string {
	nodes := st.Nodes()
	total := 0
	for _, n := range nodes {
		total += n.VRAMTotalMB()
	}
	return fmt.Sprintf("演示集群：%d 台设备，%.0f GB 共享显存", len(nodes), float64(total)/1024)
}
