// Package planner implements the five-tier cost model. This is the part of
// Lanhive that decides *how a model exists* on the cluster: as a full
// replica on one node, as a CPU/SSD-offloaded instance, or as a cross-node
// split. The decision is made once per deployment, not per request — requests
// are then routed between whatever replicas the plan produced.
package planner

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/seramys/lanhive/server/internal/model"
)

// Efficiency constants, calibrated against published llama.cpp / exo / vLLM
// numbers rather than invented. See docs/COST-MODEL.md.
const (
	// Decode reads every active weight once per token. Effective bandwidth is
	// a fraction of peak because of kernel overhead and batch-1 inefficiency.
	effBW = 0.62

	// CPU-side offloaded layers stream weights from system RAM.
	cpuBW = 42.0 // GB/s, DDR4-3200 dual channel class

	// SSD streaming (mmap / expert prefetch). Consumer NVMe, random reads.
	ssdBW = 2.6 // GB/s effective

	// Per remote-layer RPC overhead in llama.cpp-style pipeline offload:
	// two round trips plus message serialisation.
	rpcSerialisationMs = 0.16

	// A cross-node split that cannot reach this many tok/s is not offered: it
	// adds per-token network round trips, so if it is slow there is no reason
	// to choose it over local offload.
	minSplitTokPS = 1.5

	// Pure CPU inference on a machine with no GPU is slower still, but there is
	// no alternative on that machine — and it does work. The old code applied
	// the split floor here too, which made an 8B model "undeployable" on a
	// 12 GB-free laptop that would happily run it at ~1 tok/s.
	minCPUTokPS = 0.3

	// Overhead of the engine's own scheduler, tokenisation, sampling.
	engineOverheadMs = 2.2

	// Prefill cost: prompt processing is compute-bound, not bandwidth-bound,
	// so it is modelled as a fraction of the decode rate on the same hardware.
	// llama.cpp's PP on a modern GPU runs roughly 40-80x faster than decode
	// for the same model; 50x is the middle of published numbers.
	prefillSpeedup = 50.0

	// Batch scaling: decode with N concurrent sequences reads the weights once
	// and applies them to N activations, so throughput rises sub-linearly. On a
	// GPU the extra sequences mostly reuse idle compute (cheap); on a CPU the
	// ALUs are already the bottleneck, so each extra sequence costs more.
	batchCostGPU = 0.20
	batchCostCPU = 0.60

	// KV quantisation (q8_0 KV cache) halves the per-token KV read and the
	// reserved VRAM. Off by default because it needs an engine flag.
	kvQuantFactor = 0.5
)

// EstimateSingle predicts decode tok/s for a model fully resident on one node.
// If it does not fit, the caller should use EstimateOffload / EstimateSSD.
func EstimateSingle(spec model.ModelSpec, quant string, n model.Node) float64 {
	return EstimateSingleCtx(spec, quant, n, spec.ContextLen)
}

// EstimateSingleCtx is EstimateSingle for the context length the engine is
// actually launched with. Decode reads the KV cache once per token, so the
// context directly changes the predicted rate.
func EstimateSingleCtx(spec model.ModelSpec, quant string, n model.Node, ctx int) float64 {
	bw := n.GPUAggregateBW()
	if bw <= 0 {
		return 0
	}
	bytesPerToken := spec.ActiveParamsB() * 1e9 * spec.BytesPerWeight(quant)
	kv := spec.KVCacheGBAt(ctx) * 0.25 // average context fill assumption
	seconds := (bytesPerToken/(bw*1e9*effBW) + kv/(bw*effBW) + engineOverheadMs/1000.0)
	if seconds <= 0 {
		return 0
	}
	return 1 / seconds
}

// kvReserveGB is the VRAM that must be reserved for a full-context sequence.
// Fit decisions reserve the whole context (the worst case); speed estimates
// use a 25% average fill on top.
func kvReserveGB(spec model.ModelSpec, ctx int) float64 {
	if ctx <= 0 {
		ctx = 8192
	}
	return spec.KVCacheGBAt(ctx)
}

// nodeFitsSingle reports whether the model fits on one node at the given
// context. The reserve factors mirror the ones used by the tier code below.
func nodeFitsSingle(spec model.ModelSpec, quant string, n model.Node, ctx int) bool {
	need := spec.FileGB(quant) + kvReserveGB(spec, ctx)
	if n.HasGPU() {
		free := float64(n.VRAMFreeMB()) / 1024
		return need <= free*0.92
	}
	ramFree := float64(n.RAMTotalMB-n.RAMUsedMB) / 1024
	return need <= ramFree*0.8
}

