package engine

// Cross-node pipeline execution via llama.cpp's RPC backend.
//
// How a split actually runs:
//
//   stage 0..n-1  each runs `rpc-server -H 0.0.0.0 -p <port>`. These processes
//                 only expose their GPU/CPU to the network; they hold no model.
//   driver        one `llama-server -m <gguf> --rpc <addr0>,<addr1>,... \
//                 --tensor-split <w0>,<w1>,... -c <ctx>`. llama.cpp then
//                 distributes layers across every device in --rpc proportionally
//                 to each worker's free memory (or the weights in --tensor-split)
//                 and drives the pipeline itself.
//
// So the coordinator's job for a split is: make sure an rpc-server is running on
// every stage, start one llama-server with the right --rpc/--tensor-split, and
// point the gateway at that llama-server's HTTP port. The heavy lifting (layer
// assignment, activation transfer, KV placement) is llama.cpp's.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/seramys/lanhive/server/internal/model"
)

// RPCConfig controls how the RPC driver launches processes.
type RPCConfig struct {
	// BinDir is where llama-server / rpc-server live. Empty means PATH.
	BinDir string
	// ModelDir is where GGUF files live. A deployment's model is looked up as
	// <ModelDir>/<modelId>-<quant>.gguf, falling back to any .gguf that
	// contains the model id.
	ModelDir string
	// BaseRPCPort is the first port handed to rpc-server instances.
	BaseRPCPort int
	// BaseHTTPPort is the first port handed to llama-server instances.
	BaseHTTPPort int
	// Host is the address llama-server binds to.
	Host string
	// ContextLen caps the context window passed to llama-server.
	ContextLen int
	// GPUOffload is -ngl: how many layers to offload to the GPU.
	GPUOffload int
}

func DefaultRPCConfig() RPCConfig {
	return RPCConfig{
		BinDir:       "",
		ModelDir:     "models",
		BaseRPCPort:  50052,
		BaseHTTPPort: 8090,
		Host:         "127.0.0.1",
		ContextLen:   8192,
		GPUOffload:   999,
	}
}

// RPCManager owns the processes behind split deployments.
type RPCManager struct {
	cfg RPCConfig

	mu    sync.Mutex
	procs map[string][]*os.Process // deployment id -> processes
	ports map[string]int           // deployment id -> http port
	next  int
}

func NewRPCManager(cfg RPCConfig) *RPCManager {
	// Fill only the fields the caller left unset; replacing the whole struct
	// would silently discard an explicitly empty ModelDir or BinDir.
	def := DefaultRPCConfig()
	if cfg.BaseRPCPort == 0 {
		cfg.BaseRPCPort = def.BaseRPCPort
	}
	if cfg.BaseHTTPPort == 0 {
		cfg.BaseHTTPPort = def.BaseHTTPPort
	}
	if cfg.Host == "" {
		cfg.Host = def.Host
	}
	if cfg.ContextLen == 0 {
		cfg.ContextLen = def.ContextLen
	}
	if cfg.GPUOffload == 0 {
		cfg.GPUOffload = def.GPUOffload
	}
	if cfg.ModelDir == "" {
		cfg.ModelDir = def.ModelDir
	}
	return &RPCManager{
		cfg:   cfg,
		procs: map[string][]*os.Process{},
		ports: map[string]int{},
	}
}

func (m *RPCManager) Name() string { return "rpc" }

