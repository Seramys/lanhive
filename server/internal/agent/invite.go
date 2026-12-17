package agent

// Invites.
//
// A dashboard lists the machines it can see (see beacon.go). When the user
// clicks "连接" on one of them, the coordinator sends a UDP invite to that
// machine; its agent is already listening, so it joins without the user typing
// anything. This replaces the old "copy this command onto the other PC" step
// for machines that are already running Lanhive.
//
// Wire format: JSON on UDP InvitePort.
//   {"kind":"lanhive-invite","coordinator":"http://192.168.1.5:53350","token":"ABC123"}

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// InvitePort is where agents listen for a coordinator's invitation.
const InvitePort = 47824

const inviteKind = "lanhive-invite"

// Invite is the coordinator's invitation payload.
type Invite struct {
	Kind        string `json:"kind"`
	Coordinator string `json:"coordinator"`
	Token       string `json:"token"`
}

// ListenInvites answers coordinator invitations on InvitePort and calls onJoin
// for each one. It blocks; run it in a goroutine.
//
// The socket is bound with SO_REUSEADDR (see listenSharedUDP) so that a
// desktop app and a separately installed agent on the same machine can both
// receive invitations instead of the second one failing to start.
func ListenInvites(onJoin func(Invite)) error {
	return ListenInvitesWith(InvitePolicy{Accept: true}, onJoin)
}

// InvitePolicy decides which invitations an agent accepts.
//
// An invitation is an unauthenticated UDP datagram, so without a check any
// machine on the LAN could pull this agent into its own cluster, read its
// hardware and push load commands at it. Before joining, the agent now asks the
// coordinator's own /api/enroll/info for the join token and requires it to
// match the one in the invitation: a spoofed packet naming a token the
// coordinator does not hold is rejected, and the join is logged.
type InvitePolicy struct {
	// Accept is false when the operator started the agent with -no-invites.
	Accept bool
	// Verify, when non-nil, confirms the coordinator actually holds the token.
	Verify func(coordinator, token string) bool
	// Log receives accepted and rejected invitations.
	Log func(format string, args ...any)
}

// ListenInvitesWith is ListenInvites with an explicit policy.
func ListenInvitesWith(policy InvitePolicy, onJoin func(Invite)) error {
	conn, err := listenSharedUDP(InvitePort)
	if err != nil {
		return err
	}
	defer conn.Close()

	logf := policy.Log
	if logf == nil {
		logf = func(string, ...any) {}
	}

	buf := make([]byte, 1024)
	for {
		n, from, err := conn.ReadFromUDP(buf)
		if err != nil {
			return err
		}
		var inv Invite
		if json.Unmarshal(buf[:n], &inv) != nil || inv.Kind != inviteKind || inv.Coordinator == "" {
			continue
		}
		if !policy.Accept {
			logf("拒绝来自 %s 的邀请：已禁用邀请 (-no-invites)", from)
			continue
		}
		// Only private LAN addresses may invite. A public address is either a
		// misconfiguration or an attempt to join this machine to a remote pool.
		if ip := from.IP; ip == nil || !(ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()) {
			logf("拒绝来自 %s 的邀请：非局域网地址", from)
			continue
		}
		if policy.Verify != nil && !policy.Verify(inv.Coordinator, inv.Token) {
			logf("拒绝来自 %s 的邀请：协调器未通过令牌校验", inv.Coordinator)
			continue
		}
		logf("接受来自 %s 的邀请", inv.Coordinator)
		onJoin(inv)
	}
}

// VerifyInvite asks a coordinator for its enrolment info and compares the join
// token. It is the default policy check.
func VerifyInvite(coordinator, token string) bool {
	client := &http.Client{Timeout: 3 * time.Second}
	req, err := http.NewRequest("GET", strings.TrimRight(coordinator, "/")+"/api/enroll/info", nil)
	if err != nil {
		return false
	}
	// The coordinator requires a credential once an access token exists, and
	// the desktop app always generates one. Without presenting the join token
	// here this call got 401 and every invitation was silently rejected.
	if token != "" {
		req.Header.Set("X-Lanhive-Token", token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return false
	}
	var info struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&info); err != nil {
		return false
	}
	return token != "" && info.Token == token
}

// listenSharedUDP binds a UDP port that several local processes may share.
func listenSharedUDP(port int) (*net.UDPConn, error) {
	lc := net.ListenConfig{Control: reuseAddrControl}
	pc, err := lc.ListenPacket(context.Background(), "udp4", ":"+itoa(port))
	if err != nil {
		return nil, err
	}
	return pc.(*net.UDPConn), nil
}

// SendInvite asks the machine at host to join this coordinator. The dashboard
// calls it through POST /api/scan/connect.
func SendInvite(host, coordinator, token string) error {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
	if err != nil {
		return err
	}
	defer conn.Close()
	b, err := json.Marshal(Invite{Kind: inviteKind, Coordinator: coordinator, Token: token})
	if err != nil {
		return err
	}
	addr := &net.UDPAddr{IP: net.ParseIP(host), Port: InvitePort}
	if addr.IP == nil {
		return &net.AddrError{Err: "无效的主机地址", Addr: host}
	}
	// Send a few times: UDP is lossy and there is no acknowledgement to retry
	// on, so a couple of extra datagrams make the click feel reliable.
	for i := 0; i < 3; i++ {
		_, _ = conn.WriteToUDP(b, addr)
		time.Sleep(60 * time.Millisecond)
	}
	return nil
}