// EstimateOffload predicts tok/s when `gpuLayers` of `layers` sit on the GPU
// and the rest stream from system RAM. This is llama.cpp's -ngl mode and it
// frequently beats a cross-node split on gigabit.
func EstimateOffload(spec model.ModelSpec, quant string, n model.Node, gpuLayers int) float64 {
	if gpuLayers <= 0 || spec.Layers == 0 {
		return 0
	}
	gpuFrac := float64(gpuLayers) / float64(spec.Layers)
	cpuFrac := 1 - gpuFrac
	bytesPerToken := spec.ActiveParamsB() * 1e9 * spec.BytesPerWeight(quant)
	gpuSec := bytesPerToken * gpuFrac / (n.GPUAggregateBW() * 1e9 * effBW)
	cpuSec := bytesPerToken * cpuFrac / (cpuBWFor(n) * 1e9 * effBW * 0.5)
	return 1 / (gpuSec + cpuSec + engineOverheadMs/1000.0)
}

// EstimateSSD predicts tok/s for SSD-streamed weights (MoE expert prefetch or
// mmap of a model larger than RAM). Only sensible for sparse models.
func EstimateSSD(spec model.ModelSpec, quant string, n model.Node) float64 {
	bw := n.SSDGBps
	if bw <= 0 {
		bw = 2.6
	}
	bytesPerToken := spec.ActiveParamsB() * 1e9 * spec.BytesPerWeight(quant)
	// Even with perfect prefetch the effective rate is a fraction of raw SSD.
	sec := bytesPerToken/(bw*1e9*0.55) + engineOverheadMs/1000.0
	if sec <= 0 {
		return 0
	}
	return 1 / sec
}

// cpuBWFor returns the system-memory bandwidth the planner should assume for
// a node. The agent measures it at startup; 42 GB/s (DDR4-3200 dual channel)
// remains the fallback for an unmeasured node. Without this, a DDR5 machine
// and a DDR4 one were predicted identically.
func cpuBWFor(n model.Node) float64 {
	if n.MemBWGBps > 0 {
		return n.MemBWGBps
	}
	return cpuBW
}

// EstimateCPUOnly predicts tok/s for a model resident entirely in system RAM
// and executed on the CPU. Memory bandwidth bounds it, and consumer DDR runs
// at roughly a quarter of what a datacenter CPU achieves.
func EstimateCPUOnly(spec model.ModelSpec, quant string) float64 {
	return EstimateCPUOnlyNode(spec, quant, model.Node{})
}

// EstimateCPUOnlyNode is EstimateCPUOnly with the node's measured memory
// bandwidth when it has one.
func EstimateCPUOnlyNode(spec model.ModelSpec, quant string, n model.Node) float64 {
	bytesPerToken := spec.ActiveParamsB() * 1e9 * spec.BytesPerWeight(quant)
	sec := bytesPerToken/(cpuBWFor(n)*1e9*effBW*0.45) + engineOverheadMs/1000.0
	if sec <= 0 {
		return 0
	}
	return 1 / sec
}

// EstimateSplit predicts tok/s for a pipeline split across `stages`.
// Each token visits every stage in order, so the stage times add up; every
// boundary between stages adds RTT plus serialisation on top.
func EstimateSplit(spec model.ModelSpec, quant string, stages []stage) float64 {
	if len(stages) < 2 {
		return 0
	}
	bytesPerToken := spec.ActiveParamsB() * 1e9 * spec.BytesPerWeight(quant)

	var totalSec float64
	var commSec float64
	for i, st := range stages {
		frac := float64(st.layers) / float64(spec.Layers)
		stageSec := bytesPerToken * frac / (st.bw * 1e9 * effBW)
		if st.onCPU {
			stageSec = bytesPerToken * frac / (st.cpuBW * 1e9 * effBW * 0.5)
		}
		totalSec += stageSec
		if i > 0 {
			// Two round trips per layer boundary + one serialisation per hop.
			comm := float64(st.layers)*2*st.rttMs/1000.0 + rpcSerialisationMs*float64(st.layers)/1000.0
			commSec += comm
		}
	}
	totalSec += commSec + engineOverheadMs/1000.0
	if totalSec <= 0 {
		return 0
	}
	return 1 / totalSec
}

