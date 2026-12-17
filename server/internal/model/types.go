// Package model holds the core domain types shared by the planner, store,
// gateway and agent. Everything here is plain data so it can be serialised
// straight to the UI.
package model

import "time"

// ---------------------------------------------------------------------------
// Node
// ---------------------------------------------------------------------------

type GPU struct {
	Index       int     `json:"index"`
	Name        string  `json:"name"`
	VRAMTotalMB int     `json:"vramTotalMB"`
	VRAMUsedMB  int     `json:"vramUsedMB"`
	MemBWGBps   float64 `json:"memBwGBps"`
	ComputeCap  string  `json:"computeCap,omitempty"`
}

func (g GPU) FreeMB() int { return g.VRAMTotalMB - g.VRAMUsedMB }

type NodeStatus string

const (
	NodeOnline  NodeStatus = "online"
	NodeSleep   NodeStatus = "sleeping"
	NodeOffline NodeStatus = "offline"
)

type Node struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	OS   string `json:"os"`
	Arch string `json:"arch"`
	Host string `json:"host"`
	// MAC is the primary adapter's hardware address, used for Wake-on-LAN.
	MAC          string     `json:"mac,omitempty"`
	Status       NodeStatus `json:"status"`
	Sharing      bool       `json:"sharing"`
	AgentVersion string     `json:"agentVersion"`
	CPU          string     `json:"cpu"`
	CPUCores     int        `json:"cpuCores"`
	RAMTotalMB   int        `json:"ramTotalMB"`
	RAMUsedMB    int        `json:"ramUsedMB"`
	GPUs         []GPU      `json:"gpus"`
	DiskFreeGB   float64    `json:"diskFreeGB"`
	SSDGBps      float64    `json:"ssdBps"`
	// MemBWGBps is the measured system-memory bandwidth, which bounds CPU
	// inference. 0 means the agent did not measure it and the planner falls
	// back to a DDR4-class constant.
	MemBWGBps float64 `json:"memBwGBps,omitempty"`

	// Link describes the path from this node to the coordinator. The planner
	// uses it to decide whether a cross-node split can ever beat local
	// offload (see planner.go).
	LinkMbps  int     `json:"linkMbps"`
	LinkRTTms float64 `json:"linkRttMs"`

	Tags       []string `json:"tags"`
	ModelFiles []string `json:"modelFiles"`
	Engine     string   `json:"engine"`
	EngineAddr string   `json:"engineAddr"`
	// RPCPort is the port this node's rpc-server listens on when it takes part
	// in a cross-node split.
	RPCPort   int       `json:"rpcPort,omitempty"`
	UptimeSec int       `json:"uptimeSec"`
	LastSeen  time.Time `json:"lastSeen"`
	TokPS     float64   `json:"tokps"`
	Load      float64   `json:"load"`

	// Deployments lists the deployment IDs currently hosted here.
	Deployments []string `json:"deployments"`

	// Demo marks a seeded node that has no agent heartbeating for it, so the
	// staleness sweep must leave it alone.
	Demo bool `json:"demo,omitempty"`

	// Manual marks a node the operator added by address without installing an
	// agent (an existing Ollama on another machine). It has no heartbeat, so
	// the coordinator probes its engine directly to decide online/offline, and
	// the staleness sweep leaves it alone.
	Manual bool `json:"manual,omitempty"`

	// Capabilities lists what the agent can do on request ("load" means it
	// can start llama-server for a GGUF on this machine).
	Capabilities []string `json:"capabilities,omitempty"`
	// EngineLoads maps a deployment id to the address the agent loaded for it,
	// or to "error: ..." when a remote load failed.
	EngineLoads map[string]string `json:"engineLoads,omitempty"`
	// RPCRunning reports whether this agent currently supervises an rpc-server.
	RPCRunning bool `json:"rpcRunning,omitempty"`
	// Secret is the per-node credential issued at registration. It never goes
	// to the UI; the agent sends it back on every heartbeat so a joining token
	// alone cannot impersonate an existing node.
	Secret string `json:"-"`
}

