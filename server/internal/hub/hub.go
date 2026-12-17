// Package hub is the orchestrator: it owns the deployment lifecycle, the
// request router and the batch job queue. It is the only place that ties the
// planner, the store and the engine adapters together.
package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/seramys/lanhive/server/internal/catalog"
	"github.com/seramys/lanhive/server/internal/engine"
	"github.com/seramys/lanhive/server/internal/model"
	"github.com/seramys/lanhive/server/internal/obs"
	"github.com/seramys/lanhive/server/internal/planner"
	"github.com/seramys/lanhive/server/internal/store"
)

type Hub struct {
	Store *store.Store
	Eng   *engine.Registry
	// RPC drives real cross-node splits. Nil in demo/CPU-only installs.
	RPC *engine.RPCManager
	// Calibrator refines the cost model from measured throughput.
	Cal *Calibrator
	// Metrics, when set, records gateway request/token counters for /metrics.
	Metrics *obs.Metrics
	// ProbeManual, when set, refreshes the online state of nodes that were
	// added by address without an agent. The API layer owns the HTTP probes.
	ProbeManual func(ctx context.Context)

	mu       sync.Mutex
	inflight map[string]int // replica key -> in-flight requests
	work     map[string]int // replica key -> in-flight tokens (max_tokens sum)
	sessions map[string]session
	// Per-replica health. A key is depID|nodeID; a deployment may have several
	// replicas, so taking one replica out must not take the whole model out.
	failures map[string]int
	down     map[string]bool
	// served counts requests per replica so ties break round-robin instead of
	// always landing on the first replica in map order.
	served  map[string]int64
	started time.Time
}

type session struct {
	key string
	at  time.Time
}

func New(st *store.Store, eng *engine.Registry) *Hub {
	return &Hub{
		Store:    st,
		Eng:      eng,
		inflight: map[string]int{},
		work:     map[string]int{},
		sessions: map[string]session{},
		failures: map[string]int{},
		down:     map[string]bool{},
		served:   map[string]int64{},
		started:  time.Now(),
	}
}

// replicaTarget is one place a request can actually be served: a deployment
// plus the host and engine address of one of its copies.
type replicaTarget struct {
	dep    model.Deployment
	nodeID string
	addr   string
	key    string
}

// rewriteLoopback replaces a loopback host in an engine address with the
// node's LAN address. An agent on another machine that reports
// "http://127.0.0.1:11434" means "my own loopback", but the coordinator dials
// that string from its own machine, where it points at the coordinator itself.
// This is the last line of defence for older agents and for engines that bind
// to loopback only.
func rewriteLoopback(addr, nodeHost string) string {
	if addr == "" || nodeHost == "" {
		return addr
	}
	u, err := url.Parse(addr)
	if err != nil || u.Host == "" {
		return addr
	}
	host := u.Hostname()
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return addr
	}
	port := u.Port()
	if port == "" {
		return addr
	}
	u.Host = net.JoinHostPort(nodeHost, port)
	return u.String()
}

// engineAddrFor returns a node's engine address with loopback rewritten to the
// address other machines can reach.
func (h *Hub) engineAddrFor(nodeID string) string {
	n, ok := h.Store.Node(nodeID)
	if !ok {
		return ""
	}
	return rewriteLoopback(n.EngineAddr, n.Host)
}

// replicaTargets expands a deployment into its serving copies. A replicated
// deployment has one target per replica host; everything else is a single
// target, which keeps the routing code uniform.
func (h *Hub) replicaTargets(d model.Deployment) []replicaTarget {
	nodes := d.ReplicaNodes
	if len(nodes) <= 1 {
		id := ""
		if len(d.Nodes) > 0 {
			id = d.Nodes[0]
		}
		return []replicaTarget{{dep: d, nodeID: id, addr: d.EngineAddr, key: d.ID + "|" + id}}
	}
	out := make([]replicaTarget, 0, len(nodes))
	for _, nid := range nodes {
		addr := d.ReplicaAddrs[nid]
		if addr == "" {
			addr = d.EngineAddr
		}
		if n, ok := h.Store.Node(nid); ok {
			addr = rewriteLoopback(addr, n.Host)
		}
		copy := d
		copy.EngineAddr = addr
		// Adopt a replica's own engine only when the coordinator has a real
		// backend. Demo nodes advertise fake engine addresses, and using them
		// would send demo traffic to a nonexistent Ollama.
		if !h.Eng.IsDemo() {
			if n, ok := h.Store.Node(nid); ok && n.Engine != "" {
				copy.Engine = n.Engine
			}
		}
		out = append(out, replicaTarget{dep: copy, nodeID: nid, addr: addr, key: d.ID + "|" + nid})
	}
	return out
}

// targetLive reports whether a target can serve right now: its host is online
// and the replica has not been taken out of rotation by the health loop.
func (h *Hub) targetLive(t replicaTarget) bool {
	h.mu.Lock()
	down := h.down[t.key]
	h.mu.Unlock()
	if down {
		return false
	}
	if t.nodeID == "" {
		return true
	}
	n, ok := h.Store.Node(t.nodeID)
	return ok && n.Status == model.NodeOnline
}

// ---------------------------------------------------------------------------
// Deployment lifecycle
// ---------------------------------------------------------------------------

// PlanFor builds a plan without deploying. Used by the UI's "plan preview".
// An empty mode means "use the cluster's saved setting"; an explicit mode lets
// a deploy or preview override it without mutating global settings.
// PlanFor builds a plan. `tier` pins the chosen option to a specific tier
// (0 = let the planner pick). Pinning exists because "best" is not the only
// thing an operator wants: they may deliberately choose a single machine, or
// deliberately spread across machines, and the planner should not override
// that.
func (h *Hub) PlanFor(modelID, quant, mode string, tier int, singleReplica bool) (model.Plan, error) {
	spec, ok := catalog.ByID(modelID)
	if !ok {
		return model.Plan{}, fmt.Errorf("未知模型 %q", modelID)
	}
	if mode == "" {
		mode = h.Store.Settings().Mode
	}
	if mode != "local" {
		mode = "efficiency"
	}
	settings := h.Store.Settings()
	// Manual nodes report no hardware over HTTP; fill in conservative defaults
	// so a machine added by address can actually host a model.
	nodes := planner.ApplyManualDefaultsAll(h.Store.Nodes())
	plan := planner.Plan(planner.PlanInput{
		Spec:          spec,
		Quant:         quant,
		Nodes:         nodes,
		Mode:          mode,
		ContextLen:    settings.ContextLen,
		AllowSlowLink: settings.AllowSlowLink,
		Parallel:      settings.Parallel,
		SingleReplica: singleReplica,
	})
	if h.Cal != nil {
		applyCalibration(&plan, h.Cal)
	}
	if tier > 0 {
		chooseTier(&plan, tier)
	}
	return plan, nil
}

// chooseTier pins the plan's chosen option to a tier, if that tier is viable.
// A non-viable tier is reported rather than silently ignored, so the UI can say
// why "single machine only" is not possible for this model.
func chooseTier(plan *model.Plan, tier int) {
	for _, o := range plan.Options {
		if o.Tier != tier {
			continue
		}
		if !o.Viable {
			plan.Chosen = o
			return
		}
		plan.Chosen = o
		return
	}
}