// PrefillSeconds estimates prompt-processing time for `promptTokens` at the
// decode rate `decodeTokPS`. Prefill is compute-bound, so it scales with the
// same hardware but is far faster per token than decode. Long prompts are
// dominated by this term, which the planner used to ignore entirely.
func PrefillSeconds(promptTokens int, decodeTokPS float64) float64 {
	if promptTokens <= 0 || decodeTokPS <= 0 {
		return 0
	}
	return float64(promptTokens) / (decodeTokPS * prefillSpeedup)
}

// BatchTokPS scales a single-sequence decode rate to `batch` concurrent
// sequences. Weights are read once per step and applied to every sequence, so
// the gain is real but sub-linear.
func BatchTokPS(singleTokPS float64, batch int, onCPU bool) float64 {
	if batch <= 1 || singleTokPS <= 0 {
		return singleTokPS
	}
	marginal := batchCostGPU
	if onCPU {
		marginal = batchCostCPU
	}
	// Total work for batch sequences relative to one sequence.
	work := 1 + float64(batch-1)*marginal
	return singleTokPS * float64(batch) / work
}

// TimeToFirstTokenMs estimates TTFT: prompt processing plus one decode step.
func TimeToFirstTokenMs(promptTokens int, decodeTokPS float64) float64 {
	if decodeTokPS <= 0 {
		return 0
	}
	return PrefillSeconds(promptTokens, decodeTokPS)*1000 + 1000/decodeTokPS + engineOverheadMs
}

type stage struct {
	nodeID string
	layers int
	bw     float64
	rttMs  float64
	onCPU  bool
	cpuBW  float64
}

// ---------------------------------------------------------------------------
// The five tiers
// ---------------------------------------------------------------------------

// PlanInput is everything the planner needs. Nodes should already be filtered
// to usable ones by the caller, but the planner re-checks.
type PlanInput struct {
	Spec  model.ModelSpec
	Quant string
	Nodes []model.Node
	Mode  string // efficiency | local
	// ContextLen is the context window the engine will be launched with. KV
	// reservation uses this value, not the model's advertised maximum.
	ContextLen int
	// AllowSlowLink lets a split below 2.5GbE be offered. Without it the
	// option is still shown (so the comparison is honest) but marked
	// non-viable, which is the default because such a split is usually slower
	// than local CPU offload.
	AllowSlowLink bool
	// Parallel is the number of engine slots a deployment is launched with.
	// It drives the batch-throughput estimate; 0 means 1.
	Parallel int
	// SingleReplica asks for exactly one copy of the model, even when several
	// machines could each host one. "One machine" and "one copy" are different
	// requests: the default spreads copies for throughput.
	SingleReplica bool
}

// Plan produces a ranked set of options and picks one.
func Plan(in PlanInput) model.Plan {
	quant := in.Quant
	if quant == "" {
		quant = in.Spec.DefaultQuant
	}
	ctx := in.ContextLen
	if ctx <= 0 {
		ctx = 8192
	}
	plan := model.Plan{
		ModelID:   in.Spec.ID,
		ModelName: in.Spec.Name,
		Mode:      in.Mode,
		FileGB:    round(in.Spec.FileGB(quant), 1),
		KVCacheGB: round(kvReserveGB(in.Spec, ctx), 2),
		CreatedAt: time.Now(),
	}

	usable := make([]model.Node, 0, len(in.Nodes))
	for _, n := range in.Nodes {
		if !n.Usable() {
			continue
		}
		// A manual node with no address cannot be reached at all. An agent that
		// reports Engine "none" is a different case: that is the desktop app's
		// own node, which is served by the coordinator's own engine registry.
		// Skipping it made a single-machine desktop cluster unable to deploy
		// anything, and the planner said "does not fit" while the machine had
		// plenty of memory.
		if n.EngineAddr == "" && n.Manual {
			continue
		}
		usable = append(usable, n)
	}
	sort.Slice(usable, func(i, j int) bool {
		return usable[i].VRAMFreeMB() > usable[j].VRAMFreeMB()
	})

	var opts []model.PlanOption
	opts = append(opts, tier1Quants(in.Spec, quant, usable, in.Mode, ctx))
	opts = append(opts, tier2Single(in.Spec, quant, usable, in.Mode, ctx, in.SingleReplica))
	opts = append(opts, tier3Offload(in.Spec, quant, usable, in.Mode, ctx))
	opts = append(opts, tier4SSD(in.Spec, quant, usable, in.Mode, ctx))
	opts = append(opts, tier5Split(in.Spec, quant, usable, in.Mode, in.AllowSlowLink, ctx))

	// Annotate every viable option with the two numbers a user actually feels:
	// time to first token for a typical 512-token prompt, and the throughput
	// once the deployment's parallel slots are full.
	for i := range opts {
		if !opts[i].Viable || opts[i].TokPS <= 0 {
			continue
		}
		onCPU := opts[i].Kind == "offload" || opts[i].Kind == "ssd"
		opts[i].TTFTMs = round(TimeToFirstTokenMs(typicalPromptTokens, opts[i].TokPS), 0)
		opts[i].BatchTokPS = round(BatchTokPS(opts[i].TokPS, in.Parallel, onCPU), 1)
	}
	plan.PrefillMS = round(PrefillSeconds(typicalPromptTokens, 20)*1000, 0)
	plan.Options = opts
	plan.Chosen = choose(opts, in.Mode)
	plan.Steps = stepsFor(in.Spec, plan)
	return plan
}