// Command is an instruction the coordinator hands to a node agent in the
// response to its heartbeat. It is how a deployment actually starts a model
// on a remote machine without opening any new port on that machine.
type Command struct {
	ID     string `json:"id"`
	Action string `json:"action"` // load | unload | rpc-start | rpc-stop
	Model  string `json:"model,omitempty"`
	GGUF   string `json:"gguf,omitempty"`
	NGL    int    `json:"ngl,omitempty"`
	Ctx    int    `json:"ctx,omitempty"`
	// Parallel is the number of llama-server slots (-np). 0 means engine default.
	Parallel int `json:"parallel,omitempty"`
	// Port is used by rpc-start / rpc-stop.
	Port int `json:"port,omitempty"`
	// URL is where the node can download GGUF from when it does not have the
	// file. The coordinator sends the URL, not the bytes.
	URL string `json:"url,omitempty"`
	// SHA256 optionally verifies the downloaded file.
	SHA256 string `json:"sha256,omitempty"`
}

func (n Node) VRAMTotalMB() int {
	t := 0
	for _, g := range n.GPUs {
		t += g.VRAMTotalMB
	}
	return t
}

func (n Node) VRAMFreeMB() int {
	t := 0
	for _, g := range n.GPUs {
		t += g.FreeMB()
	}
	return t
}

func (n Node) HasGPU() bool { return len(n.GPUs) > 0 }

func (n Node) Usable() bool { return n.Status == NodeOnline && n.Sharing }

// GPUPeakBW returns the memory bandwidth of the fastest GPU on the node.
func (n Node) GPUPeakBW() float64 {
	best := 0.0
	for _, g := range n.GPUs {
		if g.MemBWGBps > best {
			best = g.MemBWGBps
		}
	}
	return best
}

// GPUAggregateBW is the bandwidth of every GPU on the node combined. A model
// whose layers are spread over all local GPUs (llama.cpp -ngl across devices,
// or tensor parallelism) streams each layer on the device that owns it, so the
// per-token time is bounded by the sum of the individual bandwidths, not by
// the fastest single card. Using the peak alone under-estimated a 4-GPU node
// by roughly 4x and could push a model that fits locally into a split.
func (n Node) GPUAggregateBW() float64 {
	var total float64
	for _, g := range n.GPUs {
		if g.MemBWGBps > 0 {
			total += g.MemBWGBps
		}
	}
	return total
}

// ---------------------------------------------------------------------------
// Model
// ---------------------------------------------------------------------------

type Quant struct {
	Name           string  `json:"name"`
	BytesPerWeight float64 `json:"bytesPerWeight"`
}

// ModelSpec is the static "health check" record: everything the planner can
// know about a model without loading it.
type ModelSpec struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	Family       string  `json:"family"`
	ParamsB      float64 `json:"paramsB"`
	Layers       int     `json:"layers"`
	HiddenDim    int     `json:"hiddenDim"`
	Heads        int     `json:"heads"`
	KVHeads      int     `json:"kvHeads"`
	HeadDim      int     `json:"headDim"`
	ContextLen   int     `json:"contextLen"`
	Arch         string  `json:"arch"` // dense | moe
	Experts      int     `json:"experts"`
	ActiveExp    int     `json:"activeExperts"`
	ActiveB      float64 `json:"activeB,omitempty"` // params touched per token, if known
	DefaultQuant string  `json:"defaultQuant"`
	// OllamaTag is the engine-side name (e.g. "qwen2.5:32b"). Empty means the
	// catalog id is used as-is.
	OllamaTag   string  `json:"ollamaTag,omitempty"`
	Quants      []Quant `json:"quants"`
	Downloads   int     `json:"downloads"`
	License     string  `json:"license"`
	Description string  `json:"description"`
}

// FileGB estimates the on-disk weight size for a quant.
func (m ModelSpec) FileGB(q string) float64 {
	bpw := m.BytesPerWeight(q)
	// ~5% overhead for metadata / embeddings alignment.
	return m.ParamsB * 1e9 * bpw / (1024 * 1024 * 1024) * 1.05
}

func (m ModelSpec) BytesPerWeight(q string) float64 {
	for _, x := range m.Quants {
		if x.Name == q {
			return x.BytesPerWeight
		}
	}
	return 0.5
}

// KVCacheGB is the KV cache size for one sequence at the model's advertised
// full context. 2 (K and V) * layers * kvHeads * headDim * 2 bytes (fp16).
func (m ModelSpec) KVCacheGB() float64 {
	return m.KVCacheGBAt(m.ContextLen)
}

// KVCacheGBAt is the KV cache size for one sequence at an explicit context
// length. Planning must use the context the engine is actually launched with
// (-c), not the model's advertised maximum: reserving 131k of KV for every
// deployment made models that fit look like they did not.
func (m ModelSpec) KVCacheGBAt(ctx int) float64 {
	if m.Layers == 0 || m.KVHeads == 0 || m.HeadDim == 0 || ctx <= 0 {
		return 0
	}
	bytes := float64(2 * m.Layers * m.KVHeads * m.HeadDim * 2)
	bytes *= float64(ctx)
	return bytes / (1024 * 1024 * 1024)
}

