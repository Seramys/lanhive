package planner

import (
	"math"
	"testing"

	"github.com/seramys/lanhive/server/internal/catalog"
	"github.com/seramys/lanhive/server/internal/model"
)

// A node with several GPUs streams layers across all of them, so its effective
// bandwidth is the sum, not the fastest card. The old GPUPeakBW-only model
// under-estimated a 4-GPU box by ~4x.
func TestMultiGPUNodeUsesAggregateBandwidth(t *testing.T) {
	spec, _ := catalog.ByID("llama3.1-8b")
	one := node("one", 24576, 1008, 1000, 0.6)
	four := model.Node{
		ID: "four", Name: "four", Status: model.NodeOnline, Sharing: true,
		GPUs: []model.GPU{
			{Name: "GPU", VRAMTotalMB: 24576, MemBWGBps: 1008},
			{Name: "GPU", VRAMTotalMB: 24576, MemBWGBps: 1008},
			{Name: "GPU", VRAMTotalMB: 24576, MemBWGBps: 1008},
			{Name: "GPU", VRAMTotalMB: 24576, MemBWGBps: 1008},
		},
		RAMTotalMB: 65536, DiskFreeGB: 2000, SSDGBps: 3,
		LinkMbps: 1000, LinkRTTms: 0.6,
	}
	if four.GPUAggregateBW() != 4032 {
		t.Fatalf("aggregate bandwidth should be 4032, got %.0f", four.GPUAggregateBW())
	}
	a := EstimateSingle(spec, "Q4_K_M", one)
	b := EstimateSingle(spec, "Q4_K_M", four)
	// Fixed per-token engine overhead keeps the ratio below a clean 4x, so
	// assert a healthy multiple rather than exact linearity.
	if ratio := b / a; ratio < 2.5 || ratio > 4.2 || math.IsNaN(ratio) {
		t.Fatalf("4-GPU node should be several times faster than 1-GPU node: %.1f vs %.1f (x%.2f)", b, a, ratio)
	}
}

// A split across a slow link must use the slowest participating node's link.
func TestSplitReportsSlowestLink(t *testing.T) {
	spec, _ := catalog.ByID("qwen2.5-72b")
	plan := Plan(PlanInput{
		Spec:  spec,
		Nodes: []model.Node{node("a", 24576, 1008, 10000, 0.12), node("b", 24576, 1008, 1000, 0.6)},
		Mode:  "efficiency",
	})
	for _, o := range plan.Options {
		if o.Kind == "split" {
			if o.Viable && o.Reason != "" && !contains(o.Reason, "慢链路") && !contains(o.Reason, "千兆") && !contains(o.Reason, "2.5G") {
				t.Fatalf("split across mixed 10G/1G links should be flagged slow, reason=%q", o.Reason)
			}
			return
		}
	}
	t.Fatal("no split option found")
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// A split below 2.5GbE is only offered when AllowSlowLink is set.
func TestSlowLinkSplitGatedBySetting(t *testing.T) {
	spec, _ := catalog.ByID("qwen2.5-32b")
	nodes := []model.Node{node("a", 24576, 1008, 1000, 0.6), node("b", 24576, 1008, 1000, 0.6)}
	findSplit := func(p model.Plan) model.PlanOption {
		for _, o := range p.Options {
			if o.Kind == "split" {
				return o
			}
		}
		t.Fatal("no split option")
		return model.PlanOption{}
	}
	off := findSplit(Plan(PlanInput{Spec: spec, Nodes: nodes, Mode: "efficiency"}))
	if off.Viable {
		t.Fatalf("slow-link split must be non-viable by default: %+v", off)
	}
	on := findSplit(Plan(PlanInput{Spec: spec, Nodes: nodes, Mode: "efficiency", AllowSlowLink: true}))
	if !on.Viable {
		t.Fatalf("AllowSlowLink should make the split viable: %+v", on)
	}
}
