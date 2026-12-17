// Package api exposes the coordinator over HTTP: a JSON control plane, an
// SSE telemetry stream, an OpenAI-compatible gateway and the embedded UI.
package api

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/seramys/lanhive/server/internal/catalog"
	"github.com/seramys/lanhive/server/internal/engine"
	"github.com/seramys/lanhive/server/internal/hub"
	"github.com/seramys/lanhive/server/internal/model"
	"github.com/seramys/lanhive/server/internal/models"
	"github.com/seramys/lanhive/server/internal/obs"
	"github.com/seramys/lanhive/server/internal/store"
)

// maxBodyBytes bounds request bodies. Without it a LAN client could stream an
// unbounded prompt or heartbeat into memory.
const maxBodyBytes = 8 << 20

type Server struct {
	Hub   *hub.Hub
	Store *store.Store
	Web   http.Handler
	Token string

	// onRestart is called by the updater once the installer has been launched,
	// so the shell can exit and let the installer replace the running files.
	onRestart func()
	// onSettings lets the shell react to engine/listen changes immediately
	// instead of requiring a restart.
	onSettings func(before, after model.Settings)
	// Metrics, when set, exposes /metrics for Prometheus and /debug/pprof for
	// profiling. Both are opt-in (a flag on the coordinator, on in the desktop
	// app) so a default install opens no extra surface.
	Metrics *obs.Metrics
	// Models manages the GGUF directory when model management is enabled.
	Models *models.Manager
}

// SetRestartHook registers what to run when the updater needs this process to
// exit (the desktop shell quits so the installer can overwrite Lanhive.exe).
func (s *Server) SetRestartHook(f func()) { s.onRestart = f }

// SetMetrics enables /metrics and /debug/pprof with a shared collector. The
// collector is also attached to the hub, which records gateway counters.
func (s *Server) SetMetrics(m *obs.Metrics) {
	s.Metrics = m
	s.Hub.Metrics = m
}

// SetSettingsHook registers a callback that runs after settings change, so the
// desktop shell can rebind the listener or swap the engine without a restart.
func (s *Server) SetSettingsHook(f func(before, after model.Settings)) { s.onSettings = f }

func New(h *hub.Hub, st *store.Store, web http.Handler, token string) *Server {
	return &Server{Hub: h, Store: st, Web: web, Token: token}
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()

	// --- health & meta -----------------------------------------------------
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"ok": true, "time": time.Now()})
	})
	// Link measurement: the agent measures real RTT and throughput against the
	// coordinator instead of reporting the hardcoded gigabit/0.6ms defaults.
	mux.HandleFunc("GET /api/link", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, map[string]any{"ts": time.Now().UnixNano()})
	})
	mux.HandleFunc("GET /api/probe", s.handleProbe)
	// Agents seen on the LAN, joined or not: the dashboard lists them so a
	// first-time user sees the machines around them before connecting.
	mux.HandleFunc("GET /api/scan", s.handleScan)
	// Self-update: check the release feed, download the installer, apply it.
	mux.HandleFunc("GET /api/update/check", s.handleUpdateCheck)
	mux.HandleFunc("GET /api/update/progress", s.handleUpdateDownload)
	mux.HandleFunc("POST /api/update/download", s.handleUpdateDownload)
	mux.HandleFunc("POST /api/update/apply", s.handleUpdateApply)
	mux.HandleFunc("GET /api/version", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"version": Version, "repo": Repo})
	})
	mux.HandleFunc("POST /api/scan/connect", s.handleScanConnect)
	mux.HandleFunc("GET /api/catalog", func(w http.ResponseWriter, r *http.Request) {
		specs := catalog.Catalog()
		out := make([]map[string]any, 0, len(specs))
		for _, m := range specs {
			out = append(out, map[string]any{
				"id": m.ID, "name": m.Name, "family": m.Family, "paramsB": m.ParamsB,
				"layers": m.Layers, "contextLen": m.ContextLen, "arch": m.Arch,
				"experts": m.Experts, "activeExperts": m.ActiveExp,
				"defaultQuant": m.DefaultQuant, "quants": m.Quants,
				"fileGB":    round(m.FileGB(m.DefaultQuant), 1),
				"kvCacheGB": round(m.KVCacheGB(), 2),
				"downloads": m.Downloads, "license": m.License,
				"description": m.Description,
			})
		}
		writeJSON(w, 200, out)
	})

	// --- snapshot & stream -------------------------------------------------
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, s.Store.Snapshot())
	})
	mux.HandleFunc("GET /api/stream", s.handleStream)

	// --- nodes -------------------------------------------------------------
	mux.HandleFunc("GET /api/enroll/info", s.handleEnrollInfo)
	mux.HandleFunc("POST /api/enroll/rotate", s.handleRotateToken)
	mux.HandleFunc("GET /api/networks", s.handleNetworks)
	mux.HandleFunc("POST /api/nodes/register", s.handleRegister)
	mux.HandleFunc("POST /api/nodes/manual", s.handleAddManualNode)
	mux.HandleFunc("POST /api/nodes/heartbeat", s.handleHeartbeat)
	mux.HandleFunc("POST /api/nodes/{id}/sharing", s.handleSharing)
	mux.HandleFunc("POST /api/nodes/{id}/wake", s.handleWake)
	mux.HandleFunc("DELETE /api/nodes/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if n, ok := s.Store.Node(id); ok {
			s.Store.RemoveNode(id)
			s.Store.AddTrace(model.Trace{
				Kind: "node", Title: "已移除设备 · " + n.Name,
				Detail: "该设备需要重新运行 agent 才能再次加入", Status: "done",
			})
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	})

	// --- plans & deployments ----------------------------------------------
	mux.HandleFunc("GET /api/plan/{modelId}", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("quant")
		mode := r.URL.Query().Get("mode")
		tier, _ := strconv.Atoi(r.URL.Query().Get("tier"))
		single := r.URL.Query().Get("replicas") == "1"
		plan, err := s.Hub.PlanFor(r.PathValue("modelId"), q, mode, tier, single)
		if err != nil {
			writeErr(w, 400, err)
			return
		}
		writeJSON(w, 200, plan)
	})
	// --- OpenAI completions (legacy text endpoint) --------------------------
	mux.HandleFunc("POST /v1/completions", s.handleCompletion)
	mux.HandleFunc("POST /api/deploy", s.handleDeploy)
	mux.HandleFunc("DELETE /api/deploy/{id}", func(w http.ResponseWriter, r *http.Request) {
		s.Hub.Undeploy(r.PathValue("id"))
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	mux.HandleFunc("GET /api/deployments", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, s.Store.Deployments())
	})

	// --- jobs --------------------------------------------------------------
	mux.HandleFunc("POST /api/jobs", s.handleSubmitJob)
	mux.HandleFunc("GET /api/jobs", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, s.Store.Jobs())
	})
	mux.HandleFunc("POST /api/jobs/{id}/cancel", s.handleCancelJob)

	// --- settings ----------------------------------------------------------
	mux.HandleFunc("GET /api/settings", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, s.Store.Settings())
	})
	mux.HandleFunc("GET /api/calibration", func(w http.ResponseWriter, r *http.Request) {
		if s.Hub.Cal == nil {
			writeJSON(w, 200, []any{})
			return
		}
		writeJSON(w, 200, s.Hub.Cal.Snapshot())
	})
	mux.HandleFunc("PUT /api/settings", s.handleSettings)
	// A narrow, explicit endpoint for the scheduling mode, so the UI toggle
	// persists without having to resend the whole settings object.
	mux.HandleFunc("POST /api/mode", s.handleMode)

	// --- OpenAI-compatible gateway ----------------------------------------
	mux.HandleFunc("GET /v1/models", s.handleModels)
	mux.HandleFunc("POST /v1/chat/completions", s.handleChat)
	mux.HandleFunc("POST /v1/embeddings", s.handleEmbeddings)

	// --- model files -------------------------------------------------------
	mux.HandleFunc("GET /api/models/files", s.handleModelFiles)
	mux.HandleFunc("POST /api/models/download", s.handleModelDownload)
	mux.HandleFunc("GET /api/models/progress", s.handleModelProgress)
	mux.HandleFunc("DELETE /api/models/files/{name}", s.handleModelDelete)
	mux.HandleFunc("GET /api/models/search", s.handleModelSearch)
	mux.HandleFunc("GET /api/models/trending", s.handleTrendingModels)
	mux.HandleFunc("POST /api/translate", s.handleTranslate)

	// --- UI ----------------------------------------------------------------
	if s.Web != nil {
		mux.Handle("/", s.Web)
	}
	// --- observability ------------------------------------------------------
	if s.Metrics != nil {
		mux.Handle("GET /metrics", s.Metrics.Handler(func() obs.Snapshot {
			snap := s.Store.Snapshot()
			byStatus := map[string]int{}
			for _, d := range snap.Deployments {
				byStatus[string(d.Status)]++
			}
			return obs.Snapshot{
				NodesOnline:     snap.Stats.NodesOnline,
				NodesTotal:      snap.Stats.NodesTotal,
				DeploymentsBySt: byStatus,
				QueueLen:        snap.Stats.QueueLen,
				SharedVRAMGB:    snap.Stats.SharedVRAMGB,
			}
		}))
		obs.MountPprof(mux)
	}
	return withBodyLimit(withCORS(withLogging(s.withAuth(mux))))
}