// ActiveParamsB is the number of parameters touched per token. For MoE this
// is far smaller than the total, which is exactly why SSD streaming works.
func (m ModelSpec) ActiveParamsB() float64 {
	if m.ActiveB > 0 {
		return m.ActiveB
	}
	if m.Arch == "moe" && m.Experts > 0 && m.ActiveExp > 0 {
		ratio := float64(m.ActiveExp) / float64(m.Experts)
		// Attention + shared layers stay dense; only the FFN is sparse.
		return m.ParamsB * (0.25 + 0.75*ratio)
	}
	return m.ParamsB
}

// ---------------------------------------------------------------------------
// Planning
// ---------------------------------------------------------------------------

type PlanStep struct {
	Title  string `json:"title"`
	Detail string `json:"detail"`
	Status string `json:"status"` // done | active | pending | warn
}

type PlanOption struct {
	Tier  int    `json:"tier"`
	Kind  string `json:"kind"` // quant | single | offload | ssd | split-fast | split-slow
	Label string `json:"label"`
	// Nodes are the hosts this option uses. For a split they are the stages in
	// order; for a replicated deployment they are every replica host, and
	// ReplicaNodes says which host serves which replica.
	Nodes        []string       `json:"nodes"`
	ReplicaNodes []string       `json:"replicaNodes,omitempty"`
	LayerSplit   map[string]int `json:"layerSplit,omitempty"`
	// Stages is the ordered pipeline for a split option, ready to execute.
	Stages   []Stage `json:"stages,omitempty"`
	TokPS    float64 `json:"tokps"`
	Viable   bool    `json:"viable"`
	Note     string  `json:"note"`
	Reason   string  `json:"reason"`
	Quant    string  `json:"quant"`
	Replicas int     `json:"replicas"`
	// GPULayers is how many layers should go on the GPU (-ngl) for offload
	// and single-node deployments.
	GPULayers int `json:"gpuLayers,omitempty"`
	// ReplicaLimit caps how many replicas this option uses (0 = no cap). It is
	// set when the operator explicitly asks for a single copy, which is a
	// different thing from "one machine serves it": with several capable
	// machines the planner otherwise spreads copies for throughput.
	ReplicaLimit int `json:"replicaLimit,omitempty"`
	// TTFTMs is the predicted time to first token for a typical prompt.
	TTFTMs float64 `json:"ttftMs,omitempty"`
	// BatchTokPS is the predicted aggregate throughput with the deployment's
	// parallel slots filled, which is what a shared cluster actually serves.
	BatchTokPS float64 `json:"batchTokps,omitempty"`
}

type Plan struct {
	ModelID   string       `json:"modelId"`
	ModelName string       `json:"modelName"`
	Mode      string       `json:"mode"`
	Chosen    PlanOption   `json:"chosen"`
	Options   []PlanOption `json:"options"`
	Steps     []PlanStep   `json:"steps"`
	FileGB    float64      `json:"fileGB"`
	KVCacheGB float64      `json:"kvCacheGB"`
	// PrefillMS is the predicted prompt-processing time for a 512-token prompt.
	PrefillMS float64   `json:"prefillMs"`
	CreatedAt time.Time `json:"createdAt"`
}

// ---------------------------------------------------------------------------
// Deployment
// ---------------------------------------------------------------------------

type DeployStatus string

const (
	DeployPlanning DeployStatus = "planning"
	DeployLoading  DeployStatus = "loading"
	DeployReady    DeployStatus = "ready"
	DeployDegraded DeployStatus = "degraded"
	DeployFailed   DeployStatus = "failed"
)

