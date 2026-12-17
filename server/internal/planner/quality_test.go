package planner

import (
	"testing"

	"github.com/seramys/lanhive/server/internal/catalog"
	"github.com/seramys/lanhive/server/internal/model"
)

func gpuNode(id string, vramMB int, bw float64) model.Node {
	return model.Node{
		ID: id, Name: id, Status: model.NodeOnline, Sharing: true,
		RAMTotalMB: 131072, RAMUsedMB: 4096, DiskFreeGB: 2000, SSDGBps: 6,
		LinkMbps: 10000, LinkRTTms: 0.15,
		GPUs: []model.GPU{{Index: 0, Name: "RTX 4090", VRAMTotalMB: vramMB, MemBWGBps: bw}},
	}
}

// The user's chosen quantization is not a suggestion: if it fits, the planner
// must deploy it. It used to always downgrade because a smaller quant is
// faster, which silently traded quality for speed.
func TestPlannerHonoursRequestedQuant(t *testing.T) {
	spec, _ := catalog.ByID("qwen2.5-32b")
	nodes := []model.Node{gpuNode("a", 49152, 1008)}
	plan := Plan(PlanInput{Spec: spec, Quant: "Q8_0", Nodes: nodes, Mode: "efficiency", ContextLen: 8192})
	if plan.Chosen.Quant != "Q8_0" {
		t.Fatalf("requested Q8_0, planner chose %s (%s)", plan.Chosen.Quant, plan.Chosen.Label)
	}
	if plan.Chosen.Tier == 1 {
		t.Fatalf("a quant that already fits must not be offered as a downgrade tier")
	}
}

// Downgrading is still offered when the requested quant does not fit.
func TestPlannerDowngradesWhenRequestedDoesNotFit(t *testing.T) {
	spec, _ := catalog.ByID("qwen2.5-32b")
	// 24 GB: Q8_0 (~61 GB) and Q5_K_M (~22 GB with KV) do not fit; Q3_K_M does.
	nodes := []model.Node{gpuNode("a", 24576, 1008)}
	plan := Plan(PlanInput{Spec: spec, Quant: "Q8_0", Nodes: nodes, Mode: "efficiency", ContextLen: 8192})
	if plan.Chosen.Tier != 1 || plan.Chosen.Quant == "Q8_0" {
		t.Fatalf("expected a quant downgrade, got tier %d quant %s", plan.Chosen.Tier, plan.Chosen.Quant)
	}
}

// KV reservation uses the context the engine is launched with. Reserving the
// model's advertised maximum (131k) pushed models that fit into offload/split.
func TestKVCacheUsesLaunchContext(t *testing.T) {
	spec, _ := catalog.ByID("qwen2.5-32b")
	full := spec.KVCacheGBAt(131072)
	launch := spec.KVCacheGBAt(8192)
	if full <= launch {
		t.Fatalf("full-context KV (%.1f) should exceed launch-context KV (%.1f)", full, launch)
	}
	// A 32B Q4 (~19 GB) plus its 8192-context KV must fit a 24 GB card.
	plan := Plan(PlanInput{Spec: spec, Quant: "Q4_K_M", Nodes: []model.Node{gpuNode("a", 24576, 1008)}, Mode: "efficiency", ContextLen: 8192})
	if plan.Chosen.Kind != "single" {
		t.Fatalf("32B Q4 should fit a 24 GB card at 8k context, planner chose %s: %s", plan.Chosen.Kind, plan.Chosen.Reason)
	}
}

// Local/privacy mode means one machine serves the model: no cross-machine
// replicas and no split.
func TestLocalModeUsesSingleMachine(t *testing.T) {
	spec, _ := catalog.ByID("llama3.1-8b")
	nodes := []model.Node{
		gpuNode("desktop", 24576, 1008),
		gpuNode("other-pc", 24576, 1008),
		gpuNode("laptop", 8192, 256),
	}
	plan := Plan(PlanInput{Spec: spec, Quant: "Q4_K_M", Nodes: nodes, Mode: "local", ContextLen: 8192})
	if plan.Chosen.Replicas > 1 {
		t.Fatalf("local mode must not replicate across machines, got %d replicas on %v",
			plan.Chosen.Replicas, plan.Chosen.ReplicaNodes)
	}
	if plan.Chosen.Kind == "split" {
		t.Fatalf("local mode must not split")
	}
}

// Efficiency mode still replicates when several machines fit the model.
func TestEfficiencyModeReplicates(t *testing.T) {
	spec, _ := catalog.ByID("llama3.1-8b")
	nodes := []model.Node{gpuNode("a", 24576, 1008), gpuNode("b", 24576, 1008)}
	plan := Plan(PlanInput{Spec: spec, Quant: "Q4_K_M", Nodes: nodes, Mode: "efficiency", ContextLen: 8192})
	if plan.Chosen.Replicas != 2 {
		t.Fatalf("expected 2 replicas, got %d", plan.Chosen.Replicas)
	}
}