// typicalPromptTokens is the prompt length the TTFT figure is quoted for.
const typicalPromptTokens = 512

// tier1Quants: if a smaller quant is the only way to fit a single node, offer
// it. When the user's requested quant already fits, downgrading quality purely
// for speed is not a "tier" the planner should silently choose.
func tier1Quants(spec model.ModelSpec, quant string, nodes []model.Node, mode string, ctx int) model.PlanOption {
	opt := model.PlanOption{
		Tier: 1, Kind: "quant", Label: "降量化以适配单机",
		Quant: quant, Viable: false,
	}
	if len(nodes) == 0 {
		opt.Reason = "没有可用的共享节点"
		return opt
	}
	for _, n := range nodes {
		if nodeFitsSingle(spec, quant, n, ctx) {
			opt.Reason = "请求的量化已可单机全量，无需降级"
			return opt
		}
	}
	best := 0.0
	bestQuant := quant
	bestNode := ""
	for _, q := range spec.Quants {
		if q.BytesPerWeight >= spec.BytesPerWeight(quant) {
			continue // only smaller quants
		}
		for _, n := range nodes {
			if !nodeFitsSingle(spec, q.Name, n, ctx) {
				continue
			}
			tps := EstimateSingleCtx(spec, q.Name, n, ctx)
			if tps > best {
				best = tps
				bestQuant = q.Name
				bestNode = n.ID
			}
		}
	}
	if best > 0 {
		opt.Viable = true
		opt.Quant = bestQuant
		opt.Nodes = []string{bestNode}
		opt.TokPS = round(best, 1)
		opt.Replicas = 1
		opt.Label = fmt.Sprintf("降量化 → %s 单机全量", bestQuant)
		opt.Note = fmt.Sprintf("%s 体积更小，质量略降但可全量驻留单卡", bestQuant)
		opt.Reason = "无损于架构，最简单也最快"
	} else {
		opt.Reason = "所有更小的量化仍装不进任何单机"
	}
	return opt
}

