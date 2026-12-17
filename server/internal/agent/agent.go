// Package agent is the node-side runtime. It probes hardware, registers with
// the coordinator, heartbeats, and (optionally) supervises a local inference
// engine. It has no dependency outside the standard library.
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/seramys/lanhive/server/internal/model"
)

// Version is the agent's build version, stamped at link time like the
// coordinator's. The UI shows it per node so a mixed-version cluster is visible.
var Version = "1.0.0"

type Config struct {
	Coordinator string
	Token       string
	Name        string
	Engine      string // ollama | llamacpp | rpc | none
	EngineAddr  string
	Share       bool
	Interval    time.Duration
	// Supervise, when true, makes the agent start and watch the engine itself
	// instead of requiring it to be running already.
	Supervise  bool
	BinDir     string
	Model      string
	ModelsDir  string // directory scanned for local .gguf files
	EnginePort int
	ContextLen int
	RPCPort    int
	// Local marks the agent that runs inside the desktop app on this machine.
	// The UI labels that node "本机" so the user can tell which device they are
	// looking at the app on, and which ones are other computers on the LAN.
	Local bool
	// NoInvites disables accepting coordinator invitations from the LAN.
	NoInvites bool
	// NoSupervise forbids the agent from starting an engine process. Without
	// it the agent starts the engine when it is not already running: a user
	// who double-clicks the agent should not have to know whether Ollama is up.
	NoSupervise bool
}

type Agent struct {
	cfg    Config
	client *http.Client
	start  time.Time
	sup    *Supervisor

	// Measured link to the coordinator. Replaces the old hardcoded
	// 1000 Mbps / 0.6 ms, which made every real node look like gigabit and
	// meant the planner could never justify a 10GbE split.
	linkMbps int
	linkRTT  float64

	// Cached hardware facts. Re-probing the CPU model and spawning PowerShell
	// for RAM/disk on every 5-second heartbeat was needlessly expensive.
	cpu     string
	memAt   time.Time
	memTot  int
	memUsed int
	diskAt  time.Time
	diskGB  float64

	modelsAt time.Time
	models   []string

	gpuAt     time.Time
	gpuCache  []model.GPU
	ssdOnce   sync.Once
	ssd       float64
	memBWOnce sync.Once
	memBW     float64

	// lastTokPS / lastLoad are reported to the coordinator so the UI can show
	// measured per-node throughput instead of an empty field.
	lastTokPS float64
	lastLoad  float64

	// memberURL / memberToken track the coordinator this agent is actually
	// connected to. measureLink used cfg.Coordinator, which is empty when the
	// agent joined by invitation — so an invited node never measured its link
	// and reported the gigabit fallback forever.
	memberMu    sync.Mutex
	memberURL   string
	memberToken string

	linkAt time.Time
	hostAt time.Time

	// rpcProc / rpcPort track an rpc-server the coordinator asked this agent to
	// start, so a split deployment does not require a hand-started process.
	rpcMu   sync.Mutex
	rpcProc *exec.Cmd
	rpcPort int

	loader *Loader

	// reg holds every cluster this agent belongs to. A desktop app is its own
	// coordinator, so on a LAN of desktop apps each machine is invited by
	// several of them and must stay a member of all.
	reg *memberships
}

func New(cfg Config) *Agent {
	if cfg.Interval <= 0 {
		cfg.Interval = 5 * time.Second
	}
	a := &Agent{
		cfg:    cfg,
		client: &http.Client{Timeout: 10 * time.Second},
		start:  time.Now(),
		sup:    NewSupervisor(),
		reg:    newMemberships(),
	}
	a.loader = NewLoader(cfg)
	return a
}

