package agent

// Agent beacon.
//
// Discovery lets a new machine find the coordinator. The dashboard needs the
// mirror image: a coordinator should see the machines around it, so a
// first-time user is not staring at an empty stage. Every agent therefore
// broadcasts a small JSON beacon on the discovery port, and the coordinator's
// discovery listener records it (see internal/api/scan.go).
//
// The beacon carries only what the dashboard shows before connecting: host
// name, OS, cores, memory and the first GPU. It does not require a token and
// reveals nothing an ARP scan would not.

import (
	"encoding/json"
	"net"
	"runtime"
	"time"

	"github.com/seramys/lanhive/server/internal/model"
)

// beaconKind marks the packet so the coordinator does not mistake it for a
// discovery probe.
const beaconKind = "lanhive-agent"

// BeaconPayload is the JSON body agents broadcast.
type BeaconPayload struct {
	Kind       string      `json:"kind"`
	Name       string      `json:"name"`
	Host       string      `json:"host"`
	OS         string      `json:"os"`
	Arch       string      `json:"arch"`
	CPUCores   int         `json:"cpuCores"`
	RAMTotalMB int         `json:"ramTotalMb"`
	GPUs       []beaconGPU `json:"gpus,omitempty"`
	Engine     string      `json:"engine"`
	Joined     bool        `json:"joined"`
}

type beaconGPU struct {
	Name   string `json:"name"`
	VRAMMB int    `json:"vramMB"`
}

// startBeacon broadcasts the node's beacon every interval until stop is
// closed. A nil stop channel means "run until the process exits".
func (a *Agent) startBeacon(nodeName string, joined func() bool, stop <-chan struct{}) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
	if err != nil {
		return
	}
	targets := broadcastTargets()

	send := func() {
		n := a.beaconProbe()
		p := BeaconPayload{
			Kind:       beaconKind,
			Name:       nodeName,
			Host:       n.Host,
			OS:         n.OS,
			Arch:       n.Arch,
			CPUCores:   n.CPUCores,
			RAMTotalMB: n.RAMTotalMB,
			Engine:     a.cfg.Engine,
			Joined:     joined(),
		}
		for _, g := range n.GPUs {
			p.GPUs = append(p.GPUs, beaconGPU{Name: g.Name, VRAMMB: g.VRAMTotalMB})
		}
		b, err := json.Marshal(p)
		if err != nil {
			return
		}
		for _, t := range targets {
			// A broadcast to an unreachable subnet (a stale Hyper-V or Docker
			// adapter, a VPN that is up but dead) can block the send for as
			// long as the OS retries. The deadline keeps one bad adapter from
			// stalling the beacon and, with it, the whole agent startup.
			_ = conn.SetWriteDeadline(time.Now().Add(300 * time.Millisecond))
			_, _ = conn.WriteToUDP(b, t)
		}
	}

	go func() {
		defer conn.Close()
		// Announce at once so a dashboard opened right after launch sees us.
		send()
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				send()
			}
		}
	}()
}

// beaconProbe gathers the facts a beacon carries.
//
// It is deliberately cheaper than probe(): no GPU tool is run and no disk
// scan happens. The beacon is broadcast every ten seconds and its job is to
// put a name on the LAN, not to be a full telemetry sample.
func (a *Agent) beaconProbe() model.Node {
	if a.cpu == "" {
		a.cpu = cpuModel()
	}
	total, used := memInfo()
	return model.Node{
		Name:       hostname(),
		Host:       lanAddr(),
		OS:         runtime.GOOS,
		Arch:       runtime.GOARCH,
		CPUCores:   runtime.NumCPU(),
		RAMTotalMB: total,
		RAMUsedMB:  used,
	}
}
