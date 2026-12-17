package api

// Device enrolment: the endpoints a new machine needs to join the cluster.
//
// Flow:
//   1. The coordinator answers UDP discovery probes on every local subnet.
//   2. A new device runs `lanhive-agent -discover`. It broadcasts a probe;
//      any coordinator on the same subnet replies with its address and token.
//   3. The agent registers with /api/nodes/register, presenting the token.
//   4. Once registered it heartbeats and the node appears in the UI.
//
// The token is short and shareable on purpose: this is a trusted LAN, and the
// goal is "run one command on the new machine", not enterprise SSO.

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/seramys/lanhive/server/internal/model"
)

// DiscoveryPort is the UDP port coordinators answer discovery probes on.
const DiscoveryPort = 47823

const probePrefix = "LANHIVE_DISCOVER"

type EnrollInfo struct {
	Name        string `json:"name"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Token       string `json:"token"`
	Version     string `json:"version"`
	Coordinator string `json:"coordinator"`
	// Addresses lists every LAN address this coordinator has, so a sender that
	// received a reply from an unreachable adapter can try another one.
	Addresses []string `json:"addresses,omitempty"`
}

// localIPv4s returns every non-loopback IPv4 address on this machine.
func localIPv4s() []string {
	var out []string
	ifaces, err := net.Interfaces()
	if err != nil {
		return out
	}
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
	return out
}

// preferredIPv4 picks the address most likely to be the real LAN one.
//
// It used to dial 8.8.8.8, which blocks for minutes behind a firewall that
// drops the packet, and this runs on the enrolment page. Enumerating adapters
// is local and gives the same answer.
func preferredIPv4() string {
	for _, ip := range localIPv4s() {
		if p := net.ParseIP(ip); p != nil && p.IsPrivate() {
			return ip
		}
	}
	if ips := localIPv4s(); len(ips) > 0 {
		return ips[0]
	}
	return ""
}

// ensureEnrollToken creates a short join token the first time it is needed.
func (s *Server) ensureEnrollToken() string {
	st := s.Store.Settings()
	if st.EnrollToken != "" {
		return st.EnrollToken
	}
	// Six characters from an unambiguous alphabet: easy to read out loud.
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	raw := make([]byte, 6)
	if _, err := rand.Read(raw); err != nil {
		n := time.Now().UnixNano()
		for i := range raw {
			raw[i] = byte(n >> (8 * i))
		}
	}
	out := make([]byte, 6)
	for i, v := range raw {
		out[i] = alphabet[int(v)%len(alphabet)]
	}
	st.EnrollToken = string(out)
	s.Store.SetSettings(st)
	return st.EnrollToken
}

// handleEnrollInfo serves the join details to any device on the LAN.
func (s *Server) handleEnrollInfo(w http.ResponseWriter, r *http.Request) {
	host := preferredIPv4()
	port := 0
	if _, p, err := net.SplitHostPort(r.Host); err == nil {
		fmt.Sscanf(p, "%d", &port)
	}
	writeJSON(w, 200, EnrollInfo{
		Name:        "Lanhive",
		Host:        host,
		Port:        port,
		Token:       s.ensureEnrollToken(),
		Version:     "1.0",
		Coordinator: fmt.Sprintf("http://%s:%d", host, port),
		Addresses:   localIPv4s(),
	})
}

// EnrollToken exposes the join token to the desktop shell, which joins the
// machine it runs on to its own cluster as the first device.
func (s *Server) EnrollToken() string { return s.ensureEnrollToken() }

// handleRotateToken invalidates the current join token.
func (s *Server) handleRotateToken(w http.ResponseWriter, r *http.Request) {
	st := s.Store.Settings()
	st.EnrollToken = ""
	s.Store.SetSettings(st)
	token := s.ensureEnrollToken()
	s.Store.AddTrace(model.Trace{
		Kind: "node", Title: "节点加入令牌已轮换",
		Detail: "旧令牌立即失效，已接入的节点不受影响", Status: "done",
	})
	writeJSON(w, 200, map[string]any{"token": token})
}

// handleNetworks lists the LAN addresses the coordinator is reachable on, for
// the "add device" panel.
func (s *Server) handleNetworks(w http.ResponseWriter, r *http.Request) {
	port := 0
	if _, p, err := net.SplitHostPort(r.Host); err == nil {
		fmt.Sscanf(p, "%d", &port)
	}
	preferred := preferredIPv4()
	ips := localIPv4s()
	ordered := make([]string, 0, len(ips))
	if preferred != "" {
		ordered = append(ordered, preferred)
	}
	for _, ip := range ips {
		if ip != preferred {
			ordered = append(ordered, ip)
		}
	}
	addrs := make([]string, 0, len(ordered))
	for _, ip := range ordered {
		addrs = append(addrs, fmt.Sprintf("%s:%d", ip, port))
	}
	writeJSON(w, 200, map[string]any{
		"addresses": addrs,
		"token":     s.ensureEnrollToken(),
		// The access token is what a LAN client must present. It is shown here
		// so the user can hand it to a browser on another machine without
		// hunting through the settings page.
		"accessToken": s.authToken(),
		"port":        port,
	})
}

// listenShared binds a UDP socket with SO_REUSEADDR, so a desktop app and a
// separately installed coordinator can both listen on the discovery port.
func listenShared(host string, port int) (*net.UDPConn, error) {
	lc := net.ListenConfig{Control: func(network, address string, c syscall.RawConn) error {
		var serr error
		err := c.Control(func(fd uintptr) {
			serr = setReuseAddr(fd)
		})
		if err != nil {
			return err
		}
		return serr
	}}
	pc, err := lc.ListenPacket(context.Background(), "udp4", net.JoinHostPort(host, fmt.Sprintf("%d", port)))
	if err != nil {
		return nil, err
	}
	return pc.(*net.UDPConn), nil
}

func containsStr(xs []string, v string) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

// ServeDiscovery answers UDP probes on every local interface. Binding each
// interface explicitly matters: a socket on 0.0.0.0 may reply from the wrong
// NIC on a multi-homed machine, and the sender never sees the answer.
func (s *Server) ServeDiscovery(httpPort int) error {
	var mu sync.Mutex
	var conns []*net.UDPConn

	binds := map[string]bool{"0.0.0.0": true}
	for _, ip := range localIPv4s() {
		binds[ip] = true
	}
	// Iterate in a fixed order: a map ranged randomly made the set of bound
	// interfaces differ between launches, and on Windows binding 0.0.0.0 and a
	// specific address on the same port can conflict, so which NICs got the
	// listener was not reproducible.
	order := make([]string, 0, len(binds))
	order = append(order, "0.0.0.0")
	for _, ip := range localIPv4s() {
		if ip != "0.0.0.0" && !containsStr(order, ip) {
			order = append(order, ip)
		}
	}
	for _, host := range order {
		conn, err := listenShared(host, DiscoveryPort)
		if err != nil {
			continue // already bound by this process on another address
		}
		mu.Lock()
		conns = append(conns, conn)
		mu.Unlock()

		go func(c *net.UDPConn) {
			buf := make([]byte, 512)
			for {
				n, from, err := c.ReadFromUDP(buf)
				if err != nil {
					return
				}
				// Agents also broadcast here so the dashboard can list machines
				// that have not joined yet; those packets are not probes.
				if noteBeacon(buf[:n], from.IP) {
					continue
				}
				if !strings.HasPrefix(string(buf[:n]), probePrefix) {
					continue
				}
				// Answer with the address the probe arrived on, so the sender
				// gets a route that works from its side.
				replyHost := c.LocalAddr().(*net.UDPAddr).IP.String()
				if replyHost == "0.0.0.0" {
					replyHost = preferredIPv4()
				}
				info := EnrollInfo{
					Name:        "Lanhive",
					Host:        replyHost,
					Port:        httpPort,
					Token:       s.ensureEnrollToken(),
					Version:     "1.0",
					Coordinator: fmt.Sprintf("http://%s:%d", replyHost, httpPort),
					Addresses:   localIPv4s(),
				}
				b, _ := json.Marshal(info)
				_, _ = c.WriteToUDP(b, from)
			}
		}(conn)
	}

	if len(conns) == 0 {
		return fmt.Errorf("发现服务无法监听 UDP %d（端口可能被占用）", DiscoveryPort)
	}
	return nil
}