// Run joins the mesh and then heartbeats forever. If supervision is on, the
// engine is started first so the node joins already usable.
//
// A machine can belong to several clusters at once. When every computer on the
// LAN runs the desktop app, each one is a coordinator of its own cluster, so
// joining only the first would mean the others can never pull it in. The agent
// therefore keeps one membership per coordinator it is invited to.
//
// With no coordinator configured the agent does not guess an address: it
// announces itself and waits to be invited. That is what makes the dashboard's
// "连接" button work without the user running a command on this machine.
func (a *Agent) Run() error {
	// Start the engine when the user asked for it (double-click, -supervise)
	// or when no engine is running yet and they did not forbid it. A machine
	// whose Ollama is already up is simply used as-is, which is the common case
	// and the one that must not require any flag.
	if a.cfg.Engine != "" && a.cfg.Engine != "none" && !a.cfg.NoSupervise {
		spec := EngineSpec{
			Kind:    a.cfg.Engine,
			BinDir:  a.cfg.BinDir,
			Model:   a.cfg.Model,
			Port:    a.cfg.EnginePort,
			Context: a.cfg.ContextLen,
		}
		if a.cfg.Engine == "rpc" {
			spec.Port = a.cfg.RPCPort
			spec.Host = "0.0.0.0"
		}
		if a.cfg.Supervise {
			fmt.Printf("启动并托管引擎 %s…\n", a.cfg.Engine)
			if err := a.sup.Start(context.Background(), spec); err != nil {
				fmt.Fprintf(os.Stderr, "引擎启动失败（节点仍会接入，但无法执行推理）: %v\n", err)
			} else if addr := a.sup.Addr(); addr != "" {
				a.cfg.EngineAddr = addr
				fmt.Printf("引擎已就绪 %s\n", addr)
			}
		} else if !a.engineReachable() {
			fmt.Printf("本机 %s 未在运行，尝试自动拉起…\n", a.cfg.Engine)
			if err := a.sup.Start(context.Background(), spec); err != nil {
				fmt.Fprintf(os.Stderr, "自动启动引擎失败（节点仍会接入，但无法执行推理）: %v\n", err)
				// Do not advertise an address for an engine that is not there:
				// the coordinator would deploy to a port nobody listens on and
				// the deployment would fail for a reason the user cannot see.
				a.cfg.EngineAddr = ""
				a.cfg.Engine = "none"
			} else if addr := a.sup.Addr(); addr != "" {
				a.cfg.EngineAddr = addr
				fmt.Printf("引擎已就绪 %s\n", addr)
			}
		} else {
			fmt.Printf("检测到本机 %s 已在运行，直接使用\n", a.cfg.Engine)
			if a.cfg.EngineAddr == "" {
				a.cfg.EngineAddr = fmt.Sprintf("http://%s:%d", lanHost(), engineDefaultPort(a.cfg.Engine, a.cfg.EnginePort, a.cfg.RPCPort))
			}
		}
	}
	defer a.sup.Stop()
	defer a.loader.StopAll()

	node := a.probe()
	if a.cfg.Name != "" {
		node.Name = a.cfg.Name
	}
	if node.Name == "" {
		node.Name = hostname()
	}
	node.Sharing = a.cfg.Share
	node.Engine = a.cfg.Engine
	node.EngineAddr = a.cfg.EngineAddr

	// Invitations arrive on their own port; start listening before the beacon
	// so an invite answering our first announcement is not lost.
	invites := make(chan Invite, 8)
	go func() {
		policy := InvitePolicy{Accept: !a.cfg.NoInvites, Verify: VerifyInvite, Log: func(f string, args ...any) {
			fmt.Fprintf(os.Stderr, "[agent] "+f+"\n", args...)
		}}
		if err := ListenInvitesWith(policy, func(inv Invite) {
			select {
			case invites <- inv:
			default:
			}
		}); err != nil {
			fmt.Fprintf(os.Stderr, "无法监听协调器邀请（端口 %d）: %v\n", InvitePort, err)
		}
	}()

	// Use the agent's own registry: beatAll reads a.reg, so a separate local
	// set here would be invisible to it and the heartbeat loop would iterate
	// over nothing.
	if a.cfg.Coordinator != "" {
		a.reg.add(a.cfg.Coordinator, a.cfg.Token)
		a.setLinkTarget(a.cfg.Coordinator, a.cfg.Token)
	}

	// Announce ourselves so every coordinator's dashboard lists this machine.
	a.startBeacon(node.Name, func() bool { return a.reg.anyJoined() }, nil)

	if a.cfg.Coordinator == "" {
		fmt.Println("正在局域网内等待协调器接入邀请…")
	}

	// One goroutine per membership owns that cluster's register + heartbeat
	// loop, so a cluster that is down never stalls the others.
	go func() {
		for inv := range invites {
			a.reg.add(inv.Coordinator, inv.Token)
			a.setLinkTarget(inv.Coordinator, inv.Token)
		}
	}()

	ticker := time.NewTicker(a.cfg.Interval)
	defer ticker.Stop()
	beats := 0
	for range ticker.C {
		beats++
		// Measure the link at startup (first beat) and then every 5 minutes.
		// The counter used to be beats%300 with a 5 s interval, which is 25
		// minutes, while the docs promised five.
		if beats == 1 || time.Since(a.linkAt) >= 5*time.Minute {
			a.measureLink()
			a.linkAt = time.Now()
		}
		fresh := a.probe()
		fresh.Name = node.Name
		fresh.Sharing = a.cfg.Share
		fresh.Engine = a.cfg.Engine
		fresh.EngineAddr = a.cfg.EngineAddr
		fresh.UptimeSec = int(time.Since(a.start).Seconds())
		// A laptop that changed networks must report its new address, or the
		// coordinator keeps dialling one that no longer exists. The cached
		// address is re-derived every few minutes and compared.
		if time.Since(a.hostAt) >= 2*time.Minute {
			ResetLanAddrCache()
			fresh.Host = lanAddr()
			fresh.MAC = primaryMAC()
			a.hostAt = time.Now()
		}
		a.beatAll(fresh, a.handleCommand)
	}
	return nil
}

