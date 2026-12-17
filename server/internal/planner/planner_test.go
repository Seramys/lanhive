package planner

import (
	"testing"

	"github.com/seramys/lanhive/server/internal/catalog"
	"github.com/seramys/lanhive/server/internal/model"
)

func node(id string, vramMB int, bw float64, linkMbps int, rtt float64) model.Node {
	return model.Node{
		ID: id, Name: id, Status: model.NodeOnline, Sharing: true,
		GPUs:       []model.GPU{{Name: "GPU", VRAMTotalMB: vramMB, MemBWGBps: bw}},
		RAMTotalMB: 65536, DiskFreeGB: 2000, SSDGBps: 3,
		LinkMbps: linkMbps, LinkRTTms: rtt,
	}
}

func TestSmallModelPrefersSingleReplica(t *testing.T) {
	spec, _ := catalog.ByID("llama3.1-8b")
	plan := Plan(PlanInput{
		Spec:  spec,
		Nodes: []model.Node{node("a", 24576, 1008, 10000, 0.12), node("b", 24576, 1008, 10000, 0.12)},
		Mode:  "efficiency",
	})
	if plan.Chosen.Kind != "single" {
		t.Fatalf("expected single replica, got %s (tier %d): %s", plan.Chosen.Kind, plan.Chosen.Tier, plan.Chosen.Reason)
	}
	if plan.Chosen.Replicas != 2 {
		t.Fatalf("expected 2 replicas, got %d", plan.Chosen.Replicas)
	}
	if plan.Chosen.TokPS < 50 {
		t.Fatalf("8B on a 4090 should be well above 50 tok/s, got %.1f", plan.Chosen.TokPS)
	}
}

func TestLargeModelBeatsSplitWithOffloadOnGigabit(t *testing.T) {
	spec, _ := catalog.ByID("qwen2.5-72b")
	plan := Plan(PlanInput{
		Spec:  spec,
		Nodes: []model.Node{node("a", 24576, 1008, 1000, 0.6), node("b", 24576, 1008, 1000, 0.6)},
		Mode:  "efficiency",
	})
	var split, offload *model.PlanOption
	for i := range plan.Options {
		switch plan.Options[i].Kind {
		case "split":
			split = &plan.Options[i]
		case "offload":
			offload = &plan.Options[i]
		}
	}
	if split == nil || offload == nil {
		t.Fatalf("expected both split and offload options, got %+v", plan.Options)
	}
	if offload.Viable && split.Viable && offload.TokPS <= split.TokPS {
		t.Fatalf("on gigabit, offload (%.1f) should beat split (%.1f)", offload.TokPS, split.TokPS)
	}
	if plan.Chosen.Kind == "split" {
		t.Fatalf("planner should not pick a gigabit split, picked %.1f tok/s via %s", plan.Chosen.TokPS, plan.Chosen.Reason)
	}
}

func TestSplitWinsOn10GbE(t *testing.T) {
	spec, _ := catalog.ByID("qwen2.5-72b")
	plan := Plan(PlanInput{
		Spec: spec,
		Nodes: []model.Node{
			node("a", 24576, 1008, 10000, 0.12),
			node("b", 24576, 1008, 10000, 0.12),
			node("c", 24576, 1008, 10000, 0.12),
		},
		Mode: "efficiency",
	})
	var splitTok float64
	for _, o := range plan.Options {
		if o.Kind == "split" {
			splitTok = o.TokPS
			if !o.Viable {
				t.Fatalf("split should be viable on 10GbE: %s", o.Reason)
			}
			if len(o.Nodes) < 2 {
				t.Fatalf("split should span at least 2 nodes, got %v", o.Nodes)
			}
			sum := 0
			for _, l := range o.LayerSplit {
				sum += l
			}
			if sum != spec.Layers {
				t.Fatalf("layer split sums to %d, want %d", sum, spec.Layers)
			}
		}
	}
	if splitTok <= 0 {
		t.Fatal("split produced no throughput estimate")
	}
}

