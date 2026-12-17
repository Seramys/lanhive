package api

// LAN scan: the coordinator looks for Lanhive agents that are running on the
// same subnet but have not joined this cluster yet.
//
// Discovery (discover.go) runs the other way round: a new agent broadcasts a
// UDP probe and the coordinator answers. That only helps a machine that knows
// to run the agent in the first place. The dashboard needs the opposite: list
// what is already out there so a first-time user sees the machines around them
// and decides which ones to connect.
//
// Agents announce themselves on DiscoveryPort with a small JSON beacon. A scan
// listens for those beacons for a moment, so a machine that is idle (not
// broadcasting at that instant) still shows up as long as it beacons
// periodically. See the beacon in internal/agent.

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/seramys/lanhive/server/internal/agent"
	"github.com/seramys/lanhive/server/internal/model"
)

// AgentBeacon is what a running agent broadcasts so coordinators can list it.
type AgentBeacon struct {
	Kind     string `json:"kind"` // "lanhive-agent"
	Name     string `json:"name"`
	Host     string `json:"host"`
	OS       string `json:"os"`
	Arch     string `json:"arch"`
	CPUCores int    `json:"cpuCores"`
	GPUs     []struct {
		Name   string `json:"name"`
		VRAMMB int    `json:"vramMB"`
	} `json:"gpus"`
	RAMTotalMB int    `json:"ramTotalMb"`
	Engine     string `json:"engine"`
	Port       int    `json:"port"`
	Joined     bool   `json:"joined"`
}

// DiscoveredAgent is one row the dashboard shows under "found on your LAN".
type DiscoveredAgent struct {
	Host       string  `json:"host"`
	Name       string  `json:"name"`
	OS         string  `json:"os"`
	Arch       string  `json:"arch"`
	CPUCores   int     `json:"cpuCores"`
	RAMTotalMB int     `json:"ramTotalMb"`
	GPUName    string  `json:"gpuName"`
	VRAMGB     float64 `json:"vramGb"`
	Engine     string  `json:"engine"`
	Joined     bool    `json:"joined"`
	LastSeen   int64   `json:"lastSeen"` // unix seconds
}

// scanState keeps the most recent beacon per host so a scan that starts a
// moment after a beacon still reports the machine.
type scanState struct {
	mu   sync.Mutex
	seen map[string]DiscoveredAgent
}

var lanScan scanState

func init() { lanScan.seen = map[string]DiscoveredAgent{} }

// recordBeacon stores one beacon, keyed by its source address.
func (s *scanState) record(b AgentBeacon, from net.IP) {
	host := from.String()
	if b.Host != "" {
		host = b.Host
	}
	row := DiscoveredAgent{
		Host:       host,
		Name:       b.Name,
		OS:         b.OS,
		Arch:       b.Arch,
		CPUCores:   b.CPUCores,
		RAMTotalMB: b.RAMTotalMB,
		Engine:     b.Engine,
		Joined:     b.Joined,
		LastSeen:   time.Now().Unix(),
	}
	if len(b.GPUs) > 0 {
		row.GPUName = b.GPUs[0].Name
		for _, g := range b.GPUs {
			row.VRAMGB += float64(g.VRAMMB) / 1024
		}
	}
	s.mu.Lock()
	s.seen[host] = row
	s.mu.Unlock()
}

// snapshot returns the machines seen within ttl.
func (s *scanState) snapshot(ttl time.Duration) []DiscoveredAgent {
	cutoff := time.Now().Add(-ttl).Unix()
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]DiscoveredAgent, 0, len(s.seen))
	for host, row := range s.seen {
		if row.LastSeen < cutoff {
			delete(s.seen, host)
			continue
		}
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// handleScanConnect invites one machine on the LAN to join this cluster.
//
// The user clicks "连接" on a discovered device instead of copying a command
// onto it. The agent on that machine is already listening for invites, so it
// joins on its own and appears in the stage moments later.
func (s *Server) handleScanConnect(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Host string `json:"host"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Host == "" {
		writeErr(w, 400, errMissingHost)
		return
	}
	host := body.Host
	port := 0
	if _, p, err := net.SplitHostPort(r.Host); err == nil {
		fmt.Sscanf(p, "%d", &port)
	}
	if port == 0 {
		writeErr(w, 400, errMissingHost)
		return
	}
	// Invite with the address this machine can reach us on, not 127.0.0.1.
	coordinator := fmt.Sprintf("http://%s:%d", preferredIPv4(), port)
	if err := agent.SendInvite(host, coordinator, s.ensureEnrollToken()); err != nil {
		writeErr(w, 500, err)
		return
	}
	s.Store.AddTrace(model.Trace{
		Kind: "node", Title: "已发送接入邀请",
		Detail: host, Status: "active",
	})
	writeJSON(w, 200, map[string]any{"ok": true, "host": host})
}

var errMissingHost = fmt.Errorf("缺少设备地址")

// handleScan lists agents seen on the LAN, joined or not.
func (s *Server) handleScan(w http.ResponseWriter, r *http.Request) {
	ttl := 30 * time.Second
	if v := r.URL.Query().Get("ttl"); v != "" {
		if d, err := time.ParseDuration(v + "s"); err == nil && d > 0 {
			ttl = d
		}
	}
	writeJSON(w, 200, map[string]any{"agents": lanScan.snapshot(ttl)})
}

// noteBeacon records an agent beacon if the packet is one. The discovery
// listener already owns UDP :DiscoveryPort (a second bind of the same port
// fails on Windows), so it hands every packet here and this reports whether it
// consumed it.
func noteBeacon(data []byte, from net.IP) bool {
	if len(data) == 0 || data[0] != '{' {
		return false
	}
	var b AgentBeacon
	if json.Unmarshal(data, &b) != nil || b.Kind != "lanhive-agent" {
		return false
	}
	lanScan.record(b, from)
	return true
}