type Deployment struct {
	ID        string   `json:"id"`
	ModelID   string   `json:"modelId"`
	ModelName string   `json:"modelName"`
	Quant     string   `json:"quant"`
	Tier      int      `json:"tier"`
	Kind      string   `json:"kind"`
	Mode      string   `json:"mode"`
	Nodes     []string `json:"nodes"`
	// ReplicaNodes holds the serving host for each replica when the deployment
	// is replicated rather than split. Empty for single-instance deployments.
	ReplicaNodes []string `json:"replicaNodes,omitempty"`
	// ReplicaAddrs maps each replica host to the engine address that serves
	// its copy. Without it a "3 replicas" deployment could only ever reach one
	// engine, so request routing could not actually spread load.
	ReplicaAddrs map[string]string `json:"replicaAddrs,omitempty"`
	LayerSplit   map[string]int    `json:"layerSplit,omitempty"`
	Status       DeployStatus      `json:"status"`
	Engine       string            `json:"engine"`
	// EngineAddr is where this deployment's serving process listens, e.g.
	// http://127.0.0.1:8080 for a llama.cpp server or an Ollama base URL.
	EngineAddr string `json:"engineAddr,omitempty"`
	// EngineModel is the engine-side name of the model (an Ollama tag, or the
	// GGUF path for llama.cpp).
	EngineModel string `json:"engineModel,omitempty"`
	// Stages is the ordered pipeline for a split deployment. Each stage is a
	// node plus the layers it owns and its rpc-server address. For a
	// replicated deployment Stages is empty and ReplicaNodes is used.
	Stages []Stage `json:"stages,omitempty"`
	// LocalEnginePID is the PID of the local serving process this deployment
	// started, so teardown can stop it.
	LocalEnginePID int     `json:"localEnginePid,omitempty"`
	TokPS          float64 `json:"tokps"`
	// PlanTokPS is the planner's original estimate. Calibration compares
	// measured throughput against this, not against the live EMA, otherwise
	// the ratio converges to 1 and the correction silently disappears.
	PlanTokPS float64    `json:"planTokPs,omitempty"`
	Reason    string     `json:"reason"`
	Steps     []PlanStep `json:"steps"`
	Replicas  int        `json:"replicas"`
	CreatedAt time.Time  `json:"createdAt"`
	ReadyAt   time.Time  `json:"readyAt,omitempty"`
	// NGL is the layer count handed to the engine at load time.
	NGL int `json:"ngl,omitempty"`
	// Ctx is the context length the engine was launched with; 0 means the
	// engine default. The planner uses the same value for KV reservation.
	Ctx int `json:"ctx,omitempty"`
	// Parallel is the number of engine slots configured for this deployment.
	Parallel int `json:"parallel,omitempty"`
	// LoadedByAgent is true when a node agent started the engine process for
	// this deployment, so undeploy knows to unload it there.
	LoadedByAgent bool `json:"loadedByAgent,omitempty"`
	// LastUsedAt drives idle unloading (IdleUnloadMin). Zero means never used
	// since it became ready.
	LastUsedAt time.Time `json:"lastUsedAt,omitempty"`
	Requests   int64     `json:"requests"`
	Tokens     int64     `json:"tokens"`
	KVHitRate  float64   `json:"kvHitRate"`
	// Restored marks a deployment read back from disk at startup; it is not
	// serialized and lets the coordinator honour AutoDeploy.
	Restored bool `json:"-"`
}

// ---------------------------------------------------------------------------
// Jobs
// ---------------------------------------------------------------------------

type JobStatus string

const (
	JobQueued    JobStatus = "queued"
	JobRunning   JobStatus = "running"
	JobDone      JobStatus = "done"
	JobFailed    JobStatus = "failed"
	JobCancelled JobStatus = "cancelled"
)

type Job struct {
	ID           string    `json:"id"`
	ModelID      string    `json:"modelId"`
	Prompt       string    `json:"prompt"`
	MaxTokens    int       `json:"maxTokens"`
	Priority     int       `json:"priority"`
	Status       JobStatus `json:"status"`
	NodeID       string    `json:"nodeId,omitempty"`
	DeploymentID string    `json:"deploymentId,omitempty"`
	QueuePos     int       `json:"queuePos"`
	ETAsec       int       `json:"etaSec"`
	Tokens       int       `json:"tokens"`
	Attempts     int       `json:"attempts,omitempty"`
	Result       string    `json:"result,omitempty"`
	Error        string    `json:"error,omitempty"`
	CreatedAt    time.Time `json:"createdAt"`
	StartedAt    time.Time `json:"startedAt,omitempty"`
	FinishedAt   time.Time `json:"finishedAt,omitempty"`
	// NotBefore holds a retry backoff: a queued job is not dispatched before
	// this time. Zero means "ready now".
	NotBefore time.Time `json:"notBefore,omitempty"`
	// Deadline, when set, fails a job that has been running past it.
	Deadline time.Time `json:"deadline,omitempty"`
}

// ---------------------------------------------------------------------------
// Traces & telemetry
// ---------------------------------------------------------------------------