// withBodyLimit caps every request body, so a malformed or hostile client
// cannot make the coordinator buffer gigabytes.
func withBodyLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		}
		next.ServeHTTP(w, r)
	})
}

// ---------------------------------------------------------------------------
// SSE
// ---------------------------------------------------------------------------

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", 500)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache, no-transform")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no") // never let a proxy batch the tokens

	ch := s.Store.Subscribe()
	defer s.Store.Unsubscribe(ch)

	// Send an immediate snapshot so the UI paints instantly.
	if b, err := json.Marshal(s.Store.Snapshot()); err == nil {
		fmt.Fprintf(w, "data: %s\n\n", b)
		fl.Flush()
	}

	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case b := <-ch:
			fmt.Fprintf(w, "data: %s\n\n", b)
			fl.Flush()
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			fl.Flush()
		}
	}
}

// ---------------------------------------------------------------------------
// Nodes
// ---------------------------------------------------------------------------

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r) {
		writeErr(w, 401, fmt.Errorf("无效的注册令牌"))
		return
	}
	var n model.Node
	if err := json.NewDecoder(r.Body).Decode(&n); err != nil {
		writeErr(w, 400, err)
		return
	}
	if n.Name == "" {
		n.Name = n.Host
	}
	if n.Name == "" {
		n.Name = "lanhive-node"
	}
	if n.ID == "" {
		// An agent restarted on the same machine should rejoin as itself, not
		// leave a ghost device behind. Match on host+name among live nodes.
		if n.Host != "" {
			for _, old := range s.Store.Nodes() {
				if !old.Demo && old.Host == n.Host && old.Name == n.Name {
					n.ID = old.ID
					break
				}
			}
		}
		if n.ID == "" {
			n.ID = store.NewID("node")
		}
	}
	s.Store.UpsertNode(n)
	// Issue a per-node secret the first time this node registers, so later
	// heartbeats can prove they are the same agent.
	secret := s.Store.NodeSecret(n.ID)
	if secret == "" {
		secret = newSecret()
		s.Store.SetNodeSecret(n.ID, secret)
	}
	s.Store.AddTrace(model.Trace{
		Kind: "node", Title: "节点接入 · " + n.Name,
		Detail: fmt.Sprintf("%s · %d 张 GPU · %.0f GB 显存", n.OS, len(n.GPUs), float64(n.VRAMTotalMB())/1024),
		Status: "done",
	})
	writeJSON(w, 200, map[string]any{"id": n.ID, "secret": secret})
}