// applyCalibration rescales each viable option's predicted tok/s by what this
// cluster actually measured for that shape, then re-picks the winner. This is
// the loop that makes the cost model get better the longer the cluster runs.
func applyCalibration(plan *model.Plan, cal *Calibrator) {
	for i := range plan.Options {
		o := &plan.Options[i]
		if !o.Viable || o.TokPS <= 0 {
			continue
		}
		f := cal.Factor(o.Kind, o.Quant, o.Nodes)
		if f == 1 {
			continue
		}
		o.TokPS = round1(o.TokPS * f)
		if f >= 1.15 {
			o.Note = fmt.Sprintf("%s · 实测修正 ×%.2f", o.Note, f)
		} else if f <= 0.85 {
			o.Note = fmt.Sprintf("%s · 实测修正 ×%.2f", o.Note, f)
		}
	}
	// Re-pick the fastest viable option with the corrected numbers.
	best := -1
	for i := range plan.Options {
		o := plan.Options[i]
		if !o.Viable {
			continue
		}
		if best < 0 || o.TokPS > plan.Options[best].TokPS {
			best = i
		}
	}
	if best >= 0 {
		plan.Chosen = plan.Options[best]
	}
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

func round2(v float64) float64 { return math.Round(v*100) / 100 }

// Deploy plans and then brings a model online, streaming the lifecycle steps
// as traces. It returns the deployment id immediately; loading happens in the
// background so the UI can show progress.
func (h *Hub) Deploy(modelID, quant, mode string, tier int, singleReplica bool) (string, error) {
	// Deploying the same model twice would load two full copies and double the
	// VRAM footprint. Existing ready/loading deployments are idempotent: reuse
	// the live one instead of stacking another.
	for _, d := range h.Store.Deployments() {
		if d.ModelID == modelID && (d.Status == model.DeployReady || d.Status == model.DeployLoading) {
			return d.ID, nil
		}
	}
	plan, err := h.PlanFor(modelID, quant, mode, tier, singleReplica)
	if err != nil {
		return "", err
	}
	if !plan.Chosen.Viable {
		return "", fmt.Errorf("无法部署：%s", plan.Chosen.Reason)
	}
	ch := plan.Chosen
	settings := h.Store.Settings()
	spec, _ := catalog.ByID(modelID)
	dep := &model.Deployment{
		ID:           store.NewID("dep"),
		ModelID:      modelID,
		ModelName:    plan.ModelName,
		Quant:        ch.Quant,
		Tier:         ch.Tier,
		Kind:         ch.Kind,
		Mode:         plan.Mode,
		Nodes:        ch.Nodes,
		ReplicaNodes: ch.ReplicaNodes,
		LayerSplit:   ch.LayerSplit,
		Status:       model.DeployLoading,
		TokPS:        ch.TokPS,
		PlanTokPS:    ch.TokPS,
		Reason:       ch.Reason,
		Replicas:     ch.Replicas,
		Steps:        plan.Steps,
		Engine:       h.pickEngine(),
		Stages:       ch.Stages,
		CreatedAt:    time.Now(),
		NGL:          ch.GPULayers,
		Ctx:          settings.ContextLen,
		Parallel:     settings.Parallel,
		EngineModel:  spec.OllamaTag,
	}
	// A cross-node split is served by a local llama-server driving the remote
	// rpc-servers, so its adapter is the RPC manager rather than the plain
	// engine the cluster is configured with.
	// A single-node deployment is served by whichever node hosts it; take that
	// node's reported engine address so the gateway can reach a real engine.
	// Skipped when the coordinator itself is running in demo mode: a demo node
	// may advertise an engine that does not exist, and the demo adapter is
	// what should serve it.
	if ch.Kind != "split" && !h.Eng.IsDemo() && len(dep.Nodes) > 0 {
		if addr := h.engineAddrFor(dep.Nodes[0]); addr != "" {
			dep.EngineAddr = addr
			if n, ok := h.Store.Node(dep.Nodes[0]); ok && n.Engine != "" {
				dep.Engine = n.Engine
			}
		}
	}
	// A replicated deployment needs an address per copy; otherwise routing
	// across "replicas" would still hit one engine. Provisioning refines this
	// for engines that report their own address.
	if ch.Kind != "split" && len(dep.ReplicaNodes) > 1 {
		dep.ReplicaAddrs = map[string]string{}
		for _, nid := range dep.ReplicaNodes {
			if addr := h.engineAddrFor(nid); addr != "" {
				dep.ReplicaAddrs[nid] = addr
			}
		}
	}
	if ch.Kind == "split" && h.RPC != nil {
		dep.Engine = "rpc"
		h.Eng.Register("rpc", h.RPC)
		// The planner emits a default port scheme; replace each stage's
		// address with what the node actually reported, so the plan is
		// executable against the live cluster.
		for i := range dep.Stages {
			if n, ok := h.Store.Node(dep.Stages[i].NodeID); ok {
				port := n.RPCPort
				if port == 0 {
					port = 50052 + i
				}
				host := n.Host
				if host == "" {
					host = "127.0.0.1"
				}
				dep.Stages[i].RPCAddr = fmt.Sprintf("%s:%d", host, port)
				// Remote stages need their agent to start rpc-server on demand.
				// Previously the coordinator simply dialled the port and failed
				// after 30s unless the operator had pre-started it manually.
				if !isLocalNode(n) {
					h.Store.PushCommand(n.ID, model.Command{ID: dep.ID, Action: "rpc-start", Port: port})
				}
			}
		}
	}
	if mode != "" {
		dep.Mode = mode
	}
	h.Store.AddDeployment(dep)

	h.Store.AddTrace(model.Trace{
		Kind: "plan", Title: "静态体检完成",
		Detail: fmt.Sprintf("%s-%s · %.1f GB", dep.ModelName, dep.Quant, plan.FileGB),
		Status: "done",
	})
	h.Store.AddTrace(model.Trace{
		Kind: "plan", Title: fmt.Sprintf("五级排序 → L%d %s", ch.Tier, ch.Label),
		Detail: fmt.Sprintf("预计 %.1f tok/s · %s", ch.TokPS, ch.Reason),
		Status: "done",
	})

	go h.bringOnline(context.Background(), dep.ID, plan)
	return dep.ID, nil
}

func (h *Hub) pickEngine() string {
	eng := h.Store.Settings().Engine
	if eng == "" {
		return "demo"
	}
	return eng
}

// ApplyEngine makes an engine change take effect without a restart: new
// deployments pick up the setting, the registry fallback is swapped, and a
// real engine gets an RPC manager if it did not have one.
func (h *Hub) ApplyEngine(name string) {
	if name == "" {
		name = "demo"
	}
	h.Eng.SetDefault(name)
	if name != "demo" && h.RPC == nil {
		cfg := engine.DefaultRPCConfig()
		h.RPC = engine.NewRPCManager(cfg)
	}
	if name == "demo" {
		h.RPC = nil
	}
}

func (h *Hub) bringOnline(ctx context.Context, depID string, plan model.Plan) {
	ch := plan.Chosen
	// Model load time is proportional to weights, and much slower for SSD
	// streaming and cross-node splits (weights must reach every stage).
	fileGB := plan.FileGB
	var loadSec float64
	switch ch.Kind {
	case "single":
		loadSec = math.Max(1.5, fileGB/1.2) // ~1.2 GB/s from page cache/disk
	case "offload":
		loadSec = math.Max(2.0, fileGB/0.9)
	case "split":
		loadSec = math.Max(3.0, fileGB/0.55*float64(len(ch.Nodes)))
	case "ssd":
		loadSec = math.Max(1.0, fileGB/6.0) // mmap is lazy
	default:
		loadSec = 2
	}
	// In demo mode compress wall-clock so the UX is watchable.
	if h.Eng.IsDemo() {
		loadSec = math.Min(loadSec, 6)
	}

	step := func(title, detail string) {
		h.Store.UpdateDeployment(depID, func(d *model.Deployment) {
			d.Steps = append(d.Steps, model.PlanStep{Title: title, Detail: detail, Status: "active"})
		})
	}

	// A real engine can provision for real. When it can, the simulated
	// timeline below is skipped entirely and readiness is driven by the
	// engine actually coming up.
	if h.provision(ctx, depID, plan) {
		return
	}

	step("分配显存与层", nodeList(ch.Nodes))
	time.Sleep(time.Duration(loadSec*0.35*1000) * time.Millisecond)

	if len(ch.LayerSplit) > 0 {
		step("下发层切片", fmt.Sprintf("%d 台节点 · %d 层", len(ch.Nodes), totalLayers(ch.LayerSplit)))
	} else {
		step("加载权重", fmt.Sprintf("%.1f GB", fileGB))
	}
	time.Sleep(time.Duration(loadSec*0.45*1000) * time.Millisecond)

	step("预热 KV cache", "首 token 延迟优化")
	time.Sleep(time.Duration(loadSec*0.2*1000) * time.Millisecond)

	h.Store.UpdateDeployment(depID, func(d *model.Deployment) {
		d.Status = model.DeployReady
		d.ReadyAt = time.Now()
		// Starts at zero and rises only when session affinity actually hits.
		d.KVHitRate = 0
		for i := range d.Steps {
			if d.Steps[i].Status == "active" {
				d.Steps[i].Status = "done"
			}
		}
	})

	// Attach the deployment to its nodes. This must happen outside the
	// UpdateDeployment callback: the store's mutex is not reentrant, and
	// calling Node/UpsertNode from inside the locked callback deadlocks.
	if d, ok := h.Store.Deployment(depID); ok {
		for _, nid := range d.Nodes {
			if n, ok := h.Store.Node(nid); ok {
				n.Deployments = append(n.Deployments, depID)
				h.Store.UpsertNode(n)
			}
		}
	}

	h.Store.AddTrace(model.Trace{
		Kind: "deploy", Title: "部署就绪 · " + depName(depID, h.Store),
		Detail: fmt.Sprintf("%s · %.1f tok/s · 网关可路由", ch.Label, ch.TokPS),
		Status: "done",
	})
}

// provision asks the engine to bring the deployment up for real. It returns
// true when the engine took ownership of readiness (the caller must not run
// the simulated timeline). Failures are reported on the deployment itself.
func (h *Hub) provision(ctx context.Context, depID string, plan model.Plan) bool {
	dep, ok := h.Store.Deployment(depID)
	if !ok {
		return false
	}
	if dep.Engine == "" || dep.Engine == "demo" {
		return false
	}
	// A llama.cpp deployment on nodes whose agent can load models is started
	// remotely: the coordinator queues a load command and the agent runs
	// llama-server with the planned -ngl and reports back its address.
	if !h.Eng.IsDemo() && dep.Engine == "llamacpp" {
		if targets, ok := h.remoteLoadTargets(dep); ok {
			h.markStep(depID, "下发远程装载指令", fmt.Sprintf("%d 个副本 · -ngl %d · -c %d · -np %d", len(targets), dep.NGL, dep.Ctx, dep.Parallel))
			h.Store.UpdateDeployment(depID, func(d *model.Deployment) { d.Engine = "agent" })
			go h.waitRemoteLoads(ctx, depID, targets, plan)
			return true
		}
	}
	adapter := h.Eng.For(dep)
	if _, ok := adapter.(engine.Lifecycle); !ok {
		return false
	}

	// A manual node has no agent, so nothing here can pull or warm a model on
	// it. The engine is already running and already has whatever it has; the
	// deployment is simply pointed at it. Attempting a pull would either fail
	// (no permission to install on someone else's machine) or silently mutate
	// a machine the operator did not hand over.
	if h.allTargetsManual(dep) {
		h.markStep(depID, "使用远端已有模型", "手动节点：不拉取、不预热，直接使用该机器上已有的模型")
		h.finishOnline(depID, plan)
		return true
	}

	h.markStep(depID, "调用引擎装载", dep.Engine)
	go func() {
		targets := h.replicaTargets(dep)
		addrs := map[string]string{}
		okCount := 0
		var firstErr error
		for _, t := range targets {
			copy := t.dep
			// For a replicated deployment, provision each copy against its own
			// node's engine, not the deployment-wide default address.
			if len(dep.ReplicaNodes) > 1 {
				if t.addr == "" {
					if firstErr == nil {
						firstErr = fmt.Errorf("节点 %s 未上报引擎地址", t.nodeID)
					}
					h.noteReplicaFailure(t.key, depID)
					continue
				}
				copy.EngineAddr = t.addr
			}
			item, ok := h.Eng.For(copy).(engine.Lifecycle)
			if !ok {
				continue
			}
			if err := item.Provision(ctx, copy); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				h.noteReplicaFailure(t.key, depID)
				continue
			}
			okCount++
			if t.nodeID != "" {
				addrs[t.nodeID] = t.addr
			}
		}
		if okCount == 0 {
			msg := "没有副本装载成功"
			if firstErr != nil {
				msg = firstErr.Error()
			}
			h.Store.UpdateDeployment(depID, func(d *model.Deployment) {
				d.Status = model.DeployFailed
				d.Reason = msg
				d.Steps = append(d.Steps, model.PlanStep{
					Title: "引擎装载失败", Detail: msg, Status: "warn",
				})
			})
			h.Store.AddTrace(model.Trace{
				Kind: "deploy", Title: "部署失败 · " + dep.ModelName,
				Detail: msg, Status: "error",
			})
			return
		}
		if len(addrs) > 0 {
			h.Store.UpdateDeployment(depID, func(d *model.Deployment) {
				if d.ReplicaAddrs == nil {
					d.ReplicaAddrs = map[string]string{}
				}
				for k, v := range addrs {
					d.ReplicaAddrs[k] = v
				}
				if d.EngineAddr == "" {
					for _, v := range addrs {
						d.EngineAddr = v
						break
					}
				}
			})
		}
		h.finishOnline(depID, plan)
		h.refreshDeploymentHealth(depID)
	}()
	return true
}