// binPath resolves a llama.cpp tool name, honouring BinDir and the .exe suffix.
func (m *RPCManager) binPath(name string) (string, error) {
	candidates := []string{name}
	if runtime.GOOS == "windows" {
		candidates = []string{name + ".exe", name}
	}
	for _, c := range candidates {
		if m.cfg.BinDir != "" {
			p := filepath.Join(m.cfg.BinDir, c)
			if _, err := os.Stat(p); err == nil {
				return p, nil
			}
		}
		if p, err := exec.LookPath(c); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("找不到 %s：请把它放到 PATH 或用 -llama-bin 指定目录", name)
}

// resolveModel finds a GGUF for the deployment.
func (m *RPCManager) resolveModel(dep model.Deployment) (string, error) {
	if dep.EngineModel != "" && strings.HasSuffix(strings.ToLower(dep.EngineModel), ".gguf") {
		if _, err := os.Stat(dep.EngineModel); err == nil {
			return dep.EngineModel, nil
		}
	}
	dir := m.cfg.ModelDir
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("模型目录 %s 不可读: %w", dir, err)
	}
	// Exact "<id>-<quant>.gguf" first.
	exact := strings.ToLower(dep.ModelID + "-" + dep.Quant + ".gguf")
	for _, e := range entries {
		if strings.ToLower(e.Name()) == exact {
			return filepath.Join(dir, e.Name()), nil
		}
	}
	// Then any GGUF mentioning the model id. GGUF filenames vary wildly in
	// punctuation ("qwen2.5-32b" vs "qwen25-32b-instruct"), so compare with all
	// separators removed.
	id := normalizeModelID(dep.ModelID)
	for _, e := range entries {
		if strings.HasSuffix(strings.ToLower(e.Name()), ".gguf") && strings.Contains(normalizeModelID(e.Name()), id) {
			return filepath.Join(dir, e.Name()), nil
		}
	}
	return "", fmt.Errorf("模型目录 %s 下没有找到 %s (%s) 的 GGUF", dir, dep.ModelID, dep.Quant)
}

// freeHTTPPort returns the next llama-server port that is not in use and not
// already assigned to another deployment. The old allocator only incremented,
// so after a few deploy/undeploy cycles it walked into ports other software
// was using.
func (m *RPCManager) freeHTTPPort() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := 0; i < 200; i++ {
		port := m.cfg.BaseHTTPPort + (m.next+i)%200
		inUse := false
		for _, p := range m.ports {
			if p == port {
				inUse = true
				break
			}
		}
		if inUse {
			continue
		}
		if ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port)); err == nil {
			ln.Close()
			m.next = (m.next + i + 1) % 200
			return port
		}
	}
	m.next = (m.next + 1) % 200
	return m.cfg.BaseHTTPPort + m.next
}