func (a *Agent) post(path string, body any, out any) error {
	return a.postTo(a.cfg.Coordinator, a.cfg.Token, "", path, body, out)
}

// postTo sends one request to a specific cluster. Memberships each carry their
// own URL and token, so the shared `post` above cannot serve them.
func (a *Agent) postTo(coordinator, token, secret, path string, body any, out any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	url := strings.TrimRight(coordinator, "/") + path
	req, err := http.NewRequest("POST", url, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("X-Lanhive-Token", token)
	}
	if secret != "" {
		req.Header.Set("X-Lanhive-Node-Secret", secret)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

// probe collects hardware facts. GPU detection is best-effort and degrades to
// CPU-only rather than failing, so an agent always joins successfully.
func (a *Agent) probe() model.Node {
	n := model.Node{
		OS:       runtime.GOOS,
		Arch:     runtime.GOARCH,
		CPUCores: runtime.NumCPU(),
		Status:   model.NodeOnline,
		GPUs:     a.gpus(),
	}
	n.Host = lanAddr()
	n.MAC = primaryMAC()
	a.refreshSystemFacts()
	n.CPU = a.cpu
	n.RAMTotalMB, n.RAMUsedMB = a.memTot, a.memUsed
	n.DiskFreeGB = a.diskGB
	n.ModelFiles = a.localModels()
	if a.loader != nil {
		n.EngineLoads = a.loader.Status()
		if a.loader.CanLoad() {
			n.Capabilities = append(n.Capabilities, "load")
		}
	}
	if a.sup != nil && a.sup.Running() && a.cfg.Engine == "rpc" {
		n.Capabilities = append(n.Capabilities, "rpc")
		n.RPCRunning = true
	}
	// Advertise the on-demand rpc capability whenever the binary exists, so
	// the coordinator can start a split stage here without the operator having
	// launched the agent with -engine rpc.
	if _, err := findBin(a.cfg.BinDir, "rpc"); err == nil && !hasCap(n.Capabilities, "rpc") {
		n.Capabilities = append(n.Capabilities, "rpc")
	}
	n.SSDGBps = a.ssdGBps()
	n.MemBWGBps = a.memBWGBps()
	// Real measurements, with a conservative gigabit fallback only when the
	// probe could not run (e.g. the coordinator was unreachable at startup).
	n.LinkMbps = a.linkMbps
	if n.LinkMbps <= 0 {
		n.LinkMbps = 1000
	}
	n.LinkRTTms = a.linkRTT
	if n.LinkRTTms <= 0 {
		n.LinkRTTms = 0.6
	}
	// A node that hosts an rpc-server tells the coordinator which port it is
	// listening on, so a split plan can address this stage directly.
	if port := a.RPCPort(); port > 0 {
		n.RPCPort = port
		n.RPCRunning = true
	} else if a.cfg.Engine == "rpc" {
		port := a.cfg.RPCPort
		if port == 0 {
			port = 50052
		}
		n.RPCPort = port
	}
	if a.cfg.Local {
		n.Tags = append(n.Tags, "local")
	}
	if len(n.GPUs) > 0 {
		n.Tags = append(n.Tags, "gpu")
	}
	if runtime.GOOS == "darwin" {
		n.Tags = append(n.Tags, "apple-silicon")
	}
	n.AgentVersion = Version
	n.TokPS = a.lastTokPS
	n.Load = a.lastLoad
	return n
}

// gpus caches the GPU probe. detectGPUs starts nvidia-smi, and running it on
// every 5-second heartbeat meant ~17,000 process spawns a day for a value that
// only changes when hardware does.
func (a *Agent) gpus() []model.GPU {
	if !a.gpuAt.IsZero() && time.Since(a.gpuAt) < 5*time.Minute {
		return a.gpuCache
	}
	a.gpuAt = time.Now()
	a.gpuCache = detectGPUs()
	return a.gpuCache
}

// ssdGBps measures sequential disk read once at startup and caches it. The
// planner's SSD tier depends on this number; reporting a constant 2.5 made
// every machine look the same.
func (a *Agent) ssdGBps() float64 {
	a.ssdOnce.Do(func() {
		a.ssd = measureSSDGBps(a.cfg.ModelsDir)
	})
	if a.ssd <= 0 {
		return 2.5
	}
	return a.ssd
}

// memBWGBps measures system-memory bandwidth once at startup and caches it.
// CPU inference is bounded by this number, and it differs several-fold between
// DDR4 and DDR5 machines that otherwise look identical to the planner.
func (a *Agent) memBWGBps() float64 {
	a.memBWOnce.Do(func() {
		a.memBW = measureMemBWGBps()
	})
	return a.memBW
}

// measureMemBWGBps times a sequential copy of a 64 MB buffer. A memcpy reads
// and writes, so the effective one-directional bandwidth is half the copy
// rate; the result is clamped to a plausible range so a paused VM or a noisy
// moment does not produce a nonsense value.
func measureMemBWGBps() float64 {
	const size = 64 << 20
	src := make([]byte, size)
	dst := make([]byte, size)
	for i := range src {
		src[i] = byte(i)
	}
	// Warm the pages so the measurement is bandwidth, not page faults.
	copy(dst, src)
	start := time.Now()
	copy(dst, src)
	elapsed := time.Since(start).Seconds()
	if elapsed <= 0 {
		return 0
	}
	bw := float64(size) / elapsed / 1e9 * 2 // read + write
	if bw < 5 || bw > 2000 {
		return 0
	}
	return math.Round(bw*10) / 10
}

// measureSSDGBps writes a 64 MB file to the models directory and reads it
// back, timing the read. It is one short burst at startup, not per heartbeat.
func measureSSDGBps(dir string) float64 {
	const size = 64 << 20
	if dir == "" {
		dir = os.TempDir()
	}
	path := filepath.Join(dir, ".lanhive-ssd-probe")
	buf := make([]byte, 1<<20)
	for i := range buf {
		buf[i] = byte(i)
	}
	f, err := os.Create(path)
	if err != nil {
		return 0
	}
	for written := 0; written < size; written += len(buf) {
		if _, err := f.Write(buf); err != nil {
			f.Close()
			os.Remove(path)
			return 0
		}
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(path)
		return 0
	}
	f.Close()
	defer os.Remove(path)

	rf, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer rf.Close()
	start := time.Now()
	n, _ := io.Copy(io.Discard, rf)
	elapsed := time.Since(start).Seconds()
	if n <= 0 || elapsed <= 0 {
		return 0
	}
	return float64(n) / elapsed / 1e9
}

// engineReachable reports whether the engine this agent would use is already
// listening on its default port.
func (a *Agent) engineReachable() bool {
	port := engineDefaultPort(a.cfg.Engine, a.cfg.EnginePort, a.cfg.RPCPort)
	if port == 0 {
		return false
	}
	return portOpen("127.0.0.1", port)
}

// engineDefaultPort is the port an engine listens on when none is configured.
func engineDefaultPort(engine string, configured, rpcPort int) int {
	if configured != 0 {
		return configured
	}
	switch engine {
	case "ollama":
		return 11434
	case "llamacpp", "vllm":
		return 8080
	case "rpc":
		if rpcPort != 0 {
			return rpcPort
		}
		return 50052
	}
	return 0
}

func hostname() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "lanhive-node"
	}
	return h
}