func tier2Single(spec model.ModelSpec, quant string, nodes []model.Node, mode string, ctx int, singleReplica bool) model.PlanOption {
	opt := model.PlanOption{
		Tier: 2, Kind: "single", Label: "单机全量副本",
		Quant: quant, Viable: false,
	}
	fileGB := spec.FileGB(quant)
	kvGB := kvReserveGB(spec, ctx)
	type fit struct {
		n        model.Node
		tps      float64
		hasModel bool
	}
	var fits []fit
	cpuOnly := 0
	for _, n := range nodes {
		if n.HasGPU() {
			free := float64(n.VRAMFreeMB()) / 1024
			// Reserve 8% for activations and CUDA context.
			if fileGB+kvGB <= free*0.92 {
				fits = append(fits, fit{n, EstimateSingleCtx(spec, quant, n, ctx), nodeHasModel(n, spec)})
			}
			continue
		}
		// A node with no discrete GPU can still hold the whole model in RAM and
		// run it on the CPU — slow, but real and often the only option in a
		// friend cluster made of ordinary PCs.
		ramFree := float64(n.RAMTotalMB-n.RAMUsedMB) / 1024
		if fileGB+kvGB <= ramFree*0.8 {
			tps := EstimateCPUOnlyNode(spec, quant, n)
			if tps >= minCPUTokPS {
				fits = append(fits, fit{n, tps, nodeHasModel(n, spec)})
				cpuOnly++
			}
		}
	}
	if len(fits) == 0 {
		opt.Reason = fmt.Sprintf("%.1f GB 权重 + %.1f GB KV 超过所有单机的可用显存/内存", fileGB, kvGB)
		return opt
	}
	// Local/privacy mode means a single machine serving the whole model: no
	// cross-machine replicas, no split. Pick the fastest single node only.
	if mode == "local" && len(fits) > 1 {
		best := fits[0]
		for _, f := range fits[1:] {
			if f.tps > best.tps {
				best = f
			}
		}
		fits = []fit{best}
		cpuOnly = 0
		if !best.n.HasGPU() {
			cpuOnly = 1
		}
	}
	// Throughput decides, but a node that already has the model file gets a
	// small edge: avoiding a multi-GB pull is worth a few percent of speed.
	score := func(f fit) float64 {
		if f.hasModel {
			return f.tps * 1.05
		}
		return f.tps
	}
	sort.Slice(fits, func(i, j int) bool { return score(fits[i]) > score(fits[j]) })
	// One copy on request: keep only the fastest machine. The rest are still
	// reported as capable, but they do not receive a copy.
	if singleReplica && len(fits) > 1 {
		fits = fits[:1]
	}
	best := fits[0]
	ids := make([]string, 0, len(fits))
	for _, f := range fits {
		ids = append(ids, f.n.ID)
	}
	opt.Viable = true
	opt.Nodes = ids
	opt.ReplicaNodes = ids
	opt.Replicas = len(fits)
	if singleReplica {
		opt.ReplicaLimit = 1
	}
	opt.GPULayers = spec.Layers
	opt.TokPS = round(best.tps, 1)
	opt.Label = fmt.Sprintf("单机全量 · %s", best.n.Name)
	if len(fits) > 1 {
		opt.Label = fmt.Sprintf("单机全量 · %d 个副本", len(fits))
		opt.Note = fmt.Sprintf("%d 台设备均能装下，网关可轮询分摊并发", len(fits))
	} else if !best.n.HasGPU() {
		opt.Note = fmt.Sprintf("整份模型驻留 %s 内存，纯 CPU 推理", best.n.Name)
		opt.Label = fmt.Sprintf("单机全量 · CPU · %s", best.n.Name)
	} else {
		opt.Note = fmt.Sprintf("全部 %d 层驻留 %s 显存", spec.Layers, best.n.Name)
	}
	if best.hasModel {
		opt.Note += " · 该机已有模型文件"
	}
	opt.Reason = "零跨机通信，单请求延迟最低"
	if cpuOnly == len(fits) {
		opt.Reason = "纯 CPU 全量驻留：无 GPU 节点也能跑，速度受内存带宽限制"
	}
	return opt
}

func tier3Offload(spec model.ModelSpec, quant string, nodes []model.Node, mode string, ctx int) model.PlanOption {
	opt := model.PlanOption{
		Tier: 3, Kind: "offload", Label: "单机 GPU+CPU 卸载",
		Quant: quant, Viable: false,
	}
	fileGB := spec.FileGB(quant)
	best := 0.0
	bestNode := ""
	bestLayers := 0
	for _, n := range nodes {
		if !n.HasGPU() {
			continue
		}
		// How many layers fit in free VRAM, leaving room for KV.
		perLayer := spec.ParamsB * 1e9 * spec.BytesPerWeight(quant) / float64(max(1, spec.Layers))
		kvPerLayer := kvReserveGB(spec, ctx) / float64(max(1, spec.Layers))
		freeBytes := float64(n.VRAMFreeMB()) * 1024 * 1024 * 0.9
		fitLayers := int(freeBytes / (perLayer + kvPerLayer))
		if fitLayers <= 0 {
			continue
		}
		if fitLayers >= spec.Layers {
			// A "fully offloaded" deployment is just a single replica; that
			// belongs to tier 2, not here.
			continue
		}
		// RAM must hold the remainder.
		remainGB := fileGB * float64(spec.Layers-fitLayers) / float64(spec.Layers)
		if remainGB > float64(n.RAMTotalMB-n.RAMUsedMB)/1024*0.8 {
			continue
		}
		tps := EstimateOffload(spec, quant, n, fitLayers)
		if tps > best {
			best, bestNode, bestLayers = tps, n.ID, fitLayers
		}
	}
	if best <= 0 {
		opt.Reason = "没有节点能同时容纳 GPU 层与 CPU 层"
		return opt
	}
	opt.Viable = true
	opt.Nodes = []string{bestNode}
	opt.TokPS = round(best, 1)
	opt.Replicas = 1
	opt.GPULayers = bestLayers
	opt.Label = fmt.Sprintf("GPU+CPU 卸载 · %d/%d 层", bestLayers, spec.Layers)
	opt.Note = fmt.Sprintf("%d 层上卡，%d 层走系统内存", bestLayers, spec.Layers-bestLayers)
	opt.Reason = "千兆网络下通常优于跨机切分"
	return opt
}