// newSecret mints a 32-byte random hex credential.
func newSecret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	return hex.EncodeToString(b)
}

func (s *Server) handleHeartbeat(w http.ResponseWriter, r *http.Request) {
	var n model.Node
	if err := json.NewDecoder(r.Body).Decode(&n); err != nil {
		writeErr(w, 400, err)
		return
	}
	if n.ID == "" {
		writeErr(w, 400, fmt.Errorf("缺少 node id"))
		return
	}
	// Preserve control-plane fields the agent does not own.
	if old, ok := s.Store.Node(n.ID); ok {
		n.Sharing = old.Sharing
		n.Deployments = old.Deployments
		if n.Name == "" {
			n.Name = old.Name
		}
		// A registered node must prove it is the same agent: a joining token
		// alone must not be able to impersonate an existing machine. Older
		// agents send no secret; the store keeps whatever it had.
		if old.Secret != "" {
			if presented := s.nodeSecret(r); presented != "" && presented != old.Secret {
				writeErr(w, 403, fmt.Errorf("节点凭据不匹配"))
				return
			}
		}
	}
	// Status is derived from the heartbeat itself by UpsertNode (online unless
	// the operator put the device to sleep); it is not copied from the old row.
	s.Store.UpsertNode(n)
	// Hand the agent any pending load/unload instructions for this heartbeat.
	cmds := s.Store.DrainCommands(n.ID)
	writeJSON(w, 200, map[string]any{"ok": true, "commands": cmds})
}

// nodeSecret is the per-node credential the agent sends on every beat.
func (s *Server) nodeSecret(r *http.Request) string {
	if v := r.Header.Get("X-Lanhive-Node-Secret"); v != "" {
		return v
	}
	return r.URL.Query().Get("secret")
}

func (s *Server) handleSharing(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Sharing bool `json:"sharing"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, 400, err)
		return
	}
	id := r.PathValue("id")
	s.Store.SetNodeSharing(id, body.Sharing)
	if n, ok := s.Store.Node(id); ok {
		action := "加入共享"
		if !body.Sharing {
			action = "休眠"
		}
		s.Store.AddTrace(model.Trace{
			Kind: "node", Title: action + " · " + n.Name,
			Detail: fmt.Sprintf("%s", n.OS), Status: "done",
		})
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// handleWake wakes a sleeping device. It flips sharing on and, when the node
// recorded a MAC address, sends a Wake-on-LAN magic packet so a machine that
// is fully asleep actually comes back rather than merely being marked awake.
func (s *Server) handleWake(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	n, ok := s.Store.Node(id)
	if !ok {
		writeErr(w, 404, fmt.Errorf("设备不存在"))
		return
	}
	s.Store.SetNodeSharing(id, true)
	sent := false
	if n.MAC != "" {
		if err := sendWOL(n.MAC); err == nil {
			sent = true
		}
	}
	detail := "已加入共享"
	if sent {
		detail = "已发送 Wake-on-LAN 唤醒包"
	}
	s.Store.AddTrace(model.Trace{
		Kind: "node", Title: "唤醒 · " + n.Name, Detail: detail, Status: "done",
	})
	writeJSON(w, 200, map[string]any{"ok": true, "wol": sent})
}

// sendWOL broadcasts a Wake-on-LAN magic packet (6×0xFF + 16×MAC) to
// 255.255.255.255:9.
func sendWOL(mac string) error {
	hw, err := net.ParseMAC(mac)
	if err != nil {
		return err
	}
	packet := make([]byte, 0, 102)
	for i := 0; i < 6; i++ {
		packet = append(packet, 0xff)
	}
	for i := 0; i < 16; i++ {
		packet = append(packet, hw...)
	}
	conn, err := net.Dial("udp", "255.255.255.255:9")
	if err != nil {
		return err
	}
	defer conn.Close()
	_, err = conn.Write(packet)
	return err
}

// ---------------------------------------------------------------------------
// Deploy
// ---------------------------------------------------------------------------

func (s *Server) handleDeploy(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ModelID string `json:"modelId"`
		Quant   string `json:"quant"`
		Mode    string `json:"mode"`
		// Tier pins the deployment to one planner tier (0 = planner picks).
		Tier int `json:"tier"`
		// Replicas=1 asks for exactly one copy of the model.
		Replicas int `json:"replicas"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, 400, err)
		return
	}
	id, err := s.Hub.Deploy(body.ModelID, body.Quant, body.Mode, body.Tier, body.Replicas == 1)
	if err != nil {
		writeErr(w, 409, err)
		return
	}
	writeJSON(w, 200, map[string]any{"id": id})
}

// ---------------------------------------------------------------------------
// Jobs
// ---------------------------------------------------------------------------

