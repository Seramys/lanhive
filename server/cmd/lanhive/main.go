// Lanhive coordinator: control plane, gateway and embedded UI in one binary.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/seramys/lanhive/server/internal/api"
	"github.com/seramys/lanhive/server/internal/demo"
	"github.com/seramys/lanhive/server/internal/engine"
	"github.com/seramys/lanhive/server/internal/hub"
	"github.com/seramys/lanhive/server/internal/model"
	modelsmgr "github.com/seramys/lanhive/server/internal/models"
	"github.com/seramys/lanhive/server/internal/obs"
	"github.com/seramys/lanhive/server/internal/store"
	"github.com/seramys/lanhive/server/web"
)

func main() {
	var (
		addr          = flag.String("addr", ":7777", "监听地址")
		demoMode      = flag.Bool("demo", false, "载入演示集群（无需真实节点）")
		token         = flag.String("token", "", "节点注册令牌（留空则不校验）")
		eng           = flag.String("engine", "", "默认推理引擎: demo | ollama | llamacpp | vllm（留空沿用设置）")
		llamaBin      = flag.String("llama-bin", "", "llama.cpp 可执行文件目录（跨机切分用）")
		models        = flag.String("models", "models", "GGUF 模型目录（跨机切分用）")
		stateDir      = flag.String("state", "", "状态文件目录（默认当前目录）")
		metrics       = flag.Bool("metrics", false, "暴露 /metrics 与 /debug/pprof")
		modelBudgetGB = flag.Float64("model-budget-gb", 0, "模型目录磁盘预算（GB，0 不限制），超出时按 LRU 淘汰")
	)
	flag.Parse()

	st := store.New()
	dir := *stateDir
	if dir == "" {
		dir, _ = os.Getwd()
	}
	st.Load(filepath.Join(dir, "lanhive-state.json"))

	// Engine selection: an explicit flag wins, otherwise the persisted setting
	// is kept. The flag used to default to "demo", which silently reset a
	// saved ollama/llamacpp configuration on every restart.
	if *eng != "" {
		st.PatchSettings(func(s *model.Settings) { s.Engine = *eng })
	} else if st.Settings().Engine == "" {
		st.PatchSettings(func(s *model.Settings) { s.Engine = "demo" })
	}

	if *demoMode {
		demo.Seed(st)
	}

	reg := engine.NewRegistry(st.Settings().Engine)
	h := hub.New(st, reg)
	h.Cal = hub.NewCalibrator(filepath.Join(dir, "calibration.json"))
	if st.Settings().Engine != "demo" {
		cfg := engine.DefaultRPCConfig()
		if *llamaBin != "" {
			cfg.BinDir = *llamaBin
		}
		if *models != "" {
			cfg.ModelDir = *models
		}
		h.RPC = engine.NewRPCManager(cfg)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.StartWorkers(ctx)

	srv := api.New(h, st, web.Handler(), *token)
	// Model file management is available in server mode too; the directory is
	// the same one -models points llama.cpp at, so downloads are deployable.
	// A relative path is resolved against the state directory rather than the
	// process working directory: the app is launched from a shortcut or the
	// installer, where the working directory is arbitrary.
	if *models != "" {
		modelsDir := *models
		if !filepath.IsAbs(modelsDir) {
			modelsDir = filepath.Join(dir, modelsDir)
		}
		_ = os.MkdirAll(modelsDir, 0o755)
		srv.Models = modelsmgr.New(modelsDir, *modelBudgetGB)
	}
	// The updater needs the headless coordinator to exit after launching the
	// installer; without this the old process kept running and the update
	// never replaced it.
	// Manual nodes are refreshed by probing their engine directly.
	h.ProbeManual = srv.ProbeManualNodes
	srv.SetRestartHook(func() {
		st.Flush()
		if h.Cal != nil {
			h.Cal.Flush()
		}
		os.Exit(0)
	})
	if *metrics {
		srv.SetMetrics(obs.New())
	}
	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           srv.Routes(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       0, // streaming responses are unbounded by design
		IdleTimeout:       120 * time.Second,
	}

	// The discovery listener needs the HTTP port. ":7777" and "0.0.0.0:7777"
	// both used to be trimmed as if they started with a colon; only the first
	// is.
	port := 0
	if _, p, err := net.SplitHostPort(*addr); err == nil {
		port, _ = strconv.Atoi(p)
	} else if strings.HasPrefix(*addr, ":") {
		port, _ = strconv.Atoi(strings.TrimPrefix(*addr, ":"))
	}
	if port != 0 {
		if err := srv.ServeDiscovery(port); err != nil {
			log.Printf("发现服务未启动: %v", err)
		}
	}

	go func() {
		fmt.Printf("\n  Lanhive 协调器已启动\n")
		// The banner must print a URL that actually works: ":7777" means
		// localhost:7777, while "127.0.0.1:7806" is already a host.
		base := *addr
		if strings.HasPrefix(base, ":") {
			base = "localhost" + base
		}
		fmt.Printf("  ├ 控制台   http://%s\n", base)
		fmt.Printf("  ├ 状态流   http://%s/api/stream\n", base)
		fmt.Printf("  ├ OpenAI   http://%s/v1/chat/completions\n", base)
		if *demoMode {
			fmt.Printf("  └ %s\n", demo.Describe(st))
		} else {
			fmt.Printf("  └ 等待节点接入（agent 运行: lanhive-agent -coordinator http://<本机IP>%s）\n", *addr)
		}
		fmt.Println()
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	fmt.Println("\n正在关闭…")
	shutdownCtx, c := context.WithTimeout(context.Background(), 3*time.Second)
	defer c()
	_ = httpSrv.Shutdown(shutdownCtx)
	cancel()
	st.Flush()
	if h.Cal != nil {
		h.Cal.Flush()
	}
	if h.RPC != nil {
		for _, d := range st.Deployments() {
			_ = h.RPC.Teardown(context.Background(), d)
		}
	}
}