func TestLocalModeNeverSplits(t *testing.T) {
	spec, _ := catalog.ByID("qwen2.5-72b")
	plan := Plan(PlanInput{
		Spec:  spec,
		Nodes: []model.Node{node("a", 24576, 1008, 10000, 0.12), node("b", 24576, 1008, 10000, 0.12), node("c", 24576, 1008, 10000, 0.12)},
		Mode:  "local",
	})
	for _, o := range plan.Options {
		if o.Kind == "split" && o.Viable {
			t.Fatalf("local mode must not offer a viable split: %+v", o)
		}
	}
	if plan.Chosen.Kind == "split" {
		t.Fatal("local mode chose split")
	}
}

func TestMoEOffersSSD(t *testing.T) {
	// Qwen3-30B-A3B activates only ~3.3B params per token, so streaming from a
	// fast NVMe is genuinely usable where Mixtral-8x7B (12.9B active) is not.
	spec, _ := catalog.ByID("qwen3-30b-a3b")
	n := node("nas", 12288, 504, 2500, 0.4)
	n.SSDGBps = 7.0
	n.RAMTotalMB = 32768
	plan := Plan(PlanInput{
		Spec:  spec,
		Nodes: []model.Node{n},
		Mode:  "efficiency",
	})
	var found bool
	for _, o := range plan.Options {
		if o.Kind == "ssd" {
			if !o.Viable {
				t.Fatalf("expected a viable SSD option for a 3.3B-active MoE on fast NVMe, got: %s", o.Reason)
			}
			if o.TokPS < 2 {
				t.Fatalf("viable SSD option should be above the 2 tok/s floor, got %.1f", o.TokPS)
			}
			found = true
		}
	}
	if !found {
		t.Fatal("expected an SSD option to be evaluated for a MoE")
	}
}

// A dense-heavy MoE over a slow SSD must be rejected, not silently offered.
func TestSSDRejectedBelowFloor(t *testing.T) {
	spec, _ := catalog.ByID("mixtral-8x7b")
	n := node("nas", 12288, 504, 2500, 0.4)
	n.SSDGBps = 7.0
	plan := Plan(PlanInput{Spec: spec, Nodes: []model.Node{n}, Mode: "efficiency"})
	for _, o := range plan.Options {
		if o.Kind == "ssd" {
			if o.Viable {
				t.Fatalf("Mixtral streaming at ~0.6 tok/s must not be offered as viable, got %.1f", o.TokPS)
			}
			if o.Reason == "" {
				t.Fatal("rejected SSD option needs a reason")
			}
		}
	}
}

func TestNothingFits(t *testing.T) {
	spec, _ := catalog.ByID("deepseek-v3")
	plan := Plan(PlanInput{
		Spec:  spec,
		Nodes: []model.Node{node("tiny", 8192, 256, 1000, 0.6)},
		Mode:  "efficiency",
	})
	if plan.Chosen.Viable {
		t.Fatalf("671B should not fit on 8GB, got %+v", plan.Chosen)
	}
	if plan.Chosen.Reason == "" {
		t.Fatal("expected an explanatory reason when nothing fits")
	}
}

func TestQuantTierHelpsBeforeSplit(t *testing.T) {
	spec, _ := catalog.ByID("qwen2.5-32b")
	// A 24 GB card fits 32B at Q3 but not Q5; the planner should surface a
	// quant option that beats splitting.
	plan := Plan(PlanInput{
		Spec:  spec,
		Quant: "Q5_K_M",
		Nodes: []model.Node{node("a", 24576, 1008, 1000, 0.6)},
		Mode:  "efficiency",
	})
	var quant *model.PlanOption
	for i := range plan.Options {
		if plan.Options[i].Kind == "quant" {
			quant = &plan.Options[i]
		}
	}
	if quant == nil || !quant.Viable {
		t.Fatalf("expected a viable quant option, got %+v", quant)
	}
}