// hasCap reports whether a capability list already contains name.
func hasCap(caps []string, name string) bool {
	for _, c := range caps {
		if c == name {
			return true
		}
	}
	return false
}

// localModels lists the .gguf files in the configured models directory. The
// coordinator uses this to prefer a node that already has the weights instead
// of making one pull tens of gigabytes.
func (a *Agent) localModels() []string {
	if a.cfg.ModelsDir == "" {
		return nil
	}
	if time.Since(a.modelsAt) < 60*time.Second {
		return a.models
	}
	a.modelsAt = time.Now()
	entries, err := os.ReadDir(a.cfg.ModelsDir)
	if err != nil {
		a.models = nil
		return nil
	}
	out := make([]string, 0, 8)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".gguf") {
			continue
		}
		out = append(out, e.Name())
		if len(out) >= 100 {
			break
		}
	}
	sort.Strings(out)
	a.models = out
	return out
}

// refreshSystemFacts re-probes CPU/RAM/disk at most every 30 seconds. CPU
// model is static for the life of the process.
func (a *Agent) refreshSystemFacts() {
	if a.cpu == "" {
		a.cpu = cpuModel()
	}
	if time.Since(a.memAt) > 30*time.Second {
		a.memTot, a.memUsed = memInfo()
		a.memAt = time.Now()
	}
	if time.Since(a.diskAt) > 30*time.Second {
		a.diskGB = diskFreeGB(".")
		a.diskAt = time.Now()
	}
}

