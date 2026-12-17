package agent

// Coordinator-driven rpc-server lifecycle.
//
// A cross-node split needs an rpc-server on every stage. Previously the
// coordinator simply dialled each stage's port and gave up after 30 seconds
// unless the operator had started rpc-server by hand; the README claimed the
// agent could do it, but there was no command for it. The coordinator now
// pushes rpc-start / rpc-stop with the deployment's heartbeat commands.

import (
	"fmt"
	"net"
	"os/exec"
	"strconv"
	"time"

	"github.com/seramys/lanhive/server/internal/model"
)

// handleCommand runs any instruction the coordinator attached to a heartbeat.
func (a *Agent) handleCommand(cmd model.Command) {
	switch cmd.Action {
	case "rpc-start":
		go a.startRPC(cmd.Port)
	case "rpc-stop":
		a.stopRPC()
	default:
		a.loader.Handle(cmd)
	}
}

// startRPC launches rpc-server on port and waits for it to listen. It is
// idempotent: a second request for the same port is ignored.
func (a *Agent) startRPC(port int) error {
	if port <= 0 {
		port = a.cfg.RPCPort
	}
	if port <= 0 {
		port = 50052
	}
	a.rpcMu.Lock()
	if a.rpcProc != nil && a.rpcPort == port {
		a.rpcMu.Unlock()
		return nil
	}
	a.rpcMu.Unlock()

	bin, err := findBin(a.cfg.BinDir, "rpc")
	if err != nil {
		return err
	}
	if portOpen("127.0.0.1", port) {
		// Something already listens (an operator's own rpc-server): adopt it.
		a.rpcMu.Lock()
		a.rpcPort = port
		a.rpcMu.Unlock()
		a.cfg.RPCPort = port
		return nil
	}
	cmd := exec.Command(bin, "-H", "0.0.0.0", "-p", strconv.Itoa(port))
	cmd.Stdout = a.loader.logWriter()
	cmd.Stderr = a.loader.logWriter()
	setProcAttrs(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动 rpc-server 失败: %w", err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for !portOpen("127.0.0.1", port) {
		if time.Now().After(deadline) {
			killTree(cmd)
			return fmt.Errorf("rpc-server 30 秒内未监听端口 %d", port)
		}
		time.Sleep(300 * time.Millisecond)
	}
	a.rpcMu.Lock()
	a.rpcProc = cmd
	a.rpcPort = port
	a.rpcMu.Unlock()
	a.cfg.RPCPort = port
	return nil
}

// stopRPC terminates the rpc-server this agent started, if any.
func (a *Agent) stopRPC() {
	a.rpcMu.Lock()
	cmd := a.rpcProc
	a.rpcProc = nil
	a.rpcPort = 0
	a.rpcMu.Unlock()
	if cmd != nil {
		killTree(cmd)
	}
}

// RPCPort reports the port an rpc-server is listening on, or 0.
func (a *Agent) RPCPort() int {
	a.rpcMu.Lock()
	defer a.rpcMu.Unlock()
	return a.rpcPort
}

// ensure net is used even on builds where portOpen comes from elsewhere.
var _ = net.IPv4len