// A replicated deployment must not be confused with a split: replicas each
// serve the whole model, so routing picks one host, it does not stitch stages.
func TestReplicatedDeploymentHasReplicaHosts(t *testing.T) {
	spec, _ := catalog.ByID("llama3.1-8b")
	plan := Plan(PlanInput{
		Spec:  spec,
		Nodes: []model.Node{node("a", 24576, 1008, 10000, 0.12), node("b", 24576, 1008, 10000, 0.12)},
		Mode:  "efficiency",
	})
	if plan.Chosen.Kind != "single" {
		t.Fatalf("expected a replicated single deployment, got %s", plan.Chosen.Kind)
	}
	if len(plan.Chosen.ReplicaNodes) != 2 {
		t.Fatalf("expected 2 replica hosts, got %v", plan.Chosen.ReplicaNodes)
	}
	if plan.Chosen.LayerSplit != nil {
		t.Fatalf("a replicated deployment must have no layer split, got %v", plan.Chosen.LayerSplit)
	}
}

// A split, by contrast, must have a layer map and no replica hosts.
func TestSplitHasLayersNotReplicas(t *testing.T) {
	spec, _ := catalog.ByID("qwen2.5-72b")
	plan := Plan(PlanInput{
		Spec: spec,
		Nodes: []model.Node{
			node("a", 49152, 1008, 10000, 0.12),
			node("b", 49152, 1008, 10000, 0.12),
			node("c", 49152, 1008, 10000, 0.12),
		},
		Mode: "efficiency",
	})
	var split *model.PlanOption
	for i := range plan.Options {
		if plan.Options[i].Kind == "split" && plan.Options[i].Viable {
			split = &plan.Options[i]
		}
	}
	if split == nil {
		t.Fatal("expected a viable split on 10GbE with 48GB cards")
	}
	if len(split.ReplicaNodes) != 0 {
		t.Fatalf("a split must not carry replica hosts, got %v", split.ReplicaNodes)
	}
	if len(split.LayerSplit) < 2 {
		t.Fatalf("a split needs a layer map across stages, got %v", split.LayerSplit)
	}
}

// A cluster of ordinary PCs with no discrete GPUs must still be usable: the
// planner should offer a CPU-resident single deployment for a small model.
func TestCPUOnlyNodeCanRunSmallModel(t *testing.T) {
	spec, _ := catalog.ByID("llama3.1-8b")
	n := model.Node{
		ID: "pc", Name: "pc", Status: model.NodeOnline, Sharing: true,
		RAMTotalMB: 32768, RAMUsedMB: 4096, DiskFreeGB: 500, SSDGBps: 3,
		LinkMbps: 1000, LinkRTTms: 0.6,
	}
	plan := Plan(PlanInput{Spec: spec, Nodes: []model.Node{n}, Mode: "efficiency"})
	if !plan.Chosen.Viable {
		t.Fatalf("8B should run on a 32GB CPU-only PC, got: %s", plan.Chosen.Reason)
	}
	if plan.Chosen.Kind != "single" {
		t.Fatalf("expected a CPU-resident single deployment, got %s", plan.Chosen.Kind)
	}
	if plan.Chosen.TokPS <= 0 || plan.Chosen.TokPS > 15 {
		t.Fatalf("CPU-only 8B tok/s should be low but positive, got %.1f", plan.Chosen.TokPS)
	}
}

// A CPU-only node must not be offered a model too large for its RAM.
func TestCPUOnlyRejectsTooLargeModel(t *testing.T) {
	spec, _ := catalog.ByID("qwen2.5-72b")
	n := model.Node{
		ID: "pc", Name: "pc", Status: model.NodeOnline, Sharing: true,
		RAMTotalMB: 16384, RAMUsedMB: 2048, DiskFreeGB: 500, SSDGBps: 3,
		LinkMbps: 1000, LinkRTTms: 0.6,
	}
	plan := Plan(PlanInput{Spec: spec, Nodes: []model.Node{n}, Mode: "efficiency"})
	if plan.Chosen.Kind == "single" {
		t.Fatal("72B cannot fit in 16GB of RAM")
	}
}
