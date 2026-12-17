package agent

// Engine supervision: the agent can start and watch a local inference engine
// so a node is useful the moment it joins, without the user opening a second
// terminal. It handles the two engines that matter for a home cluster:
//
//   ollama      `ollama serve` on 11434
//   llamacpp    `llama-server -m <gguf> --port <p>` on 8080
//   rpc         `rpc-server -H 0.0.0.0 -p <p>` for cross-node splits
//
// Processes are killed when the agent exits, and on Windows the whole process
// tree is terminated so no orphaned server keeps holding VRAM.

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

type EngineSpec struct {
	Kind    string // ollama | llamacpp | rpc
	BinDir  string
	Model   string // GGUF path for llamacpp
	Port    int
	Host    string
	Context int
	NGL     int
	// RPCWorkers is the comma-separated rpc-server list a llama-server drives.
	RPCWorkers string
}

type Supervisor struct {
	mu   sync.Mutex
	cmd  *exec.Cmd
	spec EngineSpec
	logs *os.File
}

func NewSupervisor() *Supervisor { return &Supervisor{} }

// Addr is where the supervised engine listens, as other machines reach it.
// A wildcard bind is reported with this machine's LAN address, because a
// coordinator on another computer cannot connect to 127.0.0.1 here.
func (s *Supervisor) Addr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.spec.Port == 0 {
		return ""
	}
	host := s.spec.Host
	if host == "" || host == "0.0.0.0" || host == "::" || host == "127.0.0.1" || host == "localhost" {
		host = lanAddr()
		if host == "" {
			host = "127.0.0.1"
		}
	}
	return fmt.Sprintf("http://%s:%d", host, s.spec.Port)
}

// Start launches the engine and returns once it accepts connections, or when
// the timeout expires. A nil error means the port is live.
func (s *Supervisor) Start(ctx context.Context, spec EngineSpec) error {
	if spec.Kind == "" || spec.Kind == "none" {
		return nil
	}
	if spec.Host == "" {
		spec.Host = "0.0.0.0"
	}
	if spec.Port == 0 {
		switch spec.Kind {
		case "ollama":
			spec.Port = 11434
		case "llamacpp":
			spec.Port = 8080
		case "rpc":
			spec.Port = 50052
		}
	}
	if spec.Context == 0 {
		spec.Context = 8192
	}
	if spec.NGL == 0 {
		spec.NGL = 999
	}

	bin, args, err := s.command(spec)
	if err != nil {
		return err
	}

	// If something already listens there, adopt it rather than fight it.
	if portOpen(spec.Host, spec.Port) {
		s.mu.Lock()
		s.spec = spec
		s.mu.Unlock()
		return nil
	}

	cmd := exec.Command(bin, args...)
	cmd.Stdout = s.logWriter()
	cmd.Stderr = s.logWriter()
	// Ollama binds 127.0.0.1 unless OLLAMA_HOST says otherwise; without this a
	// supervised Ollama on a remote node is unreachable from the coordinator.
	// A user who set OLLAMA_HOST deliberately keeps their value, but we warn:
	// if it is loopback the coordinator will not be able to reach this node.
	env := os.Environ()
	if existing := os.Getenv("OLLAMA_HOST"); existing != "" {
		if strings.HasPrefix(existing, "127.0.0.1") || strings.HasPrefix(existing, "localhost") {
			fmt.Fprintf(os.Stderr, "[agent] 警告：OLLAMA_HOST=%s 只监听本机，其他机器无法访问；已改用 %s:%d\n",
				existing, spec.Host, spec.Port)
			env = append(env, "OLLAMA_HOST="+spec.Host+":"+strconv.Itoa(spec.Port))
		}
	} else {
		env = append(env, "OLLAMA_HOST="+spec.Host+":"+strconv.Itoa(spec.Port))
	}
	cmd.Env = env
	setProcAttrs(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动 %s 失败: %w", spec.Kind, err)
	}

	s.mu.Lock()
	s.cmd = cmd
	s.spec = spec
	s.mu.Unlock()

	// Supervise: if it dies, report once.
	go func() {
		_ = cmd.Wait()
		s.mu.Lock()
		dead := s.cmd == cmd
		if dead {
			s.cmd = nil
		}
		s.mu.Unlock()
		if dead {
			fmt.Fprintf(os.Stderr, "[agent] 引擎 %s 已退出\n", spec.Kind)
		}
	}()

	// Wait for the port.
	deadline := time.Now().Add(90 * time.Second)
	for {
		if portOpen(spec.Host, spec.Port) {
			return nil
		}
		select {
		case <-ctx.Done():
			s.Stop()
			return ctx.Err()
		default:
		}
		if time.Now().After(deadline) {
			s.Stop()
			return fmt.Errorf("%s 90 秒内未监听 %d 端口", spec.Kind, spec.Port)
		}
		time.Sleep(400 * time.Millisecond)
	}
}

// command builds the argv for a spec.
func (s *Supervisor) command(spec EngineSpec) (string, []string, error) {
	bin, err := findBin(spec.BinDir, spec.Kind)
	if err != nil {
		return "", nil, err
	}
	switch spec.Kind {
	case "ollama":
		return bin, []string{"serve"}, nil
	case "llamacpp":
		if spec.Model == "" {
			return "", nil, fmt.Errorf("llamacpp 需要 -model 指定 GGUF")
		}
		args := []string{
			"-m", spec.Model,
			"--host", spec.Host,
			"--port", strconv.Itoa(spec.Port),
			"-c", strconv.Itoa(spec.Context),
			"-ngl", strconv.Itoa(spec.NGL),
		}
		if spec.RPCWorkers != "" {
			args = append(args, "--rpc", spec.RPCWorkers)
		}
		return bin, args, nil
	case "rpc":
		return bin, []string{"-H", "0.0.0.0", "-p", strconv.Itoa(spec.Port)}, nil
	}
	return "", nil, fmt.Errorf("未知引擎 %q", spec.Kind)
}

func findBin(dir, kind string) (string, error) {
	name := kind
	switch kind {
	case "ollama":
		name = "ollama"
	case "llamacpp":
		name = "llama-server"
	case "rpc":
		name = "rpc-server"
	}
	cands := []string{name}
	if runtime.GOOS == "windows" {
		cands = []string{name + ".exe", name}
	}
	for _, c := range cands {
		if dir != "" {
			p := filepath.Join(dir, c)
			if _, err := os.Stat(p); err == nil {
				return p, nil
			}
		}
		if p, err := exec.LookPath(c); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("找不到 %s，请安装或用 -bin 指定目录", name)
}

func (s *Supervisor) logWriter() *os.File {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.logs != nil {
		return s.logs
	}
	f, err := os.OpenFile(filepath.Join(os.TempDir(), "lanhive-engine.log"),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil
	}
	s.logs = f
	return f
}

// Stop terminates the supervised process tree.
func (s *Supervisor) Stop() {
	s.mu.Lock()
	cmd := s.cmd
	s.cmd = nil
	s.mu.Unlock()
	if cmd == nil || cmd.Process == nil {
		return
	}
	killTree(cmd)
}

// Running reports whether a supervised process is alive.
func (s *Supervisor) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cmd != nil
}

// EngineAddr returns the address the agent should report for this spec.
func (s *Supervisor) EngineAddr() string { return s.Addr() }

func portOpen(host string, port int) bool {
	if host == "0.0.0.0" || host == "" {
		host = "127.0.0.1"
	}
	c, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 400*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

func hostOf(addr string) string {
	if i := strings.LastIndex(addr, ":"); i > 0 {
		return addr[:i]
	}
	return addr
}
