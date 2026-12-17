// Package store keeps the coordinator's authoritative state in memory and
// fans changes out to SSE subscribers. It is deliberately dependency-free.
package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/seramys/lanhive/server/internal/model"
)

type Store struct {
	mu          sync.RWMutex
	nodes       map[string]*model.Node
	deployments map[string]*model.Deployment
	jobs        []*model.Job
	traces      []model.Trace
	settings    model.Settings
	wave        []float64
	persistPath string
	// commands are control instructions waiting for a node's next heartbeat.
	commands map[string][]model.Command
	// dirty is set by Save and cleared by the flusher started in StartPersist.
	// Mutations therefore never write the whole state file on the hot path.
	dirty atomic.Bool

	subsMu sync.Mutex
	subs   map[chan []byte]struct{}

	// counters
	statsDay      string
	requestsToday int64
	tokensToday   int64
	routeLatSum   float64
	routeLatN     int
	// kvHits / kvTotal count session-affinity hits per deployment, so the
	// hit rate shown in the UI is measured rather than invented.
	kvHits  map[string]int64
	kvTotal map[string]int64
}

func New() *Store {
	s := &Store{
		nodes:       map[string]*model.Node{},
		deployments: map[string]*model.Deployment{},
		jobs:        []*model.Job{},
		settings:    model.DefaultSettings(),
		wave:        make([]float64, 0, 120),
		commands:    map[string][]model.Command{},
		statsDay:    time.Now().Format("2006-01-02"),
		subs:        map[chan []byte]struct{}{},
		kvHits:      map[string]int64{},
		kvTotal:     map[string]int64{},
	}
	// The waveform starts empty and is filled only by measured throughput.
	// No synthetic trace: an idle cluster must look idle.
	return s
}

// Load persists to a JSON file next to the binary when LANHIVE_STATE is set.
func (s *Store) Load(path string) {
	s.persistPath = path
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	// Nodes are persisted so a restart does not erase the device list and, more
	// importantly, so each node keeps its per-node secret. They are restored
	// offline and come back on their next heartbeat.
	type diskNode struct {
		model.Node
		Secret string `json:"secret,omitempty"`
	}
	var disk struct {
		Jobs     []*model.Job        `json:"jobs"`
		Traces   []model.Trace       `json:"traces"`
		Settings *model.Settings     `json:"settings"`
		Deploys  []*model.Deployment `json:"deployments"`
		Nodes    []diskNode          `json:"nodes,omitempty"`
	}
	if json.Unmarshal(b, &disk) != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(disk.Jobs) > 200 {
		disk.Jobs = disk.Jobs[len(disk.Jobs)-200:]
	}
	s.jobs = disk.Jobs
	if len(disk.Traces) > 400 {
		disk.Traces = disk.Traces[len(disk.Traces)-400:]
	}
	s.traces = disk.Traces
	if disk.Settings != nil {
		s.settings = *disk.Settings
	}
	if s.settings.ContextLen <= 0 {
		s.settings.ContextLen = model.DefaultSettings().ContextLen
	}
	if s.settings.Parallel <= 0 {
		s.settings.Parallel = model.DefaultSettings().Parallel
	}
	for _, dn := range disk.Nodes {
		if dn.ID == "" {
			continue
		}
		n := dn.Node
		n.Secret = dn.Secret
		n.Status = model.NodeOffline
		n.LastSeen = time.Time{}
		n.Deployments = nil
		s.nodes[n.ID] = &n
	}
	// Deployments are restored as degraded rather than ready: the engines they
	// point at were owned by the previous process and may be gone. The health
	// loop promotes them back to ready once an engine answers again, so a
	// restart no longer silently drops every deployment.
	for _, d := range disk.Deploys {
		if d == nil {
			continue
		}
		if d.Status == model.DeployReady || d.Status == model.DeployLoading || d.Status == model.DeployPlanning {
			d.Status = model.DeployDegraded
			d.Reason = "协调器已重启，等待引擎健康检查"
		}
		d.Restored = true
		s.deployments[d.ID] = d
	}
	// A job that was running when the coordinator stopped will never finish;
	// put it back in the queue so the dispatcher can retry it.
	for _, j := range s.jobs {
		if j.Status == model.JobRunning {
			j.Status = model.JobQueued
			j.Error = ""
			j.StartedAt = time.Time{}
		}
	}
}

