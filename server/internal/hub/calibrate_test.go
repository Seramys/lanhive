package hub

import (
	"math"
	"path/filepath"
	"testing"

	"github.com/seramys/lanhive/server/internal/catalog"
	"github.com/seramys/lanhive/server/internal/engine"
	"github.com/seramys/lanhive/server/internal/model"
	"github.com/seramys/lanhive/server/internal/planner"
	"github.com/seramys/lanhive/server/internal/store"
)

func TestCalibratorNeedsEnoughSamples(t *testing.T) {
	c := NewCalibrator("")
	nodes := []string{"a", "b"}
	// One wild measurement must not move the factor.
	c.Record("single", "Q4_K_M", nodes, 999, 40)
	if f := c.Factor("single", "Q4_K_M", nodes); f != 1 {
		t.Fatalf("a single sample should not be trusted, got factor %.2f", f)
	}
	for i := 0; i < 2; i++ {
		c.Record("single", "Q4_K_M", nodes, 999, 40)
	}
	if f := c.Factor("single", "Q4_K_M", nodes); f <= 1 {
		t.Fatalf("after 3 consistent samples the factor should rise, got %.2f", f)
	}
}

func TestCalibratorClampsAndOrderMatters(t *testing.T) {
	c := NewCalibrator("")
	nodes := []string{"b", "a"}
	for i := 0; i < 6; i++ {
		c.Record("single", "Q4_K_M", nodes, 400, 10) // wildly optimistic reality
	}
	// Key is order-independent: sorted node ids.
	if f := c.Factor("single", "Q4_K_M", []string{"a", "b"}); f != 4 {
		t.Fatalf("factor should clamp to 4, got %.2f", f)
	}
}

func TestCalibrationRepicksWinner(t *testing.T) {
	spec, _ := catalog.ByID("qwen2.5-32b")
	mk := func(id string, vram int, bw float64) model.Node {
		return model.Node{
			ID: id, Name: id, Status: model.NodeOnline, Sharing: true,
			GPUs:       []model.GPU{{VRAMTotalMB: vram, MemBWGBps: bw}},
			RAMTotalMB: 65536, LinkMbps: 10000, LinkRTTms: 0.1, DiskFreeGB: 1000, SSDGBps: 3,
		}
	}
	plan := planner.Plan(planner.PlanInput{
		Spec:  spec,
		Nodes: []model.Node{mk("fast", 49152, 1008), mk("slow", 49152, 300)},
		Mode:  "efficiency",
	})
	before := plan.Chosen

	// Reality says the shape that won is three times slower than predicted.
	c := NewCalibrator("")
	for i := 0; i < 5; i++ {
		c.Record(before.Kind, before.Quant, before.Nodes, before.TokPS/3, before.TokPS)
	}
	applyCalibration(&plan, c)

	var adjusted float64
	for _, o := range plan.Options {
		if o.Kind == before.Kind && o.Viable {
			adjusted = o.TokPS
		}
	}
	if adjusted <= 0 {
		t.Fatal("calibrated option lost its throughput")
	}
	if math.Abs(adjusted-before.TokPS) < 1 {
		t.Fatalf("calibration did not change the estimate: before %.1f after %.1f", before.TokPS, adjusted)
	}
}

func TestCalibratorPersists(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cal.json")
	c := NewCalibrator(path)
	for i := 0; i < 4; i++ {
		c.Record("split", "Q4_K_M", []string{"x", "y"}, 12, 10)
	}
	c.Flush()

	again := NewCalibrator(path)
	if f := again.Factor("split", "Q4_K_M", []string{"y", "x"}); f == 1 {
		t.Fatal("calibration did not survive a reload")
	}
}

// Pinning a tier must be honoured: an operator who asks for "single machine"
// gets a single machine even when the planner would prefer a split, and a tier
// that cannot work is reported rather than silently replaced.
func TestPlanForHonoursPinnedTier(t *testing.T) {
	st := store.New()
	st.UpsertNode(model.Node{ID: "a", Name: "a", Status: model.NodeOnline, Sharing: true,
		RAMTotalMB: 131072, LinkMbps: 10000, LinkRTTms: 0.1,
		GPUs: []model.GPU{{Index: 0, Name: "x", VRAMTotalMB: 24576, MemBWGBps: 1008}}})
	st.UpsertNode(model.Node{ID: "b", Name: "b", Status: model.NodeOnline, Sharing: true,
		RAMTotalMB: 131072, LinkMbps: 10000, LinkRTTms: 0.1,
		GPUs: []model.GPU{{Index: 0, Name: "x", VRAMTotalMB: 24576, MemBWGBps: 1008}}})
	h := New(st, engine.NewRegistry("demo"))

	// Unpinned: the planner decides.
	p, err := h.PlanFor("llama3.1-8b", "Q4_K_M", "efficiency", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if p.Chosen.Tier == 0 {
		t.Fatal("an unpinned plan should have a chosen tier")
	}

	// Pinned to tier 2 (single machine).
	p, err = h.PlanFor("llama3.1-8b", "Q4_K_M", "efficiency", 2, false)
	if err != nil {
		t.Fatal(err)
	}
	if p.Chosen.Tier != 2 {
		t.Fatalf("pinned to tier 2, got tier %d (%s)", p.Chosen.Tier, p.Chosen.Kind)
	}

	// Pinned to a tier that cannot work for this model: reported, not replaced.
	p, err = h.PlanFor("qwen2.5-72b", "Q4_K_M", "efficiency", 4, false)
	if err != nil {
		t.Fatal(err)
	}
	if p.Chosen.Tier != 4 {
		t.Fatalf("pinned to tier 4, got tier %d", p.Chosen.Tier)
	}
	if p.Chosen.Viable {
		t.Log("tier 4 is viable here; the point is it was not replaced by another tier")
	}
}

// "Single copy" is a different request from "one machine": with several capable
// machines the default spreads copies, and asking for a single replica must
// keep exactly one.
func TestSingleReplicaCapsCopies(t *testing.T) {
	st := store.New()
	for _, id := range []string{"a", "b", "c"} {
		st.UpsertNode(model.Node{ID: id, Name: id, Status: model.NodeOnline, Sharing: true,
			RAMTotalMB: 131072, LinkMbps: 10000, LinkRTTms: 0.1,
			GPUs: []model.GPU{{Index: 0, Name: "x", VRAMTotalMB: 24576, MemBWGBps: 1008}}})
	}
	h := New(st, engine.NewRegistry("demo"))

	auto, err := h.PlanFor("llama3.1-8b", "Q4_K_M", "efficiency", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if auto.Chosen.Replicas < 2 {
		t.Fatalf("three capable machines should spread copies, got %d", auto.Chosen.Replicas)
	}

	single, err := h.PlanFor("llama3.1-8b", "Q4_K_M", "efficiency", 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if single.Chosen.Replicas != 1 {
		t.Fatalf("single-replica request produced %d copies", single.Chosen.Replicas)
	}
	if len(single.Chosen.ReplicaNodes) != 1 {
		t.Fatalf("single-replica request listed %d hosts", len(single.Chosen.ReplicaNodes))
	}
}