// measureLink measures the RTT and download throughput to the coordinator.
// Five RTT samples are taken and the minimum kept, so a single slow response
// (GC, scheduling) does not inflate the link cost the planner sees.
func (a *Agent) measureLink() {
	base := strings.TrimRight(a.linkTarget(), "/")
	if base == "" {
		return
	}
	client := &http.Client{Timeout: 30 * time.Second}

	best := 0.0
	for i := 0; i < 5; i++ {
		start := time.Now()
		resp, err := client.Get(base + "/api/link")
		if err != nil {
			return
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			return
		}
		// Float division matters: integer Microseconds()/1000 truncates a
		// sub-millisecond LAN RTT to zero, which then looked unmeasured.
		ms := float64(time.Since(start).Nanoseconds()) / 1e6
		if best == 0 || ms < best {
			best = ms
		}
	}
	// Windows' default timer granularity is ~0.5–15 ms, so a loopback round
	// trip can read as exactly 0. Keep a small floor rather than reporting 0,
	// which the planner would treat as "unmeasured" and replace with 0.6 ms.
	if best <= 0 {
		best = 0.1
	}
	a.linkRTT = math.Round(best*10000) / 10000

	start := time.Now()
	resp, err := client.Get(base + "/api/probe?mb=4")
	if err != nil {
		return
	}
	n, _ := io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	secs := time.Since(start).Seconds()
	if n <= 0 || secs <= 0 || resp.StatusCode != 200 {
		// One retry: a single failed probe (connection reset under load, a
		// proxy hiccup) must not leave the node reporting the gigabit
		// fallback for the next five minutes.
		start = time.Now()
		resp, err = client.Get(base + "/api/probe?mb=4")
		if err != nil {
			return
		}
		n, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		secs = time.Since(start).Seconds()
		if n <= 0 || secs <= 0 || resp.StatusCode != 200 {
			return
		}
	}
	mbps := int(math.Round(float64(n) * 8 / secs / 1e6))
	// Round to a recognisable link class, and cap absurd loopback numbers.
	switch {
	case mbps >= 40000:
		mbps = 40000
	case mbps >= 9000:
		mbps = 10000
	case mbps >= 2400:
		mbps = 2500
	case mbps >= 900:
		mbps = 1000
	}
	a.linkMbps = mbps
}