// remoteTarget is one node that will load a model via its agent.
type remoteTarget struct {
	nodeID string
	gguf   string
}

// remoteLoadTargets returns the replicas whose agent can load the model file
// already present on that node. It returns false when remote loading is not
// applicable, so the caller falls back to the configured engine path.
func (h *Hub) remoteLoadTargets(dep model.Deployment) ([]remoteTarget, bool) {
	var out []remoteTarget
	for _, t := range h.replicaTargets(dep) {
		if t.nodeID == "" {
			continue
		}
		n, ok := h.Store.Node(t.nodeID)
		if !ok || !hasCapability(n, "load") {
			continue
		}
		// A node without the file is still a target when the catalog knows a
		// repository for this model: the node downloads it itself. Without
		// this, every deployment required copying gigabytes by hand.
		gguf := matchGGUF(n.ModelFiles, dep.ModelID, dep.Quant)
		if gguf == "" && catalog.GGUFRepo(dep.ModelID) == "" {
			continue
		}
		out = append(out, remoteTarget{nodeID: t.nodeID, gguf: gguf})
	}
	if len(out) == 0 {
		return nil, false
	}
	// A replicated deployment is only remote-loaded when every replica can be.
	if len(dep.ReplicaNodes) > 1 && len(out) != len(dep.ReplicaNodes) {
		return nil, false
	}
	return out, true
}

// isLocalNode reports whether a node is the coordinator's own machine (the
// desktop's in-process agent tags itself "local"). Local stages are handled by
// RPCManager directly; only remote stages need an rpc-start command.
func isLocalNode(n model.Node) bool {
	for _, t := range n.Tags {
		if t == "local" {
			return true
		}
	}
	hosts, _ := netInterfaces()
	for _, h := range hosts {
		if n.Host == h {
			return true
		}
	}
	return false
}

// netInterfaces lists this machine's non-loopback IPv4 addresses.
func netInterfaces() ([]string, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, ifi := range ifaces {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifi.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if ipnet, ok := a.(*net.IPNet); ok && ipnet.IP.To4() != nil {
				out = append(out, ipnet.IP.String())
			}
		}
	}
	return out, nil
}

func hasCapability(n model.Node, cap string) bool {
	for _, c := range n.Capabilities {
		if c == cap {
			return true
		}
	}
	return false
}

// matchGGUF picks the file a node should load for a model+quant. It prefers a
// filename mentioning both, then just the model id.
func matchGGUF(files []string, modelID, quant string) string {
	want := normalizeID(modelID)
	q := strings.ToLower(quant)
	var fallback string
	for _, f := range files {
		nf := normalizeID(f)
		if !strings.Contains(nf, want) {
			continue
		}
		if q != "" && strings.Contains(strings.ToLower(f), strings.ToLower(q)) {
			return f
		}
		if fallback == "" {
			fallback = f
		}
	}
	return fallback
}