func (s *Server) handleSubmitJob(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ModelID   string `json:"modelId"`
		Prompt    string `json:"prompt"`
		MaxTokens int    `json:"maxTokens"`
		Priority  int    `json:"priority"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, 400, err)
		return
	}
	if body.ModelID == "" || body.Prompt == "" {
		writeErr(w, 400, fmt.Errorf("modelId 与 prompt 必填"))
		return
	}
	if _, ok := catalog.ByID(body.ModelID); !ok {
		writeErr(w, 400, fmt.Errorf("未知模型"))
		return
	}
	// Enforce the configured queue capacity instead of growing without bound.
	// Running jobs count too: the cap is "work outstanding", not "work not yet
	// started", so a burst of fast jobs cannot exceed it by racing dispatch.
	if limit := s.Store.Settings().MaxQueue; limit > 0 {
		outstanding := len(s.Store.QueuedJobs())
		for _, j := range s.Store.Jobs() {
			if j.Status == model.JobRunning {
				outstanding++
			}
		}
		if outstanding >= limit {
			writeErr(w, 429, fmt.Errorf("队列已满（上限 %d）", limit))
			return
		}
	}
	if body.MaxTokens <= 0 {
		body.MaxTokens = 256
	}
	if body.MaxTokens > 32768 {
		writeErr(w, 400, fmt.Errorf("maxTokens 不能超过 32768"))
		return
	}
	j := &model.Job{
		ID:        store.NewID("job"),
		ModelID:   body.ModelID,
		Prompt:    body.Prompt,
		MaxTokens: body.MaxTokens,
		Priority:  body.Priority,
		Status:    model.JobQueued,
	}
	s.Store.AddJob(j)
	s.Store.AddTrace(model.Trace{
		Kind: "job", Title: "作业入队",
		Detail: fmt.Sprintf("%s · %d tokens", body.ModelID, j.MaxTokens),
		Status: "pending",
	})
	writeJSON(w, 200, map[string]any{"id": j.ID})
}

// handleCancelJob cancels a queued job, or asks a running one to stop at the
// next token boundary. Completed/failed jobs are left untouched.
func (s *Server) handleCancelJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	j, ok := s.Store.Job(id)
	if !ok {
		writeErr(w, 404, fmt.Errorf("作业不存在"))
		return
	}
	switch j.Status {
	case model.JobQueued, model.JobRunning:
		s.Store.UpdateJob(id, func(x *model.Job) {
			x.Status = model.JobCancelled
			x.FinishedAt = time.Now()
		})
		s.Store.AddTrace(model.Trace{
			Kind: "job", Title: "作业已取消", Detail: j.ModelID + " · " + j.ID, Status: "warn",
		})
		writeJSON(w, 200, map[string]any{"ok": true})
	default:
		writeErr(w, 409, fmt.Errorf("作业已结束，无法取消"))
	}
}

// ---------------------------------------------------------------------------
// Settings
// ---------------------------------------------------------------------------

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	// Decode into a patch so an omitted field keeps its current value. A plain
	// Settings struct cannot tell "false" from "not sent", so a client that
	// only changed the mode used to clear AutoDeploy, IdleUnloadMin and every
	// other boolean/number it did not include.
	var patch struct {
		Mode          *string `json:"mode"`
		AutoDeploy    *bool   `json:"autoDeploy"`
		Engine        *string `json:"engine"`
		MaxQueue      *int    `json:"maxQueue"`
		IdleUnloadMin *int    `json:"idleUnloadMin"`
		AllowSlowLink *bool   `json:"allowSlowLink"`
		AuthToken     *string `json:"authToken"`
		EnrollToken   *string `json:"enrollToken"`
		Listen        *string `json:"listen"`
		ContextLen    *int    `json:"contextLen"`
		Parallel      *int    `json:"parallel"`
	}
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
		writeErr(w, 400, err)
		return
	}
	before := s.Store.Settings()
	after := s.Store.PatchSettings(func(cur *model.Settings) {
		if patch.Mode != nil && (*patch.Mode == "local" || *patch.Mode == "efficiency") {
			cur.Mode = *patch.Mode
		}
		if patch.AutoDeploy != nil {
			cur.AutoDeploy = *patch.AutoDeploy
		}
		if patch.Engine != nil && *patch.Engine != "" {
			cur.Engine = *patch.Engine
		}
		if patch.MaxQueue != nil && *patch.MaxQueue > 0 {
			cur.MaxQueue = *patch.MaxQueue
		}
		if patch.IdleUnloadMin != nil && *patch.IdleUnloadMin >= 0 {
			cur.IdleUnloadMin = *patch.IdleUnloadMin
		}
		if patch.AllowSlowLink != nil {
			cur.AllowSlowLink = *patch.AllowSlowLink
		}
		if patch.AuthToken != nil {
			cur.AuthToken = strings.TrimSpace(*patch.AuthToken)
		}
		if patch.EnrollToken != nil && *patch.EnrollToken != "" {
			cur.EnrollToken = *patch.EnrollToken
		}
		if patch.Listen != nil && *patch.Listen != "" {
			cur.Listen = *patch.Listen
		}
		if patch.ContextLen != nil && *patch.ContextLen > 0 {
			cur.ContextLen = *patch.ContextLen
		}
		if patch.Parallel != nil && *patch.Parallel > 0 {
			cur.Parallel = *patch.Parallel
		}
	})
	s.applySettings(before, after)
	writeJSON(w, 200, after)
}

// applySettings pushes a change into the running process so it takes effect
// without a restart. Only the engine needs any real work; listen is handled by
// the desktop shell through its settings hook.
func (s *Server) applySettings(before, after model.Settings) {
	if before.Engine != after.Engine {
		s.Hub.ApplyEngine(after.Engine)
	}
	if s.onSettings != nil && (before.Listen != after.Listen) {
		s.onSettings(before, after)
	}
}

// handleMode persists the scheduling mode. It is the endpoint the UI's mode
// toggle uses, so "本地隐私模式" actually reaches the planner and deploy path.
func (s *Server) handleMode(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Mode string `json:"mode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, 400, err)
		return
	}
	if body.Mode != "local" && body.Mode != "efficiency" {
		writeErr(w, 400, fmt.Errorf("mode 必须是 efficiency 或 local"))
		return
	}
	st := s.Store.PatchSettings(func(cur *model.Settings) { cur.Mode = body.Mode })
	label := "效率协同"
	if body.Mode == "local" {
		label = "本地隐私"
	}
	s.Store.AddTrace(model.Trace{
		Kind: "plan", Title: "调度模式切换 · " + label,
		Detail: "新部署将按此模式规划；已部署的模型不受影响", Status: "done",
	})
	writeJSON(w, 200, st)
}

// handleProbe streams N megabytes of random bytes so an agent can measure the
// real throughput of its link to the coordinator.
func (s *Server) handleProbe(w http.ResponseWriter, r *http.Request) {
	mb, _ := strconv.Atoi(r.URL.Query().Get("mb"))
	if mb <= 0 {
		mb = 4
	}
	if mb > 16 {
		mb = 16
	}
	n := int64(mb) * 1024 * 1024
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(n, 10))
	w.Header().Set("Cache-Control", "no-store")
	if _, err := io.CopyN(w, rand.Reader, n); err != nil {
		return
	}
}