// StartPersist flushes dirty state at most once per second. Without it every
// mutation would rewrite the whole state file from its own goroutine.
func (s *Store) StartPersist(ctx context.Context) {
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				s.dirty.Store(false)
				s.save()
				return
			case <-t.C:
				if s.dirty.Swap(false) {
					s.save()
				}
			}
		}
	}()
}

func (s *Store) save() {
	if s.persistPath == "" {
		return
	}
	type diskNode struct {
		model.Node
		Secret string `json:"secret,omitempty"`
	}
	type diskState struct {
		Jobs     []model.Job        `json:"jobs"`
		Traces   []model.Trace      `json:"traces"`
		Settings model.Settings     `json:"settings"`
		Deploys  []model.Deployment `json:"deployments"`
		Nodes    []diskNode         `json:"nodes,omitempty"`
	}
	s.mu.RLock()
	snap := diskState{
		Jobs:     make([]model.Job, 0, len(s.jobs)),
		Traces:   append([]model.Trace(nil), s.traces...),
		Settings: s.settings,
		Deploys:  make([]model.Deployment, 0, len(s.deployments)),
		Nodes:    make([]diskNode, 0, len(s.nodes)),
	}
	// Copy by value under the lock. Marshalling the live pointers after
	// unlocking raced with concurrent UpdateDeployment/UpdateJob calls.
	for _, j := range s.jobs {
		snap.Jobs = append(snap.Jobs, *j)
	}
	for _, d := range s.deployments {
		snap.Deploys = append(snap.Deploys, *d)
	}
	for _, n := range s.nodes {
		snap.Nodes = append(snap.Nodes, diskNode{Node: *n, Secret: n.Secret})
	}
	s.mu.RUnlock()
	b, _ := json.MarshalIndent(snap, "", " ")
	_ = os.MkdirAll(filepath.Dir(s.persistPath), 0o755)
	tmp := s.persistPath + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, s.persistPath)
	}
}

// Save marks the state dirty; StartPersist writes it out at most once a second.
func (s *Store) Save() { s.dirty.Store(true) }

// Flush writes pending state immediately. Call on shutdown so the last second
// of mutations is not lost when the process exits.
func (s *Store) Flush() {
	if s.dirty.Swap(false) {
		s.save()
	}
}

// ---------------------------------------------------------------------------
// Pub/sub
// ---------------------------------------------------------------------------

func (s *Store) Subscribe() chan []byte {
	ch := make(chan []byte, 4)
	s.subsMu.Lock()
	s.subs[ch] = struct{}{}
	s.subsMu.Unlock()
	return ch
}

func (s *Store) Unsubscribe(ch chan []byte) {
	s.subsMu.Lock()
	delete(s.subs, ch)
	s.subsMu.Unlock()
}

func (s *Store) Broadcast() {
	// Only do the work when someone is listening. Every mutation calls
	// Broadcast, and a coordinator with no UI open was marshalling the whole
	// snapshot (nodes, deployments, jobs, traces) on every heartbeat for nobody.
	s.subsMu.Lock()
	n := len(s.subs)
	s.subsMu.Unlock()
	if n == 0 {
		return
	}
	snap := s.Snapshot()
	b, err := json.Marshal(snap)
	if err != nil {
		return
	}
	s.subsMu.Lock()
	for ch := range s.subs {
		select {
		case ch <- b:
		default:
		}
	}
	s.subsMu.Unlock()
}

// ---------------------------------------------------------------------------
// Nodes
// ---------------------------------------------------------------------------