// A node that measured its memory bandwidth must be predicted from that value,
// not from the DDR4 constant: otherwise a DDR5 machine and a DDR4 one look the
// same to the planner.
func TestCPUOnlyUsesMeasuredMemoryBandwidth(t *testing.T) {
	spec, _ := catalog.ByID("llama3.1-8b")
	slow := model.Node{ID: "a", Name: "a", Status: model.NodeOnline, Sharing: true,
		RAMTotalMB: 65536, RAMUsedMB: 1024, MemBWGBps: 30}
	fast := slow
	fast.ID, fast.Name, fast.MemBWGBps = "b", "b", 90
	slowTPS := EstimateCPUOnlyNode(spec, "Q4_K_M", slow)
	fastTPS := EstimateCPUOnlyNode(spec, "Q4_K_M", fast)
	if fastTPS <= slowTPS*1.5 {
		t.Fatalf("3x memory bandwidth should predict much faster CPU decode: slow %.1f fast %.1f", slowTPS, fastTPS)
	}
	// An unmeasured node falls back to the constant, not to zero.
	unmeasured := model.Node{ID: "c", Name: "c", Status: model.NodeOnline, Sharing: true, RAMTotalMB: 65536}
	if EstimateCPUOnlyNode(spec, "Q4_K_M", unmeasured) <= 0 {
		t.Fatal("an unmeasured node should still get a CPU estimate")
	}
}

// Prefill and batch estimates must be monotonic in the inputs that drive them.
func TestPrefillAndBatchEstimates(t *testing.T) {
	if PrefillSeconds(1024, 40) <= PrefillSeconds(512, 40) {
		t.Fatal("a longer prompt must take longer to prefill")
	}
	if PrefillSeconds(512, 20) <= PrefillSeconds(512, 40) {
		t.Fatal("a slower decode rate must take longer to prefill")
	}
	if BatchTokPS(40, 1, false) != 40 {
		t.Fatal("batch=1 must equal the single-sequence rate")
	}
	if b := BatchTokPS(40, 4, false); b <= 40 || b >= 160 {
		t.Fatalf("batch throughput should be sub-linear, got %.1f", b)
	}
	// CPU scales worse than GPU for the same batch.
	if BatchTokPS(40, 4, true) >= BatchTokPS(40, 4, false) {
		t.Fatal("CPU batch scaling should be weaker than GPU")
	}
	// TTFT includes prompt processing, so it is always above one decode step.
	if TimeToFirstTokenMs(4096, 20) <= TimeToFirstTokenMs(64, 20) {
		t.Fatal("TTFT should grow with prompt length")
	}
}

// Every viable option carries a TTFT and a batch throughput so the UI can show
// what a user will actually experience.
func TestPlanOptionsCarryTiming(t *testing.T) {
	spec, _ := catalog.ByID("llama3.1-8b")
	plan := Plan(PlanInput{Spec: spec, Quant: "Q4_K_M", ContextLen: 8192, Parallel: 2,
		Nodes: []model.Node{gpuNode("a", 24576, 1008)}})
	for _, o := range plan.Options {
		if o.Viable && (o.TTFTMs <= 0 || o.BatchTokPS <= 0) {
			t.Fatalf("viable option %s is missing timing: ttft=%.0f batch=%.1f", o.Kind, o.TTFTMs, o.BatchTokPS)
		}
	}
	if plan.PrefillMS <= 0 {
		t.Fatal("plan should report a prefill estimate")
	}
}

// A node whose engine never started still counts: that is the desktop app's
// own node, served by the coordinator's engine registry. Excluding it made a
// single-machine cluster unable to deploy anything, while the planner claimed
// the model did not fit on a machine that had plenty of memory.
func TestEngineNoneNodeStillPlans(t *testing.T) {
	spec, _ := catalog.ByID("llama3.1-8b")
	n := gpuNode("a", 24576, 1008)
	n.Engine = "none"
	plan := Plan(PlanInput{Spec: spec, Quant: "Q4_K_M", Nodes: []model.Node{n}, ContextLen: 8192})
	if !plan.Chosen.Viable {
		t.Fatalf("the desktop's own node must be plannable, got %s: %s", plan.Chosen.Kind, plan.Chosen.Reason)
	}
}

// A manual node with no address is unreachable and must not be chosen.
func TestManualNodeWithoutAddressIsSkipped(t *testing.T) {
	spec, _ := catalog.ByID("llama3.1-8b")
	n := gpuNode("a", 24576, 1008)
	n.Manual = true
	n.EngineAddr = ""
	plan := Plan(PlanInput{Spec: spec, Quant: "Q4_K_M", Nodes: []model.Node{n}, ContextLen: 8192})
	if plan.Chosen.Viable {
		t.Fatalf("an unreachable manual node must not be viable, got %s", plan.Chosen.Kind)
	}
}