type Trace struct {
	ID         string    `json:"id"`
	Kind       string    `json:"kind"` // plan | route | job | node | deploy
	Title      string    `json:"title"`
	Detail     string    `json:"detail"`
	Status     string    `json:"status"` // done | active | warn | error
	At         time.Time `json:"at"`
	DurationMs int       `json:"durationMs"`
}

type Stats struct {
	SharedVRAMGB   float64 `json:"sharedVramGB"`
	NodesOnline    int     `json:"nodesOnline"`
	NodesTotal     int     `json:"nodesTotal"`
	PeakTokPS      float64 `json:"peakTokps"`
	KVHitRate      float64 `json:"kvHitRate"`
	TotalTokPS     float64 `json:"totalTokps"`
	QueueLen       int     `json:"queueLen"`
	RouteLatencyMs float64 `json:"routeLatencyMs"`
	FullReplicaPct int     `json:"fullReplicaPct"`
	SplitPct       int     `json:"splitPct"`
	SSDPct         int     `json:"ssdPct"`
	RequestsToday  int64   `json:"requestsToday"`
	TokensToday    int64   `json:"tokensToday"`
}

type Snapshot struct {
	Nodes       []Node       `json:"nodes"`
	Deployments []Deployment `json:"deployments"`
	Jobs        []Job        `json:"jobs"`
	Traces      []Trace      `json:"traces"`
	Stats       Stats        `json:"stats"`
	Wave        []float64    `json:"wave"`
	Ts          int64        `json:"ts"`
}

// ---------------------------------------------------------------------------
// Settings
// ---------------------------------------------------------------------------

type Settings struct {
	Mode string `json:"mode"` // efficiency | local
	// AutoDeploy restores last session's deployments on restart. When false
	// they are dropped and must be deployed again.
	AutoDeploy bool   `json:"autoDeploy"`
	Engine     string `json:"engine"`
	MaxQueue   int    `json:"maxQueue"`
	// IdleUnloadMin unloads a deployment after this many minutes without a
	// request. 0 disables idle unloading.
	IdleUnloadMin int `json:"idleUnloadMin"`
	// AllowSlowLink lets the planner offer a cross-node split on links slower
	// than 2.5GbE, where it is usually slower than local CPU offload.
	AllowSlowLink bool   `json:"allowSlowLink"`
	AuthToken     string `json:"authToken"`
	// EnrollToken is the code a new device must present to join the cluster.
	// Rotating it invalidates pending joins without disturbing existing nodes.
	EnrollToken string `json:"enrollToken"`
	// Listen is the address the coordinator binds to. 0.0.0.0 makes it
	// reachable from the LAN; 127.0.0.1 keeps it local to this machine.
	Listen string `json:"listen"`
	// ContextLen is the context window engines are launched with. The planner
	// reserves KV for exactly this length.
	ContextLen int `json:"contextLen"`
	// Parallel is the number of concurrent slots per engine instance
	// (llama-server -np). 1 matches the engine default; >1 lets one replica
	// serve concurrent requests instead of queueing them.
	Parallel int `json:"parallel"`
}

func DefaultSettings() Settings {
	return Settings{
		Mode:          "efficiency",
		Engine:        "auto",
		AutoDeploy:    true,
		MaxQueue:      64,
		IdleUnloadMin: 30,
		AllowSlowLink: false,
		Listen:        "0.0.0.0",
		ContextLen:    8192,
		Parallel:      2,
	}
}

// Stage is one hop of a cross-node pipeline split.
type Stage struct {
	NodeID string `json:"nodeId"`
	Layers int    `json:"layers"`
	// RPCAddr is the llama.cpp rpc-server endpoint for this stage, e.g.
	// 192.168.1.21:50052.
	RPCAddr string `json:"rpcAddr,omitempty"`
}

// EngineBase returns the base URL the HTTP adapters should call. For a split,
// the local llama-server that drives the remote rpc-servers is the entry point.
func (d Deployment) EngineBase() string {
	if d.EngineAddr != "" {
		return d.EngineAddr
	}
	if len(d.Nodes) == 0 {
		return ""
	}
	// Fall back to the first node's engine address is not meaningful without
	// the coordinator knowing it; callers should set EngineAddr explicitly.
	return ""
}

// EngineModel returns the model identifier to send to the engine.
func (d Deployment) EngineModelName() string {
	if d.EngineModel != "" {
		return d.EngineModel
	}
	return d.ModelID
}