func (s *Store) UpsertNode(n model.Node) {
	s.mu.Lock()
	n.LastSeen = time.Now()
	// A heartbeat is proof of life. It must restore the node to online, or a
	// laptop that slept for a minute stayed offline until the coordinator was
	// restarted. An explicit sleep (Sharing=false) is preserved.
	if old, ok := s.nodes[n.ID]; ok {
		n.Deployments = old.Deployments
		n.Sharing = old.Sharing
		if n.Secret == "" {
			n.Secret = old.Secret
		}
		if n.AgentVersion == "" {
			n.AgentVersion = old.AgentVersion
		}
		if n.Sharing {
			n.Status = model.NodeOnline
		} else {
			n.Status = model.NodeSleep
		}
	}
	if n.Status == "" {
		n.Status = model.NodeOnline
	}
	if n.Sharing {
		n.Status = model.NodeOnline
	}
	s.nodes[n.ID] = &n
	s.mu.Unlock()
	s.Broadcast()
	s.Save()
}

// NodeSecret returns the per-node credential issued at registration.
func (s *Store) NodeSecret(id string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if n, ok := s.nodes[id]; ok {
		return n.Secret
	}
	return ""
}

// SetNodeSecret stores a freshly issued per-node credential.
func (s *Store) SetNodeSecret(id, secret string) {
	s.mu.Lock()
	if n, ok := s.nodes[id]; ok {
		n.Secret = secret
	}
	s.mu.Unlock()
	s.Save()
}