// Provision starts the rpc-server fleet and the driving llama-server.
func (m *RPCManager) Provision(ctx context.Context, dep model.Deployment) error {
	if len(dep.Stages) < 2 {
		return fmt.Errorf("切分部署需要至少 2 个阶段，实际 %d", len(dep.Stages))
	}
	rpcBin, err := m.binPath("rpc-server")
	if err != nil {
		return err
	}
	serverBin, err := m.binPath("llama-server")
	if err != nil {
		return err
	}
	modelPath, err := m.resolveModel(dep)
	if err != nil {
		return err
	}

	httpPort := m.freeHTTPPort()
	var procs []*os.Process
	cleanup := func() {
		for _, p := range procs {
			_ = p.Kill()
		}
	}

	// 1. One rpc-server per stage. Stage 0 may be the coordinator's own machine.
	var addrs []string
	for i, st := range dep.Stages {
		addr := st.RPCAddr
		if addr == "" {
			port := m.cfg.BaseRPCPort + i
			addr = net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
		}
		addrs = append(addrs, addr)

		// If the stage is remote, its rpc-server is started by that node's
		// agent; only start a local one when the address is loopback.
		host, _, _ := net.SplitHostPort(addr)
		if host != "127.0.0.1" && host != "localhost" && host != "" {
			continue
		}
		_, port, _ := net.SplitHostPort(addr)
		cmd := exec.Command(rpcBin, "-H", "127.0.0.1", "-p", port)
		cmd.Stdout = os.Stderr
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			cleanup()
			return fmt.Errorf("启动 rpc-server (%s): %w", addr, err)
		}
		procs = append(procs, cmd.Process)
	}

	// 2. Wait for every rpc-server to accept connections. A remote stage is
	// started by its agent, which is told to do so before provisioning starts;
	// give it the same grace period as a local one.
	deadline := time.Now().Add(60 * time.Second)
	for _, addr := range addrs {
		for {
			c, err := net.DialTimeout("tcp", addr, 500*time.Millisecond)
			if err == nil {
				c.Close()
				break
			}
			if time.Now().After(deadline) {
				cleanup()
				return fmt.Errorf("rpc-server %s 60 秒内未就绪（远端节点需能启动 rpc-server）", addr)
			}
			time.Sleep(300 * time.Millisecond)
		}
	}

	// 3. Weights for --tensor-split. llama.cpp distributes layers across RPC
	// workers by each worker's free memory; --tensor-split biases that toward
	// the planner's layer assignment. The planner's split is authoritative, so
	// the weights mirror it exactly and the value is documented in
	// COST-MODEL.md.
	total := 0
	for _, st := range dep.Stages {
		total += st.Layers
	}
	var weights []string
	for _, st := range dep.Stages {
		w := float64(st.Layers) / float64(maxInt(1, total))
		weights = append(weights, strconv.FormatFloat(w, 'f', 4, 64))
	}

	ctxLen := m.cfg.ContextLen
	if dep.Ctx > 0 {
		ctxLen = dep.Ctx
	}
	args := []string{
		"-m", modelPath,
		"--rpc", strings.Join(addrs, ","),
		"--tensor-split", strings.Join(weights, ","),
		"-c", strconv.Itoa(ctxLen),
		"-ngl", strconv.Itoa(m.cfg.GPUOffload),
		"--host", m.cfg.Host,
		"--port", strconv.Itoa(httpPort),
	}
	cmd := exec.Command(serverBin, args...)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		cleanup()
		return fmt.Errorf("启动 llama-server: %w", err)
	}
	procs = append(procs, cmd.Process)

	// 4. Wait for llama-server to report healthy.
	base := fmt.Sprintf("http://%s:%d", m.cfg.Host, httpPort)
	if err := waitHealthy(ctx, base+"/health", 120*time.Second); err != nil {
		cleanup()
		return fmt.Errorf("llama-server 未就绪: %w", err)
	}

	m.mu.Lock()
	m.procs[dep.ID] = procs
	m.ports[dep.ID] = httpPort
	m.mu.Unlock()
	return nil
}

// Teardown stops every process this deployment started.
func (m *RPCManager) Teardown(ctx context.Context, dep model.Deployment) error {
	m.mu.Lock()
	procs := m.procs[dep.ID]
	delete(m.procs, dep.ID)
	delete(m.ports, dep.ID)
	m.mu.Unlock()
	for _, p := range procs {
		_ = p.Kill()
	}
	return nil
}

// Address returns the HTTP base URL of a provisioned split.
func (m *RPCManager) Address(depID string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	port, ok := m.ports[depID]
	if !ok {
		return ""
	}
	return fmt.Sprintf("http://%s:%d", m.cfg.Host, port)
}

// Healthy reports whether the driving llama-server answers.
func (m *RPCManager) Healthy(ctx context.Context, dep model.Deployment) bool {
	base := m.Address(dep.ID)
	if base == "" {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, "GET", base+"/health", nil)
	if err != nil {
		return false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == 200
}

// Chat delegates to the local llama-server; the OpenAI shape is identical.
func (m *RPCManager) Chat(ctx context.Context, dep model.Deployment, req ChatRequest) <-chan Chunk {
	addr := m.Address(dep.ID)
	if addr == "" {
		out := make(chan Chunk, 1)
		out <- Chunk{Err: errors.New("切分部署尚未就绪")}
		close(out)
		return out
	}
	proxied := dep
	proxied.EngineAddr = addr
	return (&LlamaCppAdapter{}).Chat(ctx, proxied, req)
}

func waitHealthy(ctx context.Context, url string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("健康检查超时 (%s)", url)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// normalizeModelID lowercases a name and drops every separator, so that
// "Qwen2.5-32B" and "qwen25-32b-instruct-Q4" share a common core.
func normalizeModelID(s string) string {
	s = strings.ToLower(s)
	return strings.NewReplacer("-", "", ".", "", "_", "", " ", "").Replace(s)
}