// ---------------------------------------------------------------------------
// OpenAI-compatible gateway
// ---------------------------------------------------------------------------

func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	var data []map[string]any
	seen := map[string]bool{}
	for _, d := range s.Store.Deployments() {
		if d.Status != model.DeployReady || seen[d.ModelID] {
			continue
		}
		seen[d.ModelID] = true
		data = append(data, map[string]any{
			"id": d.ModelID, "object": "model", "owned_by": "lanhive",
		})
	}
	writeJSON(w, 200, map[string]any{"object": "list", "data": data})
}

func (s *Server) handleChat(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Model string `json:"model"`
		// Messages may carry string content (the common case) or the OpenAI
		// content-parts array used for images and mixed text. Both are
		// accepted; parts are flattened to text and image parts are described
		// so a text-only engine still sees what was sent.
		Messages       []chatMessageIn `json:"messages"`
		MaxTokens      int             `json:"max_tokens"`
		MaxTokensAlt   int             `json:"max_completion_tokens"`
		Stream         bool            `json:"stream"`
		Temp           *float64        `json:"temperature"`
		TopP           *float64        `json:"top_p"`
		Stop           json.RawMessage `json:"stop"`
		Seed           *int            `json:"seed"`
		Tools          json.RawMessage `json:"tools"`
		ToolChoice     json.RawMessage `json:"tool_choice"`
		ResponseFormat json.RawMessage `json:"response_format"`
		// StreamOptions.include_usage makes OpenAI clients expect a final
		// usage-only chunk.
		StreamOptions *struct {
			IncludeUsage bool `json:"include_usage"`
		} `json:"stream_options"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, err)
		return
	}
	if req.Model == "" {
		writeErr(w, 400, fmt.Errorf("model 必填"))
		return
	}
	if len(req.Messages) == 0 {
		writeErr(w, 400, fmt.Errorf("messages 不能为空"))
		return
	}
	messages := make([]engine.ChatMessage, 0, len(req.Messages))
	for _, m := range req.Messages {
		messages = append(messages, engine.ChatMessage{Role: m.Role, Content: m.text()})
	}
	// An omitted temperature means the client wants the usual default, not
	// greedy decoding; an explicit 0 still means 0.
	temp := 0.7
	if req.Temp != nil {
		temp = *req.Temp
	}
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = req.MaxTokensAlt
	}
	if maxTokens <= 0 {
		maxTokens = 256
	}
	stop, err := parseStop(req.Stop)
	if err != nil {
		writeErr(w, 400, err)
		return
	}
	sessionKey := r.Header.Get("X-Session-Id")
	if sessionKey == "" {
		sessionKey = r.RemoteAddr
	}

	events, route, err := s.Hub.CompleteWithRoute(r.Context(), req.Model, sessionKey, engine.ChatRequest{
		Model: req.Model, Messages: messages, MaxTokens: maxTokens, Temp: temp,
		TopP: req.TopP, Stop: stop, Seed: req.Seed,
		Tools: req.Tools, ToolChoice: req.ToolChoice, ResponseFormat: req.ResponseFormat,
	})
	if err != nil {
		writeErr(w, 409, err)
		return
	}
	// The replica is known before any byte of the body is written, so it can
	// always travel in the response headers — for streaming and non-streaming
	// clients alike.
	routeNode := route.ReplicaNode
	if routeNode == "" {
		routeNode = strings.Join(route.Deployment.Nodes, ",")
	}
	w.Header().Set("X-Lanhive-Node", routeNode)
	w.Header().Set("X-Lanhive-Reason", route.Reason)

	if !req.Stream {
		// Aggregate then respond like a normal completion.
		var sb strings.Builder
		var usage *engine.Usage
		var toolCalls json.RawMessage
		for ev := range events {
			if ev.Err != nil {
				writeErr(w, 502, ev.Err)
				return
			}
			sb.WriteString(ev.Delta)
			if len(ev.RawDelta) > 0 {
				var d struct {
					ToolCalls json.RawMessage `json:"tool_calls"`
				}
				if json.Unmarshal(ev.RawDelta, &d) == nil && len(d.ToolCalls) > 0 && string(d.ToolCalls) != "null" {
					toolCalls = d.ToolCalls
				}
			}
			if ev.Usage != nil {
				usage = ev.Usage
			}
		}
		// finish_reason must say why generation ended: a client that hit its
		// max_tokens cap needs "length", not "stop", or it assumes the model
		// finished and never asks for the rest.
		finish := finishReason(usage, maxTokens, toolCalls != nil, len([]rune(sb.String())))
		message := map[string]any{"role": "assistant", "content": sb.String()}
		if toolCalls != nil {
			message["tool_calls"] = json.RawMessage(toolCalls)
			if sb.Len() == 0 {
				message["content"] = nil
			}
		}
		resp := map[string]any{
			"id": "chatcmpl-" + store.NewID("x"), "object": "chat.completion",
			"created": time.Now().Unix(), "model": req.Model,
			"choices": []map[string]any{{
				"index":         0,
				"message":       message,
				"finish_reason": finish,
			}},
		}
		if usage != nil {
			resp["usage"] = usage
		}
		writeJSON(w, 200, resp)
		return
	}

	// Streaming SSE.
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", 500)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache, no-transform")
	h.Set("X-Accel-Buffering", "no")
	id := "chatcmpl-" + store.NewID("x")
	created := time.Now().Unix()

	send := func(delta map[string]any, finish string) {
		chunk := map[string]any{
			"id": id, "object": "chat.completion.chunk",
			"created": created, "model": req.Model,
			"choices": []map[string]any{{"index": 0, "delta": delta, "finish_reason": finish}},
		}
		b, _ := json.Marshal(chunk)
		fmt.Fprintf(w, "data: %s\n\n", b)
		fl.Flush()
	}

	for ev := range events {
		if ev.Route != nil {
			// Headers are already on the wire once the first chunk is flushed,
			// so the route must travel inside the stream itself. Both forms are
			// emitted: the header for non-streaming clients, and the first
			// chunk's extension field for SSE consumers.
			routeNode := ev.Route.ReplicaNode
			if routeNode == "" {
				routeNode = strings.Join(ev.Route.Deployment.Nodes, ",")
			}
			routeMeta := map[string]any{
				"node":   routeNode,
				"reason": ev.Route.Reason,
				"kvHit":  ev.Route.KVHit,
				"ms":     ev.Route.LatencyMs,
			}
			first := map[string]any{"role": "assistant"}
			b, _ := json.Marshal(map[string]any{
				"id": id, "object": "chat.completion.chunk",
				"created": created, "model": req.Model,
				"choices":   []map[string]any{{"index": 0, "delta": first, "finish_reason": ""}},
				"x_lanhive": routeMeta,
			})
			fmt.Fprintf(w, "data: %s\n\n", b)
			fl.Flush()
			continue
		}
		if ev.Err != nil {
			b, _ := json.Marshal(map[string]any{"error": ev.Err.Error()})
			fmt.Fprintf(w, "data: %s\n\n", b)
			fl.Flush()
			break
		}
		if ev.Delta != "" {
			send(map[string]any{"content": ev.Delta}, "")
		}
		if len(ev.RawDelta) > 0 {
			// Forward tool_calls and other deltas the gateway does not parse.
			var raw map[string]any
			if json.Unmarshal(ev.RawDelta, &raw) == nil {
				send(raw, "")
			}
		}
		if ev.Usage != nil {
			finish := finishReason(ev.Usage, maxTokens, false, 0)
			// A usage-only chunk with an empty choices list is what OpenAI
			// sends when stream_options.include_usage is set; clients that ask
			// for it expect exactly that shape.
			if req.StreamOptions != nil && req.StreamOptions.IncludeUsage {
				b, _ := json.Marshal(map[string]any{
					"id": id, "object": "chat.completion.chunk",
					"created": created, "model": req.Model,
					"choices": []any{}, "usage": ev.Usage,
				})
				fmt.Fprintf(w, "data: %s\n\n", b)
				fl.Flush()
				continue
			}
			send(map[string]any{}, finish)
		}
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
	fl.Flush()
}

// chatMessageIn accepts the two OpenAI message shapes: a plain string
// `content`, or an array of content parts (text / image_url). It is decoded
// here so a multimodal client gets a useful answer instead of a 400.
type chatMessageIn struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

func (m chatMessageIn) content() messageContent { return messageContent{raw: m.Content} }

// text flattens the content to the text a text-only engine can use. Image
// parts are replaced with a short marker so the model knows an image was
// attached rather than silently dropping it.
func (m chatMessageIn) text() string { return m.content().text() }

type messageContent struct{ raw json.RawMessage }

func (c messageContent) text() string {
	if len(c.raw) == 0 || string(c.raw) == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(c.raw, &s); err == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
		// image_url may be a string or {"url": "..."} depending on the client.
		ImageURL json.RawMessage `json:"image_url"`
	}
	if err := json.Unmarshal(c.raw, &parts); err != nil {
		return string(c.raw)
	}
	var b strings.Builder
	for _, p := range parts {
		switch p.Type {
		case "text", "input_text":
			b.WriteString(p.Text)
		case "image_url", "input_image":
			b.WriteString("[图片]")
		default:
			if p.Text != "" {
				b.WriteString(p.Text)
			}
		}
	}
	return b.String()
}

// finishReason reports why a completion ended. The engine's own token count
// is the reliable signal: when it equals the request's max_tokens cap the
// answer was truncated. Tool calls take precedence over both.
func finishReason(usage *engine.Usage, maxTokens int, toolCalls bool, runes int) string {
	if toolCalls {
		return "tool_calls"
	}
	if usage != nil && usage.CompletionTokens > 0 && maxTokens > 0 && usage.CompletionTokens >= maxTokens {
		return "length"
	}
	return "stop"
}

// parseStop accepts the OpenAI shape for `stop`: a string or an array of
// strings. Anything else is a client error.
func parseStop(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var one string
	if err := json.Unmarshal(raw, &one); err == nil {
		if one == "" {
			return nil, nil
		}
		return []string{one}, nil
	}
	var many []string
	if err := json.Unmarshal(raw, &many); err == nil {
		return many, nil
	}
	return nil, fmt.Errorf("stop 必须是字符串或字符串数组")
}

// handleEmbeddings exposes /v1/embeddings, so the embedding models in the
// catalog are actually usable by RAG clients.
func (s *Server) handleEmbeddings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Model string          `json:"model"`
		Input json.RawMessage `json:"input"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, err)
		return
	}
	if req.Model == "" {
		writeErr(w, 400, fmt.Errorf("model 必填"))
		return
	}
	inputs, err := parseEmbeddingInput(req.Input)
	if err != nil {
		writeErr(w, 400, err)
		return
	}
	sessionKey := r.Header.Get("X-Session-Id")
	if sessionKey == "" {
		sessionKey = r.RemoteAddr
	}
	vecs, route, err := s.Hub.Embed(r.Context(), req.Model, sessionKey, inputs)
	if err != nil {
		writeErr(w, 502, err)
		return
	}
	routeNode := route.ReplicaNode
	if routeNode == "" {
		routeNode = strings.Join(route.Deployment.Nodes, ",")
	}
	w.Header().Set("X-Lanhive-Node", routeNode)
	w.Header().Set("X-Lanhive-Reason", route.Reason)
	data := make([]map[string]any, len(vecs))
	for i, v := range vecs {
		data[i] = map[string]any{"object": "embedding", "index": i, "embedding": v}
	}
	// Report the tokens the engine actually processed. The adapters do not
	// return per-input counts, so approximate with the model's tokenizer rule
	// of thumb (about four characters per token) rather than claiming zero.
	promptTokens := 0
	for _, in := range inputs {
		promptTokens += len([]rune(in))/4 + 1
	}
	writeJSON(w, 200, map[string]any{
		"object": "list", "data": data, "model": req.Model,
		"usage": map[string]any{
			"prompt_tokens": promptTokens, "total_tokens": promptTokens,
		},
	})
}