func normalizeID(s string) string {
	s = strings.ToLower(s)
	return strings.NewReplacer("-", "", ".", "", "_", "", " ", "").Replace(s)
}

// waitRemoteLoads queues load commands and waits for every agent to report
// the address of the process it started.
func (h *Hub) waitRemoteLoads(ctx context.Context, depID string, targets []remoteTarget, plan model.Plan) {
	dep, ok := h.Store.Deployment(depID)
	if !ok {
		return
	}
	ngl := dep.NGL
	if ngl <= 0 {
		ngl = 999
	}
	ctxLen := dep.Ctx
	if ctxLen <= 0 {
		ctxLen = 8192
	}
	// A node that does not already have the file downloads it itself: the
	// coordinator sends a URL, never the bytes, so a 40 GB model does not pass
	// through the control plane. The file name is resolved from the
	// repository's listing because repositories name files inconsistently.
	repo := catalog.GGUFRepo(dep.ModelID)
	needDownload := false
	for _, t := range targets {
		if t.gguf == "" {
			needDownload = true
		}
	}
	dlName, dlURL := "", ""
	if needDownload && repo != "" {
		dlCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		name, u, err := catalog.ResolveGGUF(dlCtx, repo, dep.Quant)
		cancel()
		if err == nil {
			dlName, dlURL = name, u
		} else {
			h.Store.AddTrace(model.Trace{
				Kind: "deploy", Title: "无法解析模型下载地址",
				Detail: fmt.Sprintf("%s：%v", dep.ModelID, err), Status: "warn",
			})
		}
	}
	for _, t := range targets {
		gguf, url := t.gguf, ""
		if gguf == "" {
			gguf, url = dlName, dlURL
		}
		h.Store.PushCommand(t.nodeID, model.Command{
			ID: depID, Action: "load", Model: dep.ModelID, GGUF: gguf, NGL: ngl,
			Ctx: ctxLen, Parallel: dep.Parallel, URL: url,
		})
	}
	pending := map[string]bool{}
	for _, t := range targets {
		pending[t.nodeID] = true
	}
	addrs := map[string]string{}
	failures := map[string]string{}
	deadline := time.Now().Add(5 * time.Minute)
	for len(pending) > 0 {
		if ctx.Err() != nil {
			failures["*"] = ctx.Err().Error()
			break
		}
		for nid := range pending {
			n, ok := h.Store.Node(nid)
			if !ok {
				continue
			}
			v := n.EngineLoads[depID]
			if v == "" || v == "loading" {
				continue
			}
			delete(pending, nid)
			if strings.HasPrefix(v, "error:") {
				failures[nid] = v
			} else {
				addrs[nid] = v
			}
		}
		if len(pending) == 0 {
			break
		}
		if time.Now().After(deadline) {
			for nid := range pending {
				failures[nid] = "等待 agent 装载超时（5 分钟）"
			}
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(300 * time.Millisecond):
		}
	}
	h.Store.UpdateDeployment(depID, func(d *model.Deployment) {
		if len(addrs) > 0 {
			if d.ReplicaAddrs == nil {
				d.ReplicaAddrs = map[string]string{}
			}
			for nid, a := range addrs {
				d.ReplicaAddrs[nid] = a
				if d.EngineAddr == "" {
					d.EngineAddr = a
				}
			}
			// Remember that these processes belong to node agents, so
			// undeploy sends them an unload instead of leaking the process.
			d.LoadedByAgent = true
		}
		if len(addrs) == 0 {
			msg := "远程装载失败"
			for nid, e := range failures {
				msg = fmt.Sprintf("节点 %s: %s", nid, e)
				break
			}
			d.Status = model.DeployFailed
			d.Reason = msg
			d.Steps = append(d.Steps, model.PlanStep{Title: "远程装载失败", Detail: msg, Status: "warn"})
		}
	})
	if len(addrs) == 0 {
		h.Store.AddTrace(model.Trace{
			Kind: "deploy", Title: "部署失败 · " + dep.ModelName,
			Detail: "agent 未能装载模型", Status: "error",
		})
		return
	}
	for nid := range failures {
		h.setReplicaDown(depID + "|" + nid)
	}
	h.finishOnline(depID, plan)
	h.refreshDeploymentHealth(depID)
}

// allTargetsManual reports whether every replica of a deployment lives on a
// manually added node (no agent).
func (h *Hub) allTargetsManual(dep model.Deployment) bool {
	targets := h.replicaTargets(dep)
	if len(targets) == 0 {
		return false
	}
	for _, t := range targets {
		n, ok := h.Store.Node(t.nodeID)
		if !ok || !n.Manual {
			return false
		}
	}
	return true
}

// markStep appends a step to a deployment's trace.
func (h *Hub) markStep(depID, title, detail string) {
	h.Store.UpdateDeployment(depID, func(d *model.Deployment) {
		d.Steps = append(d.Steps, model.PlanStep{Title: title, Detail: detail, Status: "active"})
	})
}

// Restore re-provisions a deployment read back from disk. Store.Load marks
// them degraded; this runs once at startup so engines are actually started
// again instead of the deployment sitting degraded forever.
func (h *Hub) Restore(ctx context.Context) {
	for _, d := range h.Store.Deployments() {
		if !d.Restored {
			continue
		}
		plan := model.Plan{
			ModelID:   d.ModelID,
			ModelName: d.ModelName,
			Chosen: model.PlanOption{
				Tier: d.Tier, Kind: d.Kind, Label: d.Reason, Nodes: d.Nodes,
				ReplicaNodes: d.ReplicaNodes, LayerSplit: d.LayerSplit, Stages: d.Stages,
				TokPS: d.TokPS, Quant: d.Quant, Replicas: d.Replicas, Viable: true,
			},
			FileGB: 0,
		}
		id := d.ID
		go func() {
			if !h.provision(ctx, id, plan) {
				// Nothing to re-provision (demo engine or a plain HTTP engine
				// that the operator runs themselves): let the health loop
				// promote it once the engine answers.
				return
			}
		}()
	}
}

// finishOnline flips a deployment to ready and attaches it to its nodes.
func (h *Hub) finishOnline(depID string, plan model.Plan) {
	ch := plan.Chosen
	h.Store.UpdateDeployment(depID, func(d *model.Deployment) {
		d.Status = model.DeployReady
		d.ReadyAt = time.Now()
		// Starts at zero and rises only when session affinity actually hits.
		d.KVHitRate = 0
		for i := range d.Steps {
			if d.Steps[i].Status == "active" {
				d.Steps[i].Status = "done"
			}
		}
	})
	if d, ok := h.Store.Deployment(depID); ok {
		for _, nid := range d.Nodes {
			if n, ok := h.Store.Node(nid); ok {
				n.Deployments = append(n.Deployments, depID)
				h.Store.UpsertNode(n)
			}
		}
		// A provisioned engine knows its own address; record it so the gateway
		// and the UI can show where the deployment is actually served.
		if addr := engineAddress(h.Eng, depID); addr != "" {
			h.Store.UpdateDeployment(depID, func(d *model.Deployment) { d.EngineAddr = addr })
		}
	}
	h.Store.AddTrace(model.Trace{
		Kind: "deploy", Title: "部署就绪 · " + depName(depID, h.Store),
		Detail: fmt.Sprintf("%s · %.1f tok/s · 网关可路由", ch.Label, ch.TokPS),
		Status: "done",
	})
}

func depName(id string, st *store.Store) string {
	if d, ok := st.Deployment(id); ok {
		return d.ModelName
	}
	return id
}

func nodeList(ids []string) string {
	return strings.Join(ids, " + ")
}

func totalLayers(m map[string]int) int {
	n := 0
	for _, v := range m {
		n += v
	}
	return n
}

