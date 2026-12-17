// Package desktop turns the coordinator into a self-contained desktop
// application: it starts the HTTP server on a free local port, opens a native
// WebView2 window pointed at it, and shuts everything down when the window
// closes. No browser, no terminal, no manual port.
package desktop

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/seramys/lanhive/server/internal/api"
	"github.com/seramys/lanhive/server/internal/demo"
	"github.com/seramys/lanhive/server/internal/engine"
	"github.com/seramys/lanhive/server/internal/hub"
	"github.com/seramys/lanhive/server/internal/model"
	"github.com/seramys/lanhive/server/internal/models"
	"github.com/seramys/lanhive/server/internal/store"
)

// Options configures the desktop app.
type Options struct {
	Title    string
	Width    int
	Height   int
	Demo     bool
	Engine   string
	Token    string
	DataDir  string
	LlamaBin string
	Models   string
	// LocalModel is the GGUF the local agent supervises when the engine is
	// llamacpp. Empty means the agent waits for a coordinator load command.
	LocalModel string
	// ModelBudgetGB caps downloaded GGUF files; 0 means no cap.
	ModelBudgetGB float64
	// DevURL, when set, points the window at a running dev server instead of
	// starting the embedded one (useful while iterating on the frontend).
	DevURL string
	// NoLocalAgent skips joining this machine to its own cluster. Tests and
	// headless runs use it; the desktop app leaves it false so the stage shows
	// the computer the app is running on.
	NoLocalAgent bool
}

// Run starts the app and blocks until the window is closed.
func Run(opts Options, web http.Handler) error {
	if opts.Title == "" {
		opts.Title = "Lanhive"
	}
	if opts.Width == 0 {
		opts.Width = 1440
	}
	if opts.Height == 0 {
		opts.Height = 920
	}
	if opts.DataDir == "" {
		opts.DataDir = defaultDataDir()
	}
	_ = os.MkdirAll(opts.DataDir, 0o755)

	url := opts.DevURL
	var shutdown func()

	if url == "" {
		st := store.New()
		st.Load(filepath.Join(opts.DataDir, "lanhive-state.json"))
		set := st.Settings()
		if opts.Engine != "" {
			set.Engine = opts.Engine
		} else if set.Engine == "" || set.Engine == "auto" {
			// No real backend configured: the demo adapter serves so the app is
			// usable, but no fake nodes are invented. Real nodes that join with
			// their own engine address take over per-deployment.
			set.Engine = "demo"
		}
		st.SetSettings(set)

		if opts.Demo {
			demo.Seed(st)
		}

		reg := engine.NewRegistry(st.Settings().Engine)
		h := hub.New(st, reg)
		h.Cal = hub.NewCalibrator(filepath.Join(opts.DataDir, "calibration.json"))
		if st.Settings().Engine != "demo" {
			cfg := engine.DefaultRPCConfig()
			if opts.LlamaBin != "" {
				cfg.BinDir = opts.LlamaBin
			}
			if opts.Models != "" {
				cfg.ModelDir = opts.Models
			}
			h.RPC = engine.NewRPCManager(cfg)
		}

		ctx, cancel := context.WithCancel(context.Background())
		h.StartWorkers(ctx)

		// Bind to every interface so other machines on the LAN can join. The
		// window still opens at 127.0.0.1; the LAN address is what agents use.
		// A listener the shell owns can be swapped when the operator changes
		// the listen address, so that setting no longer needs a restart.
		bind := st.Settings().Listen
		if bind == "" {
			bind = "0.0.0.0"
		}
		ln, err := net.Listen("tcp", bind+":0")
		if err != nil {
			cancel()
			return fmt.Errorf("无法监听 %s: %w", bind, err)
		}
		port := ln.Addr().(*net.TCPAddr).Port
		srv := api.New(h, st, web, opts.Token)
		// A desktop cluster listens on the LAN, so it starts with an access
		// token already generated: the loopback UI keeps working, and anything
		// arriving from another machine must present it. The token is shown in
		// Settings so the user can hand it to a client.
		srv.EnsureAuthToken()
		// The updater launches the installer, then needs this process to exit
		// so its files can be replaced. The window close path does exactly
		// that, and it also flushes state first.
		// Manual nodes are refreshed by probing their engine directly.
		h.ProbeManual = srv.ProbeManualNodes
		srv.SetRestartHook(quitAfterUpdate)
		httpSrv := &http.Server{Handler: srv.Routes(), ReadHeaderTimeout: 10 * time.Second}

		// Model file management: downloads go into the same models directory
		// the local agent scans, so a downloaded GGUF is deployable at once.
		modelsDir := opts.Models
		if modelsDir == "" {
			modelsDir = filepath.Join(opts.DataDir, "models")
		}
		_ = os.MkdirAll(modelsDir, 0o755)
		srv.Models = models.New(modelsDir, opts.ModelBudgetGB)

		go func() {
			if err := httpSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
				log.Printf("server: %v", err)
			}
		}()

		// Engine changes apply live: the hub swaps its registry fallback and
		// gains an RPC manager without a restart.
		srv.SetSettingsHook(func(before, after model.Settings) {
			// Listen changes cannot move an already-bound socket in place. The
			// new address takes effect on the next launch; the UI says so.
			if before.Listen != after.Listen {
				log.Printf("监听地址将在下次启动时生效: %s", after.Listen)
			}
		})

		// Answer LAN discovery probes so a new device finds us with no config.
		if err := srv.ServeDiscovery(port); err != nil {
			log.Printf("发现服务未启动: %v", err)
		}

		// The machine running the desktop app is itself a device in the mesh.
		// Without this the stage was empty on first launch: the coordinator
		// served an API but never joined its own cluster.
		agentStop := make(chan struct{})
		if !opts.NoLocalAgent {
			go runLocalAgent(localAgentConfig{
				URL:       fmt.Sprintf("http://127.0.0.1:%d", port),
				Token:     srv.EnrollToken(),
				Engine:    st.Settings().Engine,
				BinDir:    opts.LlamaBin,
				Model:     opts.LocalModel,
				ModelsDir: opts.Models,
			}, agentStop)
		}

		url = fmt.Sprintf("http://127.0.0.1:%d", port)
		fmt.Printf("Lanhive 桌面端已启动: %s\n", url)

		shutdown = func() {
			close(agentStop)
			cancel()
			shutdownCtx, c := context.WithTimeout(context.Background(), 3*time.Second)
			defer c()
			_ = httpSrv.Shutdown(shutdownCtx)
			st.Flush()
			h.Cal.Flush()
			if h.RPC != nil {
				for _, d := range st.Deployments() {
					_ = h.RPC.Teardown(context.Background(), d)
				}
			}
		}
		// The updater's restart path must run the same shutdown, not os.Exit.
		setQuitFunc(shutdown)
	} else {
		shutdown = func() {}
	}
	defer shutdown()

	return openWindow(url, opts.Title, opts.Width, opts.Height)
}

func defaultDataDir() string {
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		base = "."
	}
	return filepath.Join(base, "Lanhive")
}