// ResetLanAddrCache clears the cached LAN address. A machine that moves
// between networks (laptop between Wi-Fi and Ethernet) calls this when its
// adapter list changes so the next heartbeat reports the new address.
func ResetLanAddrCache() {
	lanAddrOnce = sync.Once{}
	lanAddrCache = ""
}

// primaryMAC returns the MAC of the adapter that holds the LAN address, so a
// sleeping machine can be woken with Wake-on-LAN.
func primaryMAC() string {
	ip := lanAddr()
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, ifi := range ifaces {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagLoopback != 0 || len(ifi.HardwareAddr) == 0 {
			continue
		}
		if ip == "" {
			return ifi.HardwareAddr.String()
		}
		addrs, _ := ifi.Addrs()
		for _, a := range addrs {
			if ipnet, ok := a.(*net.IPNet); ok && ipnet.IP.String() == ip {
				return ifi.HardwareAddr.String()
			}
		}
	}
	return ""
}

// linkTarget is the coordinator URL to measure against: the configured one if
// there is one, otherwise the first joined membership.
func (a *Agent) linkTarget() string {
	if a.cfg.Coordinator != "" {
		return a.cfg.Coordinator
	}
	a.memberMu.Lock()
	defer a.memberMu.Unlock()
	return a.memberURL
}

// setLinkTarget records the coordinator an invited agent joined, so link
// measurement and latency reporting work without a -coordinator flag.
func (a *Agent) setLinkTarget(url, token string) {
	a.memberMu.Lock()
	a.memberURL, a.memberToken = url, token
	a.memberMu.Unlock()
}

// lanAddr returns this machine's outbound LAN address, which is what other
// nodes on the same network can reach.
// lanAddr returns this machine's LAN address.
//
// It used to dial 8.8.8.8 to learn which interface the default route uses. On a
// machine behind a firewall that dial blocks until the OS gives up — minutes,
// not milliseconds — and because it runs before the first heartbeat the agent
// looked like it had hung on startup. Enumerating the adapters is local, needs
// no network, and gives the same answer.
func lanAddr() string {
	lanAddrOnce.Do(func() {
		lanAddrCache = computeLanAddr()
	})
	return lanAddrCache
}

// lanAddrOnce caches the address for the process. It is enumerated on every
// heartbeat and for every load command otherwise, which is several interface
// scans a second on a busy node.
var (
	lanAddrOnce  sync.Once
	lanAddrCache string
)

func computeLanAddr() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	// Prefer a private (LAN) address; skip loopback and link-local.
	var fallback string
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
			if ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			if ip.IsPrivate() {
				return ip.String()
			}
			if fallback == "" {
				fallback = ip.String()
			}
		}
	}
	return fallback
}