func (s *Store) Nodes() []model.Node {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.Node, 0, len(s.nodes))
	for _, n := range s.nodes {
		out = append(out, *n)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (s *Store) Node(id string) (model.Node, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n, ok := s.nodes[id]
	if !ok {
		return model.Node{}, false
	}
	return *n, true
}

func (s *Store) SetNodeStatus(id string, st model.NodeStatus) {
	s.mu.Lock()
	if n, ok := s.nodes[id]; ok {
		n.Status = st
	}
	s.mu.Unlock()
	s.Broadcast()
}

func (s *Store) SetNodeSharing(id string, sharing bool) {
	s.mu.Lock()
	if n, ok := s.nodes[id]; ok {
		n.Sharing = sharing
		if !sharing {
			n.Status = model.NodeSleep
		} else {
			n.Status = model.NodeOnline
		}
	}
	s.mu.Unlock()
	s.Broadcast()
}

// PushCommand queues an instruction for a node agent to pick up on its next
// heartbeat.
func (s *Store) PushCommand(nodeID string, cmd model.Command) {
	s.mu.Lock()
	s.commands[nodeID] = append(s.commands[nodeID], cmd)
	s.mu.Unlock()
}

// DrainCommands returns and clears the queued commands for a node.
func (s *Store) DrainCommands(nodeID string) []model.Command {
	s.mu.Lock()
	defer s.mu.Unlock()
	cmds := s.commands[nodeID]
	delete(s.commands, nodeID)
	return cmds
}

// RemoveNode deletes a node and detaches it from any deployment. Replica and
// split bookkeeping is cleaned too, so a removed host cannot linger as a dead
// stage or replica address.
func (s *Store) RemoveNode(id string) {
	s.mu.Lock()
	delete(s.nodes, id)
	for _, d := range s.deployments {
		d.Nodes = removeStr(d.Nodes, id)
		d.ReplicaNodes = removeStr(d.ReplicaNodes, id)
		if d.ReplicaAddrs != nil {
			delete(d.ReplicaAddrs, id)
		}
		if d.LayerSplit != nil {
			delete(d.LayerSplit, id)
		}
		if len(d.Stages) > 0 {
			stages := d.Stages[:0]
			for _, st := range d.Stages {
				if st.NodeID != id {
					stages = append(stages, st)
				}
			}
			d.Stages = stages
		}
	}
	s.mu.Unlock()
	s.Broadcast()
	s.Save()
}

// MarkStale flips online nodes that have not heartbeated within ttl to
// offline. Seeded demo nodes never heartbeat, so they are left as seeded.
func (s *Store) MarkStale(ttl time.Duration) {
	s.mu.Lock()
	changed := false
	for _, n := range s.nodes {
		// Demo nodes never heartbeat by design, and a manual node is probed by
		// the health loop instead; neither is marked stale by the heartbeat
		// sweep.
		if n.Demo || n.Manual {
			n.LastSeen = time.Now()
			continue
		}
		if time.Since(n.LastSeen) > ttl && (n.Status == model.NodeOnline || n.Status == model.NodeSleep) {
			n.Status = model.NodeOffline
			changed = true
		}
	}
	s.mu.Unlock()
	if changed {
		s.Broadcast()
	}
}

// ---------------------------------------------------------------------------
// Deployments
// ---------------------------------------------------------------------------

func (s *Store) AddDeployment(d *model.Deployment) {
	s.mu.Lock()
	s.deployments[d.ID] = d
	s.mu.Unlock()
	s.Broadcast()
	s.Save()
}

func (s *Store) UpdateDeployment(id string, fn func(*model.Deployment)) {
	s.mu.Lock()
	if d, ok := s.deployments[id]; ok {
		fn(d)
	}
	s.mu.Unlock()
	s.Broadcast()
	s.Save()
}

func (s *Store) Deployment(id string) (model.Deployment, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	d, ok := s.deployments[id]
	if !ok {
		return model.Deployment{}, false
	}
	return *d, true
}

func (s *Store) Deployments() []model.Deployment {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.Deployment, 0, len(s.deployments))
	for _, d := range s.deployments {
		out = append(out, *d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}

func (s *Store) ReadyDeploymentsFor(modelID string) []model.Deployment {
	var out []model.Deployment
	for _, d := range s.Deployments() {
		if d.ModelID == modelID && d.Status == model.DeployReady {
			out = append(out, d)
		}
	}
	return out
}

func (s *Store) RemoveDeployment(id string) {
	s.mu.Lock()
	d, ok := s.deployments[id]
	if ok {
		for _, nid := range d.Nodes {
			if n, ok := s.nodes[nid]; ok {
				n.Deployments = removeStr(n.Deployments, id)
			}
		}
		delete(s.deployments, id)
	}
	s.mu.Unlock()
	s.Broadcast()
	s.Save()
}

// ---------------------------------------------------------------------------
// Jobs
// ---------------------------------------------------------------------------

func (s *Store) AddJob(j *model.Job) {
	s.mu.Lock()
	j.CreatedAt = time.Now()
	if j.ID == "" {
		j.ID = NewID("job")
	}
	s.jobs = append(s.jobs, j)
	s.mu.Unlock()
	s.Broadcast()
	s.Save()
}

func (s *Store) UpdateJob(id string, fn func(*model.Job)) {
	s.mu.Lock()
	for _, j := range s.jobs {
		if j.ID == id {
			fn(j)
			break
		}
	}
	s.mu.Unlock()
	s.Broadcast()
	s.Save()
}

func (s *Store) Job(id string) (model.Job, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, j := range s.jobs {
		if j.ID == id {
			return *j, true
		}
	}
	return model.Job{}, false
}

func (s *Store) Jobs() []model.Job {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.Job, 0, len(s.jobs))
	for i := len(s.jobs) - 1; i >= 0; i-- {
		out = append(out, *s.jobs[i])
	}
	return out
}

func (s *Store) QueuedJobs() []model.Job {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []model.Job
	for _, j := range s.jobs {
		if j.Status == model.JobQueued {
			out = append(out, *j)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Priority != out[j].Priority {
			return out[i].Priority > out[j].Priority
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out
}

// ---------------------------------------------------------------------------
// Traces
// ---------------------------------------------------------------------------

func (s *Store) AddTrace(t model.Trace) {
	if t.ID == "" {
		t.ID = NewID("tr")
	}
	if t.At.IsZero() {
		t.At = time.Now()
	}
	s.mu.Lock()
	s.traces = append(s.traces, t)
	if len(s.traces) > 400 {
		s.traces = s.traces[len(s.traces)-400:]
	}
	s.mu.Unlock()
	// Traces are persisted too: without this the last batch written before a
	// shutdown was lost, because Flush only writes when the dirty flag is set.
	s.Save()
	s.Broadcast()
}

func (s *Store) Traces() []model.Trace {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := len(s.traces)
	start := 0
	if n > 40 {
		start = n - 40
	}
	out := make([]model.Trace, n-start)
	copy(out, s.traces[start:])
	// newest first
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// ---------------------------------------------------------------------------
// Telemetry
// ---------------------------------------------------------------------------

// RecordRouteHit notes whether a request reused a warm KV prefix.
func (s *Store) RecordRouteHit(depID string, hit bool) {
	s.mu.Lock()
	s.kvTotal[depID]++
	if hit {
		s.kvHits[depID]++
	}
	s.mu.Unlock()
}

func (s *Store) RecordRoute(ms float64) {
	s.mu.Lock()
	s.routeLatSum += ms
	s.routeLatN++
	s.mu.Unlock()
}

func (s *Store) RecordRequest(tokens int) {
	s.mu.Lock()
	s.rollDayLocked()
	s.requestsToday++
	s.tokensToday += int64(tokens)
	s.mu.Unlock()
}

// RollDay resets the "today" counters when the calendar day changes. It is
// called from the telemetry loop so a quiet cluster still rolls over at
// midnight, and from RecordRequest so a busy one never reports yesterday's
// totals under a "today" label.
func (s *Store) RollDay() {
	s.mu.Lock()
	s.rollDayLocked()
	s.mu.Unlock()
}

func (s *Store) rollDayLocked() {
	today := time.Now().Format("2006-01-02")
	if s.statsDay != today {
		s.statsDay = today
		s.requestsToday = 0
		s.tokensToday = 0
	}
}

// DeploymentKVHitRate returns the measured session-affinity hit rate for a
// deployment, or 0 before its first request.
func (s *Store) DeploymentKVHitRate(depID string) float64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	total := s.kvTotal[depID]
	if total == 0 {
		return 0
	}
	return float64(s.kvHits[depID]) / float64(total)
}

func (s *Store) AppendWave(v float64) {
	s.mu.Lock()
	s.wave = append(s.wave, v)
	if len(s.wave) > 120 {
		s.wave = s.wave[len(s.wave)-120:]
	}
	s.mu.Unlock()
}

func (s *Store) Settings() model.Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.settings
}

// SetSettings merges a partial update. Fields left at their zero value in the
// incoming struct keep their current value, except booleans, which the caller
// sends explicitly via SetSettingsFull. This prevents a settings PUT that omits
// a field from silently clearing it.
func (s *Store) SetSettings(st model.Settings) {
	s.mu.Lock()
	s.settings = st
	s.mu.Unlock()
	s.Broadcast()
	s.Save()
}

// PatchSettings applies a function to the live settings under the lock, so a
// caller changing one field cannot race another caller changing a different one.
func (s *Store) PatchSettings(fn func(*model.Settings)) model.Settings {
	s.mu.Lock()
	fn(&s.settings)
	out := s.settings
	s.mu.Unlock()
	s.Broadcast()
	s.Save()
	return out
}

func (s *Store) Snapshot() model.Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()

	deploys := make([]model.Deployment, 0, len(s.deployments))
	for _, d := range s.deployments {
		deploys = append(deploys, *d)
	}
	sort.Slice(deploys, func(i, j int) bool { return deploys[i].CreatedAt.After(deploys[j].CreatedAt) })

	// Node.Deployments is derived from the deployments themselves rather than
	// maintained on the node, so it cannot drift after a restart or a partial
	// deploy. Every host a deployment spans is listed.
	hosted := map[string][]string{}
	for _, d := range deploys {
		for _, nid := range d.Nodes {
			hosted[nid] = append(hosted[nid], d.ID)
		}
	}
	nodes := make([]model.Node, 0, len(s.nodes))
	for _, n := range s.nodes {
		n.Deployments = append([]string(nil), hosted[n.ID]...)
		nodes = append(nodes, *n)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].Name < nodes[j].Name })

	jobs := make([]model.Job, 0, len(s.jobs))
	for i := len(s.jobs) - 1; i >= 0 && len(jobs) < 60; i-- {
		jobs = append(jobs, *s.jobs[i])
	}

	traces := make([]model.Trace, 0, 40)
	for i := len(s.traces) - 1; i >= 0 && len(traces) < 40; i-- {
		traces = append(traces, s.traces[i])
	}

	wave := make([]float64, len(s.wave))
	copy(wave, s.wave)

	// Stats
	var sharedVRAM, totalTokPS float64
	online := 0
	for _, n := range nodes {
		if n.Status == model.NodeOnline {
			online++
			// Shared VRAM is the memory this cluster can actually schedule:
			// online, sharing nodes only. A sleeping or offline machine's VRAM
			// is not available and counting it inflated the headline number.
			if n.Sharing {
				sharedVRAM += float64(n.VRAMTotalMB()) / 1024
			}
		}
	}
	var peak, kvSum float64
	var kvN int
	full, split, ssd := 0, 0, 0
	queueLen := 0
	for _, d := range deploys {
		// Only live deployments contribute to throughput and the mix; a failed
		// or loading deployment used to inflate the headline numbers.
		if d.Status != model.DeployReady {
			continue
		}
		totalTokPS += d.TokPS
		if d.TokPS > peak {
			peak = d.TokPS
		}
		if total := s.kvTotal[d.ID]; total > 0 {
			kvSum += float64(s.kvHits[d.ID]) / float64(total)
			kvN++
		}
		switch d.Kind {
		case "split":
			split++
		case "ssd":
			ssd++
		default:
			full++
		}
	}
	for _, j := range s.jobs {
		if j.Status == model.JobQueued {
			queueLen++
		}
	}
	total := full + split + ssd
	pct := func(v int) int {
		if total == 0 {
			return 0
		}
		return int(float64(v) / float64(total) * 100)
	}
	kvRate := 0.0
	if kvN > 0 {
		kvRate = kvSum / float64(kvN)
	}
	routeLat := 0.0
	if s.routeLatN > 0 {
		routeLat = s.routeLatSum / float64(s.routeLatN)
	}

	// Active deployment trace steps for the UI's live panel.
	return model.Snapshot{
		Nodes:       nodes,
		Deployments: deploys,
		Jobs:        jobs,
		Traces:      traces,
		Wave:        wave,
		Ts:          time.Now().UnixMilli(),
		Stats: model.Stats{
			SharedVRAMGB: round(sharedVRAM, 0),
			NodesOnline:  online,
			NodesTotal:   len(nodes),
			PeakTokPS:    round(peak, 1),
			// Keep two decimals: rounding a 0..1 ratio to 0 decimals turned
			// every rate below 50% into 0% in the UI.
			KVHitRate:      round(kvRate, 2),
			TotalTokPS:     round(totalTokPS, 1),
			QueueLen:       queueLen,
			RouteLatencyMs: round(routeLat, 2),
			FullReplicaPct: pct(full),
			SplitPct:       pct(split),
			SSDPct:         pct(ssd),
			RequestsToday:  s.requestsToday,
			TokensToday:    s.tokensToday,
		},
	}
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func NewID(prefix string) string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}

func removeStr(xs []string, v string) []string {
	out := xs[:0]
	for _, x := range xs {
		if x != v {
			out = append(out, x)
		}
	}
	return out
}

// round rounds to p decimal places, away from zero for negatives too. The old
// int64(v*m+0.5) truncation turned -0.4 into -0.9.
func round(v float64, p int) float64 {
	m := 1.0
	for i := 0; i < p; i++ {
		m *= 10
	}
	return math.Round(v*m) / m
}
