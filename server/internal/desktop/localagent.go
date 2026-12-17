package desktop

// The local agent.
//
// The machine running the desktop app is part of its own mesh. Without this the
// coordinator started with an empty stage: it served an API, but nothing ever
// registered, so a first-time user saw "没有设备" and had to copy a command onto
// another PC before the product did anything.
//
// The agent runs in-process against 127.0.0.1. It is the same agent package the
// standalone binary uses, so a desktop node behaves exactly like a joined one:
// it probes hardware, heartbeats, and can host deployments.
//
// When the cluster's engine is a real one (ollama / llamacpp), the local agent
// supervises that engine itself. Previously it always ran with Engine "none",
// so a single-machine desktop cluster had no engine address at all and every
// deployment failed with "部署没有引擎地址".

import (
	"fmt"
	"time"

	"github.com/seramys/lanhive/server/internal/agent"
)

// localAgentConfig is what the desktop passes to the in-process agent.
type localAgentConfig struct {
	URL       string
	Token     string
	Engine    string // demo -> "none": the coordinator's registry serves
	BinDir    string
	Model     string
	ModelsDir string
}

// runLocalAgent joins this machine to the coordinator at cfg.URL. It blocks
// until stop is closed, then returns.
func runLocalAgent(cfg localAgentConfig, stop <-chan struct{}) {
	engine := cfg.Engine
	if engine == "" || engine == "demo" || engine == "auto" {
		engine = "none"
	}
	a := agent.New(agent.Config{
		Coordinator: cfg.URL,
		Token:       cfg.Token,
		Engine:      engine,
		// A real engine is started and watched here, so the desktop cluster is
		// servable without the user opening a terminal.
		Supervise: engine != "none",
		BinDir:    cfg.BinDir,
		Model:     cfg.Model,
		ModelsDir: cfg.ModelsDir,
		Share:     true,
		Interval:  5 * time.Second,
		Local:     true, // tagged "local" so the UI can label it 本机
	})

	done := make(chan struct{})
	go func() {
		if err := a.Run(); err != nil {
			fmt.Printf("本机节点未接入: %v\n", err)
		}
		close(done)
	}()

	select {
	case <-stop:
		// The process is exiting; the agent's goroutines go with it.
	case <-done:
	}
}
