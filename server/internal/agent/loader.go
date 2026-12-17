package agent

// Remote model loading: the coordinator can ask an agent to start (or stop)
// a llama-server for a deployment. The instruction travels in the heartbeat
// response, so the agent needs no inbound port beyond the ones it already
// uses, and the coordinator never has to speak CUDA or process management
// across machines.

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/seramys/lanhive/server/internal/model"
)

type loadedProc struct {
	cmd  *exec.Cmd
	addr string
}

// Loader owns the llama-server processes this agent started for deployments.
type Loader struct {
	cfg  Config
	logs *os.File
	mu   sync.Mutex
	proc map[string]*loadedProc
	// status mirrors the loads to report on heartbeat: an address, "loading",
	// or "error: ...".
	status map[string]string
}

func NewLoader(cfg Config) *Loader {
	return &Loader{cfg: cfg, proc: map[string]*loadedProc{}, status: map[string]string{}}
}

// Status returns a copy of the load map for the node heartbeat.
func (l *Loader) Status() map[string]string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.status) == 0 {
		return nil
	}
	out := make(map[string]string, len(l.status))
	for k, v := range l.status {
		out[k] = v
	}
	return out
}

// CanLoad reports whether llama-server is available to this agent.
func (l *Loader) CanLoad() bool {
	_, err := findBin(l.cfg.BinDir, "llamacpp")
	return err == nil
}

// Handle executes a command from the coordinator. Loads run in the background
// so a slow model start never blocks the heartbeat.
func (l *Loader) Handle(cmd model.Command) {
	switch cmd.Action {
	case "unload":
		go l.Unload(cmd.ID)
	case "load":
		l.mu.Lock()
		l.status[cmd.ID] = "loading"
		l.mu.Unlock()
		go l.loadAsync(cmd)
	}
}

func (l *Loader) loadAsync(cmd model.Command) {
	if err := l.load(cmd); err != nil {
		l.mu.Lock()
		l.status[cmd.ID] = "error: " + err.Error()
		l.mu.Unlock()
	}
}

func (l *Loader) load(cmd model.Command) error {
	bin, err := findBin(l.cfg.BinDir, "llamacpp")
	if err != nil {
		return err
	}
	path, err := l.ensureGGUF(cmd)
	if err != nil {
		return err
	}
	port, err := freePort()
	if err != nil {
		return err
	}
	ctx := cmd.Ctx
	if ctx <= 0 {
		ctx = l.cfg.ContextLen
	}
	if ctx <= 0 {
		ctx = 8192
	}
	ngl := cmd.NGL
	if ngl <= 0 {
		ngl = 999
	}
	args := []string{
		"-m", path,
		// Bind every interface: the coordinator runs on another machine and
		// used to be handed a 127.0.0.1 address it could never reach.
		"--host", "0.0.0.0",
		"--port", strconv.Itoa(port),
		"-c", strconv.Itoa(ctx),
		"-ngl", strconv.Itoa(ngl),
	}
	if cmd.Parallel > 0 {
		args = append(args, "-np", strconv.Itoa(cmd.Parallel))
	}
	proc := exec.Command(bin, args...)
	proc.Stdout = l.logWriter()
	proc.Stderr = l.logWriter()
	setProcAttrs(proc)
	if err := proc.Start(); err != nil {
		return fmt.Errorf("启动 llama-server 失败: %w", err)
	}
	deadline := time.Now().Add(5 * time.Minute)
	for !portOpen("127.0.0.1", port) {
		if time.Now().After(deadline) {
			killTree(proc)
			return fmt.Errorf("llama-server 5 分钟内未就绪（端口 %d）", port)
		}
		time.Sleep(300 * time.Millisecond)
	}
	addr := fmt.Sprintf("http://%s:%d", lanHost(), port)
	l.mu.Lock()
	l.proc[cmd.ID] = &loadedProc{cmd: proc, addr: addr}
	l.status[cmd.ID] = addr
	l.mu.Unlock()
	return nil
}

// LanHost is this machine's LAN address, falling back to loopback. Exported so
// the agent binary can report engine addresses other machines can reach.
func LanHost() string { return lanHost() }

// lanHost is this machine's LAN address, falling back to loopback.
func lanHost() string {
	if h := lanAddr(); h != "" {
		return h
	}
	return "127.0.0.1"
}

// Unload stops a remotely loaded engine and clears its status.
func (l *Loader) Unload(id string) {
	l.mu.Lock()
	p := l.proc[id]
	delete(l.proc, id)
	delete(l.status, id)
	l.mu.Unlock()
	if p != nil && p.cmd != nil {
		killTree(p.cmd)
	}
}

// StopAll terminates every process this loader started.
func (l *Loader) StopAll() {
	l.mu.Lock()
	ids := make([]string, 0, len(l.proc))
	for id := range l.proc {
		ids = append(ids, id)
	}
	l.mu.Unlock()
	for _, id := range ids {
		l.Unload(id)
	}
}

func (l *Loader) resolveGGUF(cmd model.Command) (string, error) {
	dir := l.cfg.ModelsDir
	if cmd.GGUF != "" {
		p := filepath.Join(dir, cmd.GGUF)
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
		return "", fmt.Errorf("模型文件不存在: %s", p)
	}
	// Match on the model id when the coordinator did not pick a file.
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("模型目录 %s 不可读: %w", dir, err)
	}
	want := normalizeModel(cmd.Model)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".gguf") {
			continue
		}
		if strings.Contains(normalizeModel(e.Name()), want) {
			return filepath.Join(dir, e.Name()), nil
		}
	}
	return "", fmt.Errorf("模型目录 %s 中没有匹配 %s 的 GGUF", dir, cmd.Model)
}

func normalizeModel(s string) string {
	s = strings.ToLower(s)
	return strings.NewReplacer("-", "", ".", "", "_", "", " ", "").Replace(s)
}

func (l *Loader) logWriter() *os.File {
	if l.logs != nil {
		return l.logs
	}
	f, err := os.OpenFile(filepath.Join(os.TempDir(), "lanhive-engine.log"),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil
	}
	l.logs = f
	return f
}

func freePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}