// handleCompletion serves the legacy /v1/completions text endpoint, which some
// OpenAI clients and RAG tools still use. It is a thin translation onto the
// chat path, so every routing and health guarantee applies unchanged.
func (s *Server) handleCompletion(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Model     string          `json:"model"`
		Prompt    json.RawMessage `json:"prompt"`
		MaxTokens int             `json:"max_tokens"`
		Stream    bool            `json:"stream"`
		Temp      *float64        `json:"temperature"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, err)
		return
	}
	if req.Model == "" {
		writeErr(w, 400, fmt.Errorf("model 必填"))
		return
	}
	prompts, err := parseEmbeddingInput(req.Prompt)
	if err != nil {
		writeErr(w, 400, fmt.Errorf("prompt 必须是字符串或字符串数组"))
		return
	}
	if len(prompts) != 1 {
		writeErr(w, 400, fmt.Errorf("当前只支持单个 prompt"))
		return
	}
	temp := 0.7
	if req.Temp != nil {
		temp = *req.Temp
	}
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 256
	}
	sessionKey := r.Header.Get("X-Session-Id")
	if sessionKey == "" {
		sessionKey = r.RemoteAddr
	}
	events, route, err := s.Hub.CompleteWithRoute(r.Context(), req.Model, sessionKey, engine.ChatRequest{
		Model:     req.Model,
		Messages:  []engine.ChatMessage{{Role: "user", Content: prompts[0]}},
		MaxTokens: maxTokens,
		Temp:      temp,
	})
	if err != nil {
		writeErr(w, 409, err)
		return
	}
	routeNode := route.ReplicaNode
	if routeNode == "" {
		routeNode = strings.Join(route.Deployment.Nodes, ",")
	}
	w.Header().Set("X-Lanhive-Node", routeNode)
	w.Header().Set("X-Lanhive-Reason", route.Reason)
	id := "cmpl-" + store.NewID("x")
	created := time.Now().Unix()

	if !req.Stream {
		var sb strings.Builder
		var usage *engine.Usage
		for ev := range events {
			if ev.Err != nil {
				writeErr(w, 502, ev.Err)
				return
			}
			sb.WriteString(ev.Delta)
			if ev.Usage != nil {
				usage = ev.Usage
			}
		}
		resp := map[string]any{
			"id": id, "object": "text_completion", "created": created, "model": req.Model,
			"choices": []map[string]any{{
				"index": 0, "text": sb.String(), "logprobs": nil,
				"finish_reason": finishReason(usage, maxTokens, false, len([]rune(sb.String()))),
			}},
		}
		if usage != nil {
			resp["usage"] = usage
		}
		writeJSON(w, 200, resp)
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", 500)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("X-Accel-Buffering", "no")
	send := func(text, finish string) {
		b, _ := json.Marshal(map[string]any{
			"id": id, "object": "text_completion", "created": created, "model": req.Model,
			"choices": []map[string]any{{"index": 0, "text": text, "finish_reason": finish, "logprobs": nil}},
		})
		fmt.Fprintf(w, "data: %s\n\n", b)
		fl.Flush()
	}
	for ev := range events {
		if ev.Route != nil {
			continue
		}
		if ev.Err != nil {
			b, _ := json.Marshal(map[string]any{"error": ev.Err.Error()})
			fmt.Fprintf(w, "data: %s\n\n", b)
			fl.Flush()
			break
		}
		if ev.Delta != "" {
			send(ev.Delta, "")
		}
		if ev.Usage != nil {
			send("", "stop")
		}
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
	fl.Flush()
}

// parseEmbeddingInput accepts the OpenAI shape: a single string or an array.
func parseEmbeddingInput(raw json.RawMessage) ([]string, error) {
	var one string
	if err := json.Unmarshal(raw, &one); err == nil {
		return []string{one}, nil
	}
	var many []string
	if err := json.Unmarshal(raw, &many); err == nil && len(many) > 0 {
		return many, nil
	}
	return nil, fmt.Errorf("input 必须是字符串或字符串数组")
}

// ---------------------------------------------------------------------------
// middleware & helpers
// ---------------------------------------------------------------------------

// authToken is the token that guards the control plane and the OpenAI gateway.
// The -token flag wins; otherwise the persisted setting is used. Empty means
// "trusted LAN, no auth", which stays the default for a home cluster.
func (s *Server) authToken() string {
	if s.Token != "" {
		return s.Token
	}
	if st := s.Store.Settings(); st.AuthToken != "" {
		return st.AuthToken
	}
	// No explicit token: the desktop app still generates one at first launch
	// (see ensureAuthToken) so the LAN is closed by default. A headless
	// coordinator started with no -token keeps the documented open default.
	return ""
}

// EnsureAuthToken generates the access token on first launch when the app is
// running as a desktop cluster bound to the LAN. The README promised "configure
// a token to secure the LAN"; generating one makes the safe state the default
// while the loopback UI keeps working without it.
func (s *Server) EnsureAuthToken() string {
	if s.Token != "" {
		return s.Token
	}
	st := s.Store.Settings()
	if st.AuthToken != "" {
		return st.AuthToken
	}
	st.AuthToken = newSecret()[:24]
	s.Store.PatchSettings(func(cur *model.Settings) { cur.AuthToken = st.AuthToken })
	return st.AuthToken
}

// authorized accepts either the configured auth token or the rotating
// enrolment token shown in the app's "add device" panel.
func (s *Server) authorized(r *http.Request) bool {
	tok := r.Header.Get("X-Lanhive-Token")
	if tok == "" {
		tok = bearerToken(r)
	}
	if tok == "" {
		tok = r.URL.Query().Get("token")
	}
	if tok == "" {
		return s.authToken() == ""
	}
	if t := s.authToken(); t != "" && tok == t {
		return true
	}
	return tok == s.Store.Settings().EnrollToken
}

// withAuth protects /api and /v1 once a token is configured. Loopback is
// exempt so the desktop UI keeps working without shipping a secret into the
// page; everything arriving from the LAN must present the token.
//
// The exemption is safe against DNS rebinding because a rebound request
// carries a non-loopback Host, and against cross-site forms because those
// cannot set a JSON Content-Type. Update endpoints additionally require the
// token themselves, since they run code.
func (s *Server) withAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !needsAuth(r.URL.Path) || s.requestAuthorized(r) {
			next.ServeHTTP(w, r)
			return
		}
		writeErr(w, 401, fmt.Errorf("需要鉴权：请在 Authorization: Bearer <令牌> 中提供"))
	})
}

// isLoopbackRequest reports whether the request came from this machine and was
// addressed to it, which is what makes the auth exemption safe: a rebinding
// attack reaches the server with a Host header naming the attacker's domain.
func isLoopbackRequest(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return false
	}
	h := r.Host
	if h == "" {
		return true
	}
	if hostOnly, _, err := net.SplitHostPort(h); err == nil {
		h = hostOnly
	}
	h = strings.Trim(h, "[]")
	if h == "localhost" {
		return true
	}
	if hip := net.ParseIP(h); hip != nil {
		return hip.IsLoopback()
	}
	return false
}

func needsAuth(path string) bool {
	// Discovery/measurement endpoints are deliberately open: an agent uses
	// them before it has a token, and they carry no state.
	switch path {
	case "/api/health", "/api/link", "/api/probe":
		return false
	}
	// Metrics and profiling expose internals; they are as sensitive as the
	// control plane and must not be readable from the LAN just because they
	// live outside /api.
	if path == "/metrics" || strings.HasPrefix(path, "/debug/") {
		return true
	}
	return strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/v1/")
}

func (s *Server) requestAuthorized(r *http.Request) bool {
	tok := s.authToken()
	if tok == "" {
		return true
	}
	if isLoopbackRequest(r) {
		return true
	}
	presented := bearerToken(r)
	if presented == "" {
		presented = r.Header.Get("X-Lanhive-Token")
	}
	if presented == "" {
		// EventSource cannot set headers, so the telemetry stream accepts the
		// token as a query parameter.
		presented = r.URL.Query().Get("token")
	}
	if presented == "" {
		return false
	}
	if presented == tok {
		return true
	}
	// The enrolment token is handed out freely so devices can join; it must
	// not double as a control-plane key. Only the two membership endpoints
	// accept it. Previously any /api/nodes/* path did, which let a joining
	// device delete nodes or flip their sharing.
	if presented == s.Store.Settings().EnrollToken {
		return r.URL.Path == "/api/nodes/register" ||
			r.URL.Path == "/api/nodes/heartbeat" ||
			r.URL.Path == "/api/enroll/info"
	}
	return false
}

func bearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Reflect only loopback origins, matched exactly. The old prefix check
		// accepted "http://localhost.evil.com", which is a different host that
		// any website can own.
		if origin := r.Header.Get("Origin"); isLoopbackOrigin(origin) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
		}
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Session-Id, X-Lanhive-Token, X-Lanhive-Node-Secret")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Expose-Headers", "X-Lanhive-Node, X-Lanhive-Reason")
		if r.Method == "OPTIONS" {
			w.WriteHeader(204)
			return
		}
		// A cross-site HTML form can POST text/plain or form-urlencoded without
		// a CORS preflight, so a state-changing request that claims a JSON body
		// must actually carry one.
		if r.Method != "GET" && r.Method != "HEAD" && r.Method != "OPTIONS" && r.Body != nil {
			ct := r.Header.Get("Content-Type")
			if ct == "" || (!strings.HasPrefix(ct, "application/json") && !strings.HasPrefix(ct, "text/event-stream")) {
				// Empty-body requests (cancel, undeploy, rotate) are fine; only
				// reject when there is something to read.
				if r.ContentLength != 0 {
					writeErr(w, 415, fmt.Errorf("Content-Type 必须是 application/json"))
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func isLoopbackOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme == "" || u.Hostname() == "" {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	host := u.Hostname()
	if host == "localhost" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

// withLogging writes one structured JSON line per API request, so logs can be
// filtered and aggregated instead of parsed by eye. UI assets and the
// telemetry stream are skipped: they are high-frequency and carry no signal.
func withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/assets/") || strings.HasPrefix(r.URL.Path, "/api/stream") {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: 200}
		next.ServeHTTP(sw, r)
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/v1/") ||
			r.URL.Path == "/metrics" {
			line, _ := json.Marshal(map[string]any{
				"ts":     time.Now().Format(time.RFC3339Nano),
				"level":  levelFor(sw.status),
				"method": r.Method,
				"path":   r.URL.Path,
				"status": sw.status,
				"ms":     float64(time.Since(start).Microseconds()) / 1000,
				"remote": clientIP(r),
				"bytes":  sw.written,
			})
			log.Println(string(line))
		}
	})
}

// statusWriter records the status code and byte count for the log line.
type statusWriter struct {
	http.ResponseWriter
	status  int
	written int64
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	n, err := w.ResponseWriter.Write(b)
	w.written += int64(n)
	return n, err
}

// Flush forwards to the underlying writer so SSE still streams through the
// logging wrapper.
func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the real writer, which is how the
// standard library now discovers Flush, Hijack and deadlines.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func levelFor(status int) string {
	switch {
	case status >= 500:
		return "error"
	case status >= 400:
		return "warn"
	default:
		return "info"
	}
}

func clientIP(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]any{"error": err.Error()})
}

func round(v float64, p int) float64 {
	m := 1.0
	for i := 0; i < p; i++ {
		m *= 10
	}
	return float64(int64(v*m+0.5)) / m
}

// Drain is a helper for tests.
func Drain(r io.Reader) string {
	b, _ := io.ReadAll(r)
	return string(b)
}