func tier4SSD(spec model.ModelSpec, quant string, nodes []model.Node, mode string, ctx int) model.PlanOption {
	opt := model.PlanOption{
		Tier: 4, Kind: "ssd", Label: "单机 SSD 流式卸载",
		Quant: quant, Viable: false,
	}
	if spec.Arch != "moe" {
		opt.Reason = "仅对 MoE 模型有效：每 token 只读取激活的专家"
		return opt
	}
	fileGB := spec.FileGB(quant)
	best := 0.0
	bestNode := ""
	for _, n := range nodes {
		if fileGB > n.DiskFreeGB*0.9 {
			continue
		}
		tps := EstimateSSD(spec, quant, n)
		if tps > best {
			best, bestNode = tps, n.ID
		}
	}
	if best <= 0 {
		opt.Reason = "没有节点有足够 SSD 空间"
		return opt
	}
	// SSD streaming below ~2 tok/s is not a usable product experience; say so
	// rather than offering it.
	if best < 2.0 {
		opt.Reason = fmt.Sprintf("预计仅 %.1f tok/s，低于可用阈值 2 tok/s（需要更快的 SSD 或更小的量化）", best)
		opt.TokPS = round(best, 1)
		return opt
	}
	opt.Viable = true
	opt.Nodes = []string{bestNode}
	opt.TokPS = round(best, 1)
	opt.Replicas = 1
	opt.Label = fmt.Sprintf("SSD 流式 · %.0f%% 参数常驻", 100*(1-spec.ActiveParamsB()/spec.ParamsB))
	opt.Note = fmt.Sprintf("每 token 只读 %.1fB 激活专家，权重留在 SSD", spec.ActiveParamsB())
	opt.Reason = "模型大于内存时唯一单机可行路径，速度很慢"
	return opt
}

