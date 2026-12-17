package hub

import (
	"context"
	"testing"
	"time"

	"github.com/seramys/lanhive/server/internal/engine"
	"github.com/seramys/lanhive/server/internal/model"
	"github.com/seramys/lanhive/server/internal/store"
)

func TestRemoteLoadTargetsRequireCapabilityAndFile(t *testing.T) {
	st := store.New()
	st.UpsertNode(model.Node{
		ID: "n1", Name: "n1", Status: model.NodeOnline, Sharing: true,
		Capabilities: []string{"load"},
		ModelFiles:   []string{"qwen2.5-32b-Q4_K_M.gguf"},
	})
	st.UpsertNode(model.Node{ID: "n2", Name: "n2", Status: model.NodeOnline, Sharing: true}) // no capability
	h := New(st, engine.NewRegistry("demo"))

	dep := model.Deployment{ID: "dep1", ModelID: "qwen2.5-32b", Quant: "Q4_K_M", Kind: "offload", Nodes: []string{"n1"}}
	targets, ok := h.remoteLoadTargets(dep)
	if !ok || len(targets) != 1 || targets[0].nodeID != "n1" {
		t.Fatalf("expected remote target n1, got %+v ok=%v", targets, ok)
	}
	if targets[0].gguf != "qwen2.5-32b-Q4_K_M.gguf" {
		t.Fatalf("wrong gguf: %s", targets[0].gguf)
	}

	// A node without the model file cannot be remote-loaded.
	dep.Nodes = []string{"n2"}
	if _, ok := h.remoteLoadTargets(dep); ok {
		t.Fatal("node without capability/file must not be a remote target")
	}
}

func TestMatchGGUFPrefersQuant(t *testing.T) {
	files := []string{"qwen2.5-32b-Q8_0.gguf", "qwen2.5-32b-Q4_K_M.gguf"}
	if got := matchGGUF(files, "qwen2.5-32b", "Q4_K_M"); got != "qwen2.5-32b-Q4_K_M.gguf" {
		t.Fatalf("expected Q4 file, got %s", got)
	}
	if got := matchGGUF([]string{"llama3.1-8b-Q4_K_M.gguf"}, "llama3.1-8b", "Q5_K_M"); got != "llama3.1-8b-Q4_K_M.gguf" {
		t.Fatalf("expected fallback to any matching model file, got %s", got)
	}
}

func TestWaitRemoteLoadsCompletes(t *testing.T) {
	st := store.New()
	st.UpsertNode(model.Node{ID: "n1", Name: "n1", Status: model.NodeOnline, Sharing: true,
		Capabilities: []string{"load"}, ModelFiles: []string{"m-Q4_K_M.gguf"}})
	st.AddDeployment(&model.Deployment{
		ID: "dep1", ModelID: "m", ModelName: "M", Kind: "single", Engine: "agent",
		Nodes: []string{"n1"}, ReplicaNodes: []string{"n1"}, Status: model.DeployLoading, NGL: 20,
	})
	h := New(st, engine.NewRegistry("demo"))
	plan := model.Plan{ModelID: "m", ModelName: "M", Chosen: model.PlanOption{Label: "单机全量", TokPS: 10, Tier: 2, Kind: "single"}}

	go h.waitRemoteLoads(context.Background(), "dep1", []remoteTarget{{nodeID: "n1", gguf: "m-Q4_K_M.gguf"}}, plan)

	// Simulate the agent reporting the loaded engine on its next heartbeat.
	time.Sleep(100 * time.Millisecond)
	n, _ := st.Node("n1")
	n.EngineLoads = map[string]string{"dep1": "http://127.0.0.1:8123"}
	st.UpsertNode(n)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		d, ok := st.Deployment("dep1")
		if ok && d.Status == model.DeployReady && d.EngineAddr == "http://127.0.0.1:8123" && d.LoadedByAgent {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	d, _ := st.Deployment("dep1")
	t.Fatalf("remote load should complete: %+v", d)
}

// A remote agent that still reports a loopback engine address must be dialled
// at its LAN address, not at the coordinator's own loopback.
func TestLoopbackEngineAddrIsRewritten(t *testing.T) {
	cases := []struct{ addr, host, want string }{
		{"http://127.0.0.1:11434", "192.168.1.21", "http://192.168.1.21:11434"},
		{"http://localhost:8080", "192.168.1.22", "http://192.168.1.22:8080"},
		{"http://[::1]:8080", "192.168.1.23", "http://192.168.1.23:8080"},
		{"http://192.168.1.30:8080", "192.168.1.31", "http://192.168.1.30:8080"},
		{"http://127.0.0.1:11434", "", "http://127.0.0.1:11434"},
	}
	for _, c := range cases {
		if got := rewriteLoopback(c.addr, c.host); got != c.want {
			t.Fatalf("rewriteLoopback(%q, %q) = %q, want %q", c.addr, c.host, got, c.want)
		}
	}
}