// Undeploy removes a deployment and releases any engine resources it holds.
func (h *Hub) Undeploy(id string) {
	if d, ok := h.Store.Deployment(id); ok {
		// Models started by a node agent are stopped through that agent.
		if d.LoadedByAgent {
			for _, nid := range d.Nodes {
				h.Store.PushCommand(nid, model.Command{ID: id, Action: "unload"})
			}
		}
		// A manual node's engine belongs to whoever runs that machine. Undeploy
		// must not unload a model they may be using for something else, so the
		// deployment record is dropped and nothing is sent to the engine.
		if d.Kind != "split" && h.allTargetsManual(d) {
			h.mu.Lock()
			delete(h.failures, id)
			for key := range h.down {
				if strings.HasPrefix(key, id+"|") {
					delete(h.down, key)
				}
			}
			h.mu.Unlock()
			h.Store.RemoveDeployment(id)
			h.Store.AddTrace(model.Trace{
				Kind: "deploy", Title: "已下线 · " + d.ModelName,
				Detail: "手动节点：仅移除部署记录，未改动远端引擎", Status: "done",
			})
			return
		}
		// Let every adapter that allocated resources release them: the RPC
		// fleet, and Ollama's keep_alive=0 unload. Previously only RPC was
		// torn down, so an undeployed Ollama model kept holding VRAM.
		if d.Kind == "split" && h.RPC != nil {
			_ = h.RPC.Teardown(context.Background(), d)
			// Remote stages may have been started by their agents on request;
			// stop them so the port and the GPU are released.
			for _, st := range d.Stages {
				if n, ok := h.Store.Node(st.NodeID); ok && !isLocalNode(n) {
					h.Store.PushCommand(st.NodeID, model.Command{ID: id, Action: "rpc-stop"})
				}
			}
		} else if lc, ok := h.Eng.For(d).(engine.Lifecycle); ok {
			_ = lc.Teardown(context.Background(), d)
		}
		h.mu.Lock()
		delete(h.failures, id)
		for key := range h.down {
			if strings.HasPrefix(key, id+"|") {
				delete(h.down, key)
			}
		}
		h.mu.Unlock()
		h.Store.RemoveDeployment(id)
		h.Store.AddTrace(model.Trace{
			Kind: "deploy", Title: "已下线 · " + d.ModelName,
			Detail: fmt.Sprintf("%s 释放 %d 个节点", d.ModelName, len(d.Nodes)),
			Status: "done",
		})
	}
}

// ---------------------------------------------------------------------------
// Routing
// ---------------------------------------------------------------------------

type RouteDecision struct {
	Deployment model.Deployment
	// ReplicaNode is the host of the chosen replica (empty for single-host
	// deployments without a reported node).
	ReplicaNode string
	// TargetKey identifies the exact replica that was charged the work.
	TargetKey string
	Reason    string
	KVHit     bool
	LatencyMs float64
	// Work is the estimated token budget this request will occupy while in
	// flight. It is released along with the request so load is measured in
	// tokens, not request count: one 4k-token request should not look cheaper
	// than four 256-token ones.
	Work int
}

// Route picks a ready replica for a model. "Replica" means one copy, not one
// deployment: a deployment with three replica hosts contributes three targets,
// and the gateway can finally spread requests across them. Strategy: lowest
// in-flight token load normalised by the replica's measured throughput, then
// session affinity (KV prefix cache reuse), then throughput.
func (h *Hub) Route(modelID, sessionKey string, work int, exclude map[string]bool) (RouteDecision, error) {
	start := time.Now()
	if work <= 0 {
		work = 256
	}
	all := h.Store.ReadyDeploymentsFor(modelID)
	type weighted struct {
		t      replicaTarget
		weight float64
	}
	var cands []weighted
	for _, d := range all {
		for _, t := range h.replicaTargets(d) {
			if exclude[t.key] || !h.targetLive(t) {
				continue
			}
			w := t.dep.TokPS
			if w <= 0 {
				w = 1
			}
			cands = append(cands, weighted{t: t, weight: w})
		}
	}
	if len(cands) == 0 {
		if len(all) == 0 {
			return RouteDecision{}, fmt.Errorf("模型 %s 尚未就绪，请先部署", modelID)
		}
		return RouteDecision{}, fmt.Errorf("模型 %s 的副本均不可用（节点离线或引擎不健康）", modelID)
	}

	h.mu.Lock()
	// Session affinity: if this session already talked to a replica that is
	// still live, prefer it — the KV prefix cache is almost certainly warm.
	// It is per replica, because the cache lives on one engine, not the model.
	// Stickiness yields when the pinned replica is clearly busier than the
	// least-loaded one, so one chatty session cannot pile onto one copy.
	// Load is normalised by the replica's measured throughput: 10k in-flight
	// tokens on a 40 tok/s node is much lighter than 3k on a 5 tok/s node.
	ratio := func(c weighted) float64 { return float64(h.work[c.t.key]) / c.weight }
	if s, ok := h.sessions[sessionKey]; ok {
		minRatio := 0.0
		for i, c := range cands {
			r := ratio(c)
			if i == 0 || r < minRatio {
				minRatio = r
			}
		}
		for _, c := range cands {
			if c.t.key == s.key && ratio(c) <= minRatio+float64(work)/c.weight {
				h.inflight[c.t.key]++
				h.work[c.t.key] += work
				h.sessions[sessionKey] = session{key: c.t.key, at: time.Now()}
				h.mu.Unlock()
				lat := float64(time.Since(start).Microseconds()) / 1000
				h.recordRoute(c.t.dep.ID, true, lat)
				return h.decision(c.t, "Session 粘性 · KV 前缀复用", true, lat, work), nil
			}
		}
	}

	sort.Slice(cands, func(i, j int) bool {
		ri, rj := ratio(cands[i]), ratio(cands[j])
		if ri != rj {
			return ri < rj
		}
		qi, qj := h.inflight[cands[i].t.key], h.inflight[cands[j].t.key]
		if qi != qj {
			return qi < qj
		}
		if cands[i].t.dep.TokPS != cands[j].t.dep.TokPS {
			return cands[i].t.dep.TokPS > cands[j].t.dep.TokPS
		}
		// Fully tied: spread round-robin by total served count.
		return h.served[cands[i].t.key] < h.served[cands[j].t.key]
	})
	best := cands[0].t
	h.inflight[best.key]++
	h.work[best.key] += work
	h.served[best.key]++
	h.sessions[sessionKey] = session{key: best.key, at: time.Now()}
	h.mu.Unlock()
	h.recordRoute(best.dep.ID, false, 0)

	// Routing latency is the real time spent choosing a replica: an in-memory
	// index lookup, measured rather than guessed.
	lat := float64(time.Since(start).Microseconds()) / 1000
	h.Store.RecordRoute(lat)
	reason := fmt.Sprintf("负载最轻 · %s · %d tokens 在飞", replicaLabel(best), h.workCount(best.key))
	if best.dep.Kind == "split" {
		reason = "跨机流水线 · 已预热"
	}
	return h.decision(best, reason, false, lat, work), nil
}

func (h *Hub) decision(t replicaTarget, reason string, kvHit bool, lat float64, work int) RouteDecision {
	return RouteDecision{
		Deployment: t.dep, ReplicaNode: t.nodeID, TargetKey: t.key,
		Reason: reason, KVHit: kvHit, LatencyMs: lat, Work: work,
	}
}

func replicaLabel(t replicaTarget) string {
	if t.nodeID != "" {
		return t.nodeID
	}
	return "本机"
}

// recordRoute books a routed request against a deployment: the affinity hit,
// the routing latency and the deployment's last-used time (idle unloading).
func (h *Hub) recordRoute(depID string, hit bool, lat float64) {
	h.Store.RecordRouteHit(depID, hit)
	if lat > 0 {
		h.Store.RecordRoute(lat)
	}
	// Compute the rate before taking the deployment lock: the store mutex is
	// not reentrant, so reading it inside the callback would deadlock.
	rate := round2(h.Store.DeploymentKVHitRate(depID))
	h.Store.UpdateDeployment(depID, func(d *model.Deployment) {
		d.KVHitRate = rate
		d.LastUsedAt = time.Now()
	})
}