func tier5Split(spec model.ModelSpec, quant string, nodes []model.Node, mode string, allowSlowLink bool, ctx int) model.PlanOption {
	opt := model.PlanOption{
		Tier: 5, Kind: "split", Label: "跨机切分", Quant: quant,
	}
	if mode == "local" {
		opt.Reason = "本地隐私模式禁止跨机"
		return opt
	}
	fileGB := spec.FileGB(quant)
	kvGB := kvReserveGB(spec, ctx)
	// Greedy: sort by free VRAM, accumulate until the model fits.
	type cand struct {
		n   model.Node
		cap float64
	}
	var cands []cand
	for _, n := range nodes {
		if n.HasGPU() && n.VRAMFreeMB() > 0 {
			cands = append(cands, cand{n, float64(n.VRAMFreeMB()) / 1024 * 0.9})
			continue
		}
		// CPU-only nodes can host stages too, at memory-bandwidth speed.
		ramFree := float64(n.RAMTotalMB-n.RAMUsedMB) / 1024
		if ramFree > 2 {
			cands = append(cands, cand{n, ramFree * 0.7})
		}
	}
	if len(cands) < 2 {
		opt.Reason = "可用节点不足 2 台"
		return opt
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].cap > cands[j].cap })
	var picked []cand
	total := 0.0
	for _, c := range cands {
		picked = append(picked, c)
		total += c.cap
		// A split needs at least two stages to be a split at all, so keep
		// accumulating until the model fits AND at least two nodes carry it.
		if len(picked) >= 2 && total >= fileGB+kvGB {
			break
		}
	}
	if total < fileGB+kvGB {
		opt.Reason = fmt.Sprintf("全部节点显存合计 %.1f GB 仍装不下 %.1f GB", total, fileGB+kvGB)
		return opt
	}

	// Distribute layers proportionally to capacity.
	stages := make([]stage, 0, len(picked))
	assigned := 0
	for i, c := range picked {
		layers := int(math.Round(float64(spec.Layers) * c.cap / total))
		if i == len(picked)-1 {
			layers = spec.Layers - assigned
		}
		if layers < 0 {
			layers = 0
		}
		assigned += layers
		stages = append(stages, stage{
			nodeID: c.n.ID,
			layers: layers,
			bw:     c.n.GPUAggregateBW(),
			rttMs:  c.n.LinkRTTms,
			onCPU:  c.n.GPUAggregateBW() == 0,
		})
	}
	// Drop zero-layer stages (a node too small to matter).
	filtered := stages[:0]
	for _, s := range stages {
		if s.layers > 0 {
			filtered = append(filtered, s)
		}
	}
	if len(filtered) < 2 {
		opt.Reason = "切分后有效节点不足 2 台"
		return opt
	}

	tps := EstimateSplit(spec, quant, filtered)
	// The split is only as fast as its slowest link. Take the minimum across
	// the nodes that actually carry a stage, and treat an unmeasured link as
	// gigabit rather than as "infinitely fast" the way the old 100000 sentinel
	// did.
	minLink := 0
	for _, s := range filtered {
		mbps := linkMbpsFor(s.nodeID, nodes)
		if mbps <= 0 {
			mbps = 1000
		}
		if minLink == 0 || mbps < minLink {
			minLink = mbps
		}
	}
	split := map[string]int{}
	ids := make([]string, 0, len(filtered))
	execStages := make([]model.Stage, 0, len(filtered))
	for i, st := range filtered {
		split[st.nodeID] = st.layers
		ids = append(ids, st.nodeID)
		// Each stage's rpc-server listens on 50052+i. The address uses the
		// node's reported LAN host so the plan is executable as written.
		execStages = append(execStages, model.Stage{
			NodeID:  st.nodeID,
			Layers:  st.layers,
			RPCAddr: fmt.Sprintf("%s:%d", rpcHost(st.nodeID, nodes), 50052+i),
		})
	}
	opt.Nodes = ids
	opt.LayerSplit = split
	opt.Stages = execStages
	opt.TokPS = round(tps, 1)
	opt.Replicas = 1
	opt.Viable = tps >= minSplitTokPS
	opt.Label = fmt.Sprintf("跨机切分 · %d 台", len(filtered))
	opt.Note = fmt.Sprintf("最慢链路 %d Mbps · 每 token 跨机 %d 次", minLink, len(filtered)-1)
	if minLink < 2500 {
		if !allowSlowLink {
			opt.Viable = false
			opt.Reason = fmt.Sprintf("千兆/2.5G 链路下预计仅 %.1f tok/s，通常不如 CPU 卸载；可在设置中启用「允许慢链路切分」", tps)
			opt.Label = "跨机切分（慢链路，未启用）"
		} else {
			opt.Reason = fmt.Sprintf("千兆/2.5G 链路下预计仅 %.1f tok/s，已按设置允许", tps)
			opt.Label = "跨机切分（慢链路，已允许）"
		}
	} else {
		opt.Reason = "万兆以上链路，跨机通信开销可接受"
	}
	return opt
}

// choose picks the winner. Ordering is by measured tok/s among viable options,
// with a hard rule: in local mode cross-node is already excluded by tier5.
func choose(opts []model.PlanOption, mode string) model.PlanOption {
	best := model.PlanOption{}
	found := false
	for _, o := range opts {
		if !o.Viable {
			continue
		}
		if !found || o.TokPS > best.TokPS {
			best = o
			found = true
		}
	}
	if !found {
		// Nothing fits. Surface the most informative failure.
		best = model.PlanOption{
			Tier: 0, Kind: "none", Label: "无法部署",
			Viable: false, TokPS: 0,
			Reason: "所有五级方案均不可行：请增加节点、降低量化或换更小模型",
		}
	}
	return best
}

// stepsFor renders the plan as the four trace steps the UI shows.
func stepsFor(spec model.ModelSpec, plan model.Plan) []model.PlanStep {
	c := plan.Chosen
	steps := []model.PlanStep{
		{
			Title:  "1. 静态模型体检",
			Detail: fmt.Sprintf("%s-%s · %.1f GB · %d 层", spec.Name, c.Quant, plan.FileGB, spec.Layers),
			Status: "done",
		},
	}
	if c.Viable {
		steps = append(steps, model.PlanStep{
			Title:  "2. 五级成本模型排序",
			Detail: fmt.Sprintf("第 %d 级「%s」(%.1f tok/s) 胜出", c.Tier, c.Label, c.TokPS),
			Status: "done",
		})
	} else {
		steps = append(steps, model.PlanStep{
			Title: "2. 五级成本模型排序", Detail: c.Reason, Status: "warn",
		})
	}
	steps = append(steps,
		model.PlanStep{
			Title:  "3. 部署形态确认",
			Detail: c.Reason,
			Status: "active",
		},
		model.PlanStep{
			Title:  "4. 网关就绪 · 可接受请求",
			Detail: fmt.Sprintf("%d 个副本 · 预计 %.1f tok/s", max(1, c.Replicas), c.TokPS),
			Status: "pending",
		},
	)
	return steps
}

