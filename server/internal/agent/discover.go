package agent

// LAN discovery. A new device should not need to be told the coordinator's IP:
// it broadcasts a probe on every local subnet and the coordinator answers with
// its address, port and join token.

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"time"
)

// DiscoveryPort must match the coordinator's UDP listener.
const DiscoveryPort = 47823

const probe = "LANHIVE_DISCOVER v1"

// EnrollInfo mirrors the coordinator's /api/enroll/info payload.
type EnrollInfo struct {
	Name        string `json:"name"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Token       string `json:"token"`
	Version     string `json:"version"`
	Coordinator string `json:"coordinator"`
	// Addresses is every LAN address the coordinator believes it has. The
	// packet's source address is the one provably reachable from here, but a
	// multi-homed machine (Hyper-V, WSL, Docker, VPN) can reply from an
	// adapter that the sender cannot route to, so the coordinator also sends
	// the full list and the agent picks one it can actually connect to.
	Addresses []string `json:"addresses,omitempty"`
}

// reachable reports whether a coordinator answers its health endpoint quickly.
func reachable(url string) bool {
	client := &http.Client{Timeout: 1500 * time.Millisecond}
	resp, err := client.Get(url)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 200
}

// broadcastTargets returns the directed broadcast address of every active
// IPv4 subnet. A single machine commonly has several (Wi-Fi, Ethernet,
// Hyper-V, Docker); broadcasting on only the default route misses the rest.
func broadcastTargets() []*net.UDPAddr {
	var out []*net.UDPAddr
	ifaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	seen := map[string]bool{}
	for _, ifi := range ifaces {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifi.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipnet, ok := a.(*net.IPNet)
			if !ok || ipnet.IP.To4() == nil {
				continue
			}
			ip := ipnet.IP.To4()
			mask := net.IP(ipnet.Mask).To4()
			if mask == nil {
				continue
			}
			bcast := make(net.IP, 4)
			for i := 0; i < 4; i++ {
				bcast[i] = ip[i] | ^mask[i]
			}
			key := bcast.String()
			if seen[key] || bcast.IsUnspecified() {
				continue
			}
			seen[key] = true
			out = append(out, &net.UDPAddr{IP: bcast, Port: DiscoveryPort})
		}
	}
	// The global broadcast is a last resort for networks that filter directed
	// broadcasts.
	out = append(out, &net.UDPAddr{IP: net.IPv4bcast, Port: DiscoveryPort})
	return out
}

// Discover probes every local subnet and returns the first coordinator reply.
func Discover(timeout time.Duration) (EnrollInfo, error) {
	if timeout <= 0 {
		timeout = 3 * time.Second
	}

	// One socket, bound to an ephemeral port, used for both send and receive.
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
	if err != nil {
		return EnrollInfo{}, fmt.Errorf("无法创建发现套接字: %w", err)
	}
	defer conn.Close()

	targets := broadcastTargets()
	for _, t := range targets {
		_, _ = conn.WriteToUDP([]byte(probe), t)
	}

	deadline := time.Now().Add(timeout)
	_ = conn.SetReadDeadline(deadline)
	buf := make([]byte, 1024)
	for {
		n, from, err := conn.ReadFromUDP(buf)
		if err != nil {
			return EnrollInfo{}, fmt.Errorf(
				"同一网段没有找到 Lanhive 协调器（已探测 %d 个网段，等待 %s）",
				len(targets), timeout)
		}
		var info EnrollInfo
		if json.Unmarshal(buf[:n], &info) != nil || info.Port == 0 {
			continue
		}
		// The packet's source address is the one provably reachable from here,
		// so try it first; then try the coordinator's other addresses in case
		// the reply came from an adapter this machine cannot route to.
		candidates := []string{from.IP.String()}
		for _, a := range info.Addresses {
			if a != "" && a != from.IP.String() {
				candidates = append(candidates, a)
			}
		}
		for _, host := range candidates {
			base := fmt.Sprintf("http://%s:%d", host, info.Port)
			if reachable(base + "/api/health") {
				info.Host = host
				info.Coordinator = base
				return info, nil
			}
		}
		// Nothing answered: fall back to the source address rather than
		// failing, so the error the user sees names a real address.
		info.Host = from.IP.String()
		info.Coordinator = fmt.Sprintf("http://%s:%d", info.Host, info.Port)
		return info, nil
	}
}