func (h *Hub) inflightCount(key string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.inflight[key]
}

func (h *Hub) workCount(key string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.work[key]
}

func (h *Hub) release(key string, work int) {
	h.mu.Lock()
	if h.inflight[key] > 0 {
		h.inflight[key]--
	}
	if h.work[key] >= work {
		h.work[key] -= work
	} else {
		h.work[key] = 0
	}
	h.mu.Unlock()
}

// noteReplicaFailure counts a failed probe/request for one replica. Three in a
// row take that replica out of rotation; a success clears the count.
func (h *Hub) noteReplicaFailure(key, depID string) {
	h.mu.Lock()
	h.failures[key]++
	n := h.failures[key]
	wasDown := h.down[key]
	if n >= 3 {
		h.down[key] = true
	}
	h.mu.Unlock()
	if n >= 3 && !wasDown {
		h.Store.AddTrace(model.Trace{
			Kind: "deploy", Title: "副本已摘除 · " + depName(depID, h.Store),
			Detail: fmt.Sprintf("%s 连续 %d 次健康检查失败", key, n), Status: "error",
		})
	}
	h.refreshDeploymentHealth(depID)
}

func (h *Hub) noteReplicaHealthy(key, depID string) {
	h.mu.Lock()
	wasDown := h.down[key]
	h.failures[key] = 0
	delete(h.down, key)
	h.mu.Unlock()
	if wasDown {
		h.Store.AddTrace(model.Trace{
			Kind: "deploy", Title: "副本已恢复 · " + depName(depID, h.Store),
			Detail: key, Status: "done",
		})
	}
	h.refreshDeploymentHealth(depID)
}

// setReplicaDown marks a replica unavailable without counting a probe failure
// (e.g. its host went offline).
func (h *Hub) setReplicaDown(key string) {
	h.mu.Lock()
	h.down[key] = true
	h.mu.Unlock()
}

// refreshDeploymentHealth derives the deployment status from its replicas:
// ready if any replica is live, degraded if none are.
func (h *Hub) refreshDeploymentHealth(depID string) {
	d, ok := h.Store.Deployment(depID)
	if !ok {
		return
	}
	if d.Status != model.DeployReady && d.Status != model.DeployDegraded {
		return
	}
	targets := h.replicaTargets(d)
	live := 0
	for _, t := range targets {
		if h.targetLive(t) {
			live++
		}
	}
	if live == 0 && d.Status == model.DeployReady {
		h.Store.UpdateDeployment(depID, func(x *model.Deployment) {
			x.Status = model.DeployDegraded
			x.Reason = "全部副本不可用（节点离线或引擎不健康）"
		})
		return
	}
	if live > 0 && d.Status == model.DeployDegraded {
		h.Store.UpdateDeployment(depID, func(x *model.Deployment) {
			x.Status = model.DeployReady
			x.Reason = fmt.Sprintf("%d/%d 个副本健康", live, len(targets))
		})
	}
}

// ---------------------------------------------------------------------------
// Streaming completion (used by the OpenAI-compatible gateway)
// ---------------------------------------------------------------------------

type StreamEvent struct {
	Delta string
	// RawDelta carries an OpenAI-shaped delta object the gateway forwards
	// verbatim (tool_calls and other fields it does not interpret).
	RawDelta json.RawMessage
	Usage    *engine.Usage
	Route    *RouteDecision
	Err      error
}

// Complete streams a chat completion, choosing a replica and recording usage.
func (h *Hub) Complete(ctx context.Context, modelID, sessionKey string, req engine.ChatRequest) (<-chan StreamEvent, error) {
	events, _, err := h.CompleteWithRoute(ctx, modelID, sessionKey, req)
	return events, err
}

// CompleteWithRoute is Complete but also returns the routing decision, so the
// caller can put it in response headers *before* the body is committed. Once
// the first SSE chunk is flushed the headers are already on the wire.
//
// If the chosen replica fails before producing a token, the request is retried
// once on a different ready replica. That is what makes "one node dropping
// only affects that node" true for this product rather than aspirational.
func (h *Hub) CompleteWithRoute(ctx context.Context, modelID, sessionKey string, req engine.ChatRequest) (<-chan StreamEvent, RouteDecision, error) {
	work := req.MaxTokens
	if work <= 0 {
		work = 256
	}
	tried := map[string]bool{}
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		dec, err := h.Route(modelID, sessionKey, work, tried)
		if err != nil {
			if lastErr != nil {
				return nil, RouteDecision{}, lastErr
			}
			return nil, RouteDecision{}, err
		}
		adapter := h.Eng.For(dec.Deployment)
		inner := adapter.Chat(ctx, dec.Deployment, req)

		// Peek the first event. An error here means the engine never produced
		// a token, so retrying on another replica is safe (nothing was sent to
		// the client yet).
		first, ok := <-inner
		if !ok || (first.Err != nil) {
			h.release(dec.TargetKey, dec.Work)
			h.noteReplicaFailure(dec.TargetKey, dec.Deployment.ID)
			if ok {
				lastErr = first.Err
			} else {
				lastErr = fmt.Errorf("引擎返回空响应")
			}
			tried[dec.TargetKey] = true
			continue
		}

		out := make(chan StreamEvent, 16)
		go func(dec RouteDecision, first engine.Chunk, hasFirst bool) {
			defer close(out)
			defer h.release(dec.TargetKey, dec.Work)

			out <- StreamEvent{Route: &dec}
			tokens := 0
			usageTokens := 0
			firstErr := false
			// Decode-rate calibration: time from the first token to the last,
			// so prompt processing does not deflate measured tokens/second.
			var firstAt, lastAt time.Time
			handle := func(c engine.Chunk) bool {
				if c.Err != nil {
					out <- StreamEvent{Err: c.Err}
					firstErr = true
					return false
				}
				if c.Text != "" {
					if firstAt.IsZero() {
						firstAt = time.Now()
					}
					lastAt = time.Now()
					tokens++
					out <- StreamEvent{Delta: c.Text}
				}
				if len(c.RawDelta) > 0 {
					out <- StreamEvent{RawDelta: c.RawDelta}
				}
				if c.Usage != nil {
					if c.Usage.CompletionTokens > 0 {
						usageTokens = c.Usage.CompletionTokens
					}
					out <- StreamEvent{Usage: c.Usage}
				}
				return true
			}
			if hasFirst && !handle(first) {
				return
			}
			for c := range inner {
				if !handle(c) {
					break
				}
			}
			// Prefer the engine's own token count when it reports one. Counting
			// SSE chunks instead under-counted multi-token deltas and made the
			// calibrator believe real throughput was ~1/3 of the estimate.
			if usageTokens > 0 {
				tokens = usageTokens
			}
			if tokens == 0 {
				tokens = 1
			}
			if !firstErr {
				h.recordRate(dec.Deployment, tokens, firstAt, lastAt)
			}
			h.Store.RecordRequest(tokens)
			if h.Metrics != nil {
				h.Metrics.ObserveRequest(tokens, dec.LatencyMs, firstErr)
			}
			h.Store.UpdateDeployment(dec.Deployment.ID, func(d *model.Deployment) {
				d.Requests++
				d.Tokens += int64(tokens)
			})
			// DurationMs is the real generation time, so the trace list can show
			// how long a request actually took rather than only how long the
			// routing lookup did.
			durationMs := 0
			if !firstAt.IsZero() && !lastAt.IsZero() {
				durationMs = int(lastAt.Sub(firstAt).Milliseconds())
			}
			h.Store.AddTrace(model.Trace{
				Kind:       "route",
				Title:      fmt.Sprintf("网关 → %s", dec.Deployment.ModelName),
				Detail:     fmt.Sprintf("%s · %.2fms 路由 · %d tokens", dec.Reason, dec.LatencyMs, tokens),
				Status:     "done",
				DurationMs: durationMs,
			})
		}(dec, first, true)
		return out, dec, nil
	}
	return nil, RouteDecision{}, lastErr
}