func round(v float64, p int) float64 {
	m := math.Pow(10, float64(p))
	return math.Round(v*m) / m
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// Explain renders a human-readable comparison table, used by the CLI and the
// plan detail panel.
func Explain(plan model.Plan) string {
	var b strings.Builder
	fmt.Fprintf(&b, "模型 %s  量化 %s  权重 %.1f GB  KV %.2f GB\n",
		plan.ModelName, plan.Chosen.Quant, plan.FileGB, plan.KVCacheGB)
	for _, o := range plan.Options {
		mark := "  "
		if o.Tier == plan.Chosen.Tier && o.Viable {
			mark = "→ "
		}
		state := "不可行"
		if o.Viable {
			state = fmt.Sprintf("%.1f tok/s", o.TokPS)
		}
		fmt.Fprintf(&b, "%sL%d %-28s %-14s %s\n", mark, o.Tier, o.Label, state, o.Reason)
	}
	return b.String()
}

// nodeHasModel reports whether a node already has a model file matching the
// spec, using the same separator-insensitive comparison the RPC resolver uses.
func nodeHasModel(n model.Node, spec model.ModelSpec) bool {
	id := normalizeID(spec.ID)
	if id == "" {
		return false
	}
	for _, f := range n.ModelFiles {
		if strings.Contains(normalizeID(f), id) {
			return true
		}
	}
	return false
}

func normalizeID(s string) string {
	s = strings.ToLower(s)
	return strings.NewReplacer("-", "", ".", "", "_", "", " ", "").Replace(s)
}

// linkMbpsFor returns the measured link speed reported for a node, or 0 when
// the node is unknown. Callers must decide how to treat an unmeasured link.
func linkMbpsFor(nodeID string, nodes []model.Node) int {
	for _, n := range nodes {
		if n.ID == nodeID {
			return n.LinkMbps
		}
	}
	return 0
}

// rpcHost resolves the host a stage's rpc-server is reachable at. In a real
// cluster the agent reports its LAN address; here the node's Host field is the
// authoritative source, falling back to loopback for the coordinator's own box.
func rpcHost(nodeID string, nodes []model.Node) string {
	for _, n := range nodes {
		if n.ID == nodeID {
			if n.Host != "" {
				return n.Host
			}
			return "127.0.0.1"
		}
	}
	return "127.0.0.1"
}

// ---------------------------------------------------------------------------
// Manual nodes (no agent)
// ---------------------------------------------------------------------------

// manualAssumedVRAMMB is the VRAM assumed for a node added by address without
// an agent. Such a node reports no hardware (Ollama does not expose it over
// HTTP), so without a figure the planner could not place anything on it at all
// and the "just point at your Ollama" path could only ever show a connected
// machine, never serve from it. 8 GB is the smallest common discrete-GPU size;
// it lets a 7B/8B Q4 fit while refusing to pretend a large model fits.
const manualAssumedVRAMMB = 8192

// manualAssumedBWGBps is the bandwidth assumed for such a node: a mid-range
// consumer card. It only affects the speed estimate, not whether it fits.
const manualAssumedBWGBps = 400.0

// ApplyManualDefaults fills in hardware the planner needs for a node that was
// added by address. It only touches nodes marked Manual, and only fields that
// are empty, so a manual node that later gains real numbers keeps them.
func ApplyManualDefaults(n model.Node) model.Node {
	if !n.Manual {
		return n
	}
	if len(n.GPUs) == 0 && n.VRAMTotalMB() == 0 {
		n.GPUs = []model.GPU{{
			Index:       0,
			Name:        "未知 GPU（手动节点估算）",
			VRAMTotalMB: manualAssumedVRAMMB,
			MemBWGBps:   manualAssumedBWGBps,
		}}
	}
	if n.RAMTotalMB == 0 {
		// A machine running Ollama has at least enough RAM to load a model.
		n.RAMTotalMB = 16384
	}
	if n.CPUCores == 0 {
		n.CPUCores = 4
	}
	return n
}

// ApplyManualDefaultsAll maps over a node list.
func ApplyManualDefaultsAll(nodes []model.Node) []model.Node {
	out := make([]model.Node, len(nodes))
	for i, n := range nodes {
		out[i] = ApplyManualDefaults(n)
	}
	return out
}