// Embed routes an embedding request and releases the route slot when done.
// Embed routes an embedding request and releases the route slot when done. A
// failed replica is retried on another healthy one, the same way chat is: a
// RAG pipeline should not fail because one node dropped.
func (h *Hub) Embed(ctx context.Context, modelID, sessionKey string, input []string) ([][]float64, RouteDecision, error) {
	tried := map[string]bool{}
	var lastErr error
	var lastDec RouteDecision
	for attempt := 0; attempt < 2; attempt++ {
		dec, err := h.Route(modelID, sessionKey, 0, tried)
		if err != nil {
			if lastErr != nil {
				return nil, lastDec, lastErr
			}
			return nil, RouteDecision{}, err
		}
		lastDec = dec
		emb, ok := h.Eng.For(dec.Deployment).(engine.Embedder)
		if !ok {
			h.release(dec.TargetKey, dec.Work)
			return nil, dec, fmt.Errorf("引擎 %s 不支持嵌入", dec.Deployment.Engine)
		}
		vecs, err := emb.Embed(ctx, dec.Deployment, input)
		if err == nil {
			h.release(dec.TargetKey, dec.Work)
			return vecs, dec, nil
		}
		// Nothing was returned to the caller yet, so another replica is safe.
		h.release(dec.TargetKey, dec.Work)
		h.noteReplicaFailure(dec.TargetKey, dec.Deployment.ID)
		lastErr = err
		tried[dec.TargetKey] = true
	}
	return nil, lastDec, lastErr
}

// recordRate feeds a measured decode rate back into both the calibrator and
// the deployment itself, so the UI shows real speed rather than the plan-time
// estimate forever.
func (h *Hub) recordRate(dep model.Deployment, tokens int, firstAt, lastAt time.Time) {
	predicted := dep.PlanTokPS
	if predicted <= 0 {
		predicted = dep.TokPS
	}
	if h.Cal != nil {
		h.Cal.observe(dep.Kind, dep.Quant, dep.Nodes, tokens, firstAt, lastAt, predicted)
	}
	if tokens < 8 || firstAt.IsZero() || lastAt.IsZero() {
		return
	}
	elapsed := lastAt.Sub(firstAt).Seconds()
	if elapsed <= 0.05 {
		return
	}
	measured := float64(tokens) / elapsed
	if measured <= 0 {
		return
	}
	h.Store.UpdateDeployment(dep.ID, func(d *model.Deployment) {
		if d.TokPS <= 0 {
			d.TokPS = round1(measured)
		} else {
			// Same 0.25 weight the calibrator uses, so the two agree.
			d.TokPS = round1(d.TokPS*0.75 + measured*0.25)
		}
	})
}

// ---------------------------------------------------------------------------
// Batch job queue
// ---------------------------------------------------------------------------

// StartWorkers runs the job dispatcher, telemetry ticker and health loop, and
// starts the debounced state flusher.
func (h *Hub) StartWorkers(ctx context.Context) {
	h.Store.StartPersist(ctx)
	// AutoDeploy=false means the operator wants a clean slate after a restart;
	// deployments restored from disk are dropped.
	if !h.Store.Settings().AutoDeploy {
		for _, d := range h.Store.Deployments() {
			if d.Restored {
				h.Undeploy(d.ID)
			}
		}
	} else {
		// Re-provision restored deployments instead of leaving them degraded
		// until a human redeploys. The health loop then promotes them to ready
		// as engines answer.
		go h.Restore(ctx)
	}
	go h.jobLoop(ctx)
	go h.telemetryLoop(ctx)
	go h.healthLoop(ctx)
}

// healthLoop probes every ready deployment and reconciles it with the live
// nodes. This is what turns "掉一台只影响那台" from a claim into behaviour:
// a dead engine is taken out of rotation, and one that comes back is restored.
func (h *Hub) healthLoop(ctx context.Context) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			// Manual nodes have no heartbeat, so their engine is asked
			// directly before health reconciliation uses their status.
			if h.ProbeManual != nil {
				h.ProbeManual(ctx)
			}
			h.CheckHealth(ctx)
			h.checkIdle(time.Now())
			h.pruneSessions(30 * time.Minute)
		}
	}
}

// checkIdle unloads deployments that have gone IdleUnloadMin without a
// request, freeing VRAM on a shared cluster. 0 disables it.
func (h *Hub) checkIdle(now time.Time) {
	mins := h.Store.Settings().IdleUnloadMin
	if mins <= 0 {
		return
	}
	cutoff := now.Add(-time.Duration(mins) * time.Minute)
	for _, d := range h.Store.Deployments() {
		if d.Status != model.DeployReady {
			continue
		}
		last := d.LastUsedAt
		if last.IsZero() {
			last = d.ReadyAt
		}
		if last.IsZero() {
			last = d.CreatedAt
		}
		if !last.IsZero() && last.Before(cutoff) {
			h.Store.AddTrace(model.Trace{
				Kind: "deploy", Title: "空闲自动下线 · " + d.ModelName,
				Detail: fmt.Sprintf("%d 分钟无请求，释放节点资源", mins), Status: "warn",
			})
			h.Undeploy(d.ID)
		}
	}
}

// CheckHealth runs one health reconciliation pass. Exported for tests and for
// callers that want to force a pass after a membership change.
func (h *Hub) CheckHealth(ctx context.Context) {
	for _, d := range h.Store.Deployments() {
		if d.Status != model.DeployReady && d.Status != model.DeployDegraded {
			continue
		}
		// Probe every replica independently: one dead copy degrades one
		// replica, not the whole model.
		for _, t := range h.replicaTargets(d) {
			if t.nodeID != "" {
				n, ok := h.Store.Node(t.nodeID)
				if !ok || n.Status != model.NodeOnline {
					h.setReplicaDown(t.key)
					continue
				}
			}
			adapter := h.Eng.For(t.dep)
			probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			ok := adapter.Healthy(probeCtx, t.dep)
			cancel()
			if ok {
				h.noteReplicaHealthy(t.key, d.ID)
			} else {
				h.noteReplicaFailure(t.key, d.ID)
			}
		}
		h.refreshDeploymentHealth(d.ID)
	}
}

// pruneSessions drops session-affinity entries that have not been used for a
// while. Without this the map grows for the lifetime of the process.
func (h *Hub) pruneSessions(ttl time.Duration) {
	cutoff := time.Now().Add(-ttl)
	h.mu.Lock()
	for k, s := range h.sessions {
		if s.at.Before(cutoff) {
			delete(h.sessions, k)
		}
	}
	h.mu.Unlock()
}

func (h *Hub) jobLoop(ctx context.Context) {
	ticker := time.NewTicker(1200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			h.dispatchOne(ctx)
		}
	}
}

// dispatchOne picks the highest-priority queued job whose model has a ready
// deployment and runs it. Concurrency is bounded by inflight per deployment.
func (h *Hub) dispatchOne(ctx context.Context) {
	jobs := h.Store.QueuedJobs()
	if len(jobs) == 0 {
		return
	}
	now := time.Now()
	for i := range jobs {
		j := jobs[i]
		// A job backing off from a failure is not dispatched yet.
		if !j.NotBefore.IsZero() && now.Before(j.NotBefore) {
			continue
		}
		for _, d := range h.Store.ReadyDeploymentsFor(j.ModelID) {
			if !h.deploymentHasCapacity(d) {
				continue
			}
			go h.runJob(ctx, j)
			h.updateQueueETAs(jobs)
			return
		}
	}
	// Recompute queue positions/ETA for the UI.
	h.updateQueueETAs(jobs)
}

// deploymentHasCapacity reports whether any replica of a deployment has room
// for one more batch job. Capacity is per engine slot: a deployment launched
// with -np 2 can serve two jobs at once, one with -np 1 only one.
func (h *Hub) deploymentHasCapacity(d model.Deployment) bool {
	limit := d.Parallel
	if limit <= 0 {
		limit = 2
	}
	for _, t := range h.replicaTargets(d) {
		if h.targetLive(t) && h.inflightCount(t.key) < limit {
			return true
		}
	}
	return false
}

// updateQueueETAs assigns each queued job a queue position and a rough ETA
// based on the throughput of the deployments that could serve it.
func (h *Hub) updateQueueETAs(jobs []model.Job) {
	for i, j := range jobs {
		pos := i + 1
		eta := pos * 6
		if cands := h.Store.ReadyDeploymentsFor(j.ModelID); len(cands) > 0 {
			tps := cands[0].TokPS
			if tps <= 0 {
				tps = 15
			}
			maxTok := j.MaxTokens
			if maxTok <= 0 {
				maxTok = 256
			}
			per := float64(maxTok) / tps
			eta = int(per * float64(pos) / float64(len(cands)))
			if eta < 1 {
				eta = 1
			}
		}
		h.Store.UpdateJob(j.ID, func(x *model.Job) {
			x.QueuePos = pos
			x.ETAsec = eta
		})
	}
}

func (h *Hub) runJob(ctx context.Context, j model.Job) {
	work := j.MaxTokens
	if work <= 0 {
		work = 256
	}
	// Jobs go through the same router as interactive requests, so they pick a
	// healthy replica and are charged to that replica's load.
	dec, err := h.Route(j.ModelID, "job:"+j.ID, work, nil)
	if err != nil {
		h.jobFailed(model.Deployment{ModelName: j.ModelID}, j, err.Error())
		return
	}
	dep := dec.Deployment
	defer h.release(dec.TargetKey, dec.Work)

	node := dec.ReplicaNode
	if node == "" {
		node = strings.Join(dep.Nodes, ",")
	}
	h.Store.UpdateJob(j.ID, func(x *model.Job) {
		x.Status = model.JobRunning
		x.StartedAt = time.Now()
		x.NodeID = node
		x.DeploymentID = dep.ID
		// A job that runs past its deadline is stopped at the next token.
		deadlineMin := 30
		if j.MaxTokens > 0 {
			// Generous: a 1 tok/s split needs minutes for a long answer.
			deadlineMin = 10 + j.MaxTokens/60
		}
		x.Deadline = time.Now().Add(time.Duration(deadlineMin) * time.Minute)
	})
	h.Store.AddTrace(model.Trace{
		Kind: "job", Title: "批处理开始 · " + dep.ModelName,
		Detail: fmt.Sprintf("job %s → %s", shortID(j.ID), node),
		Status: "active",
	})

	req := engine.ChatRequest{
		Model:     dep.ModelID,
		Messages:  []engine.ChatMessage{{Role: "user", Content: j.Prompt}},
		MaxTokens: j.MaxTokens,
	}
	ch := h.Eng.For(dep).Chat(ctx, dep, req)
	var sb strings.Builder
	tokens := 0
	usageTokens := 0
	var firstAt, lastAt time.Time
	for c := range ch {
		// A job cancelled while running stops at the next token boundary; one
		// past its deadline is treated the same way.
		if cur, ok := h.Store.Job(j.ID); ok {
			if cur.Status == model.JobCancelled {
				h.Store.AddTrace(model.Trace{
					Kind: "job", Title: "批处理已取消 · " + dep.ModelName,
					Detail: fmt.Sprintf("job %s · 已生成 %d tokens", shortID(j.ID), tokens),
					Status: "warn",
				})
				return
			}
			if !cur.Deadline.IsZero() && time.Now().After(cur.Deadline) {
				h.Store.UpdateJob(j.ID, func(x *model.Job) {
					x.Status = model.JobFailed
					x.Error = "超出执行时限"
					x.Tokens = tokens
					x.FinishedAt = time.Now()
				})
				h.Store.AddTrace(model.Trace{
					Kind: "job", Title: "批处理超时 · " + dep.ModelName,
					Detail: fmt.Sprintf("job %s · 已生成 %d tokens", shortID(j.ID), tokens),
					Status: "error",
				})
				return
			}
		}
		if c.Err != nil {
			h.jobFailed(dep, j, c.Err.Error())
			return
		}
		if c.Text != "" {
			if firstAt.IsZero() {
				firstAt = time.Now()
			}
			lastAt = time.Now()
			sb.WriteString(c.Text)
			tokens++
		}
		if c.Usage != nil && c.Usage.CompletionTokens > 0 {
			usageTokens = c.Usage.CompletionTokens
		}
	}
	if usageTokens > 0 {
		tokens = usageTokens
	}
	if tokens == 0 {
		tokens = 1
	}
	h.recordRate(dep, tokens, firstAt, lastAt)
	h.Store.UpdateJob(j.ID, func(x *model.Job) {
		x.Status = model.JobDone
		x.Tokens = tokens
		x.Result = truncate(sb.String(), 400)
		x.FinishedAt = time.Now()
	})
	h.Store.RecordRequest(tokens)
	h.Store.UpdateDeployment(dep.ID, func(d *model.Deployment) {
		d.Requests++
		d.Tokens += int64(tokens)
	})
	h.Store.AddTrace(model.Trace{
		Kind: "job", Title: "批处理完成 · " + dep.ModelName,
		Detail: fmt.Sprintf("job %s · %d tokens", shortID(j.ID), tokens),
		Status: "done",
	})
}

// jobFailed requeues a failed job with exponential backoff (up to two
// retries) before marking it failed for good. The old fixed single retry made
// a transient engine hiccup fail a job that would have succeeded a moment
// later.
func (h *Hub) jobFailed(dep model.Deployment, j model.Job, msg string) {
	attempts := j.Attempts + 1
	if attempts < 3 {
		delay := time.Duration(attempts) * 5 * time.Second
		h.Store.UpdateJob(j.ID, func(x *model.Job) {
			x.Status = model.JobQueued
			x.Attempts = attempts
			x.Error = ""
			x.DeploymentID = ""
			x.StartedAt = time.Time{}
			x.NotBefore = time.Now().Add(delay)
		})
		h.Store.AddTrace(model.Trace{
			Kind: "job", Title: "批处理重试 · " + dep.ModelName,
			Detail: fmt.Sprintf("job %s · 第 %d 次尝试失败，%s 后重试：%s", shortID(j.ID), attempts, delay, msg),
			Status: "warn",
		})
		return
	}
	h.Store.UpdateJob(j.ID, func(x *model.Job) {
		x.Status = model.JobFailed
		x.Attempts = attempts
		x.Error = msg
		x.FinishedAt = time.Now()
	})
	h.Store.AddTrace(model.Trace{
		Kind: "job", Title: "批处理失败 · " + dep.ModelName,
		Detail: msg, Status: "error",
	})
}

func shortID(s string) string {
	if len(s) > 10 {
		return s[len(s)-6:]
	}
	return s
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// ---------------------------------------------------------------------------
// Telemetry
// ---------------------------------------------------------------------------

func (h *Hub) telemetryLoop(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	var lastTokens int64
	lastAt := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// The waveform is measured throughput: tokens actually generated
			// in the last second, not a synthetic curve. An idle cluster reads
			// zero, which is the honest answer.
			snap := h.Store.Snapshot()
			now := time.Now()
			elapsed := now.Sub(lastAt).Seconds()
			delta := snap.Stats.TokensToday - lastTokens
			lastTokens = snap.Stats.TokensToday
			lastAt = now
			rate := 0.0
			if elapsed > 0 {
				rate = float64(delta) / elapsed
			}
			h.Store.AppendWave(rate)

			h.Store.MarkStale(45 * time.Second)
			h.Store.RollDay()
			h.Store.Broadcast()
			if h.Cal != nil {
				h.Cal.Flush()
			}
		}
	}
}

// engineAddress asks a provisioned adapter where the deployment is served.
func engineAddress(reg *engine.Registry, depID string) string {
	a := reg.Lookup("rpc")
	type addresser interface{ Address(string) string }
	if ad, ok := a.(addresser); ok {
		return ad.Address(depID)
	}
	return ""
}
