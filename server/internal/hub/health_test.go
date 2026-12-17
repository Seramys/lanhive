package hub

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/seramys/lanhive/server/internal/engine"
	"github.com/seramys/lanhive/server/internal/model"
	"github.com/seramys/lanhive/server/internal/store"
)

type fakeAdapter struct {
	mu      sync.Mutex
	healthy bool
	failFor map[string]bool
}

func (f *fakeAdapter) Name() string { return "fake" }

func (f *fakeAdapter) Healthy(ctx context.Context, dep model.Deployment) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.healthy
}

func (f *fakeAdapter) Chat(ctx context.Context, dep model.Deployment, req engine.ChatRequest) <-chan engine.Chunk {
	out := make(chan engine.Chunk, 4)
	go func() {
		defer close(out)
		f.mu.Lock()
		fail := f.failFor[dep.ID]
		f.mu.Unlock()
		if fail {
			out <- engine.Chunk{Err: errors.New("engine down")}
			return
		}
		out <- engine.Chunk{Text: "hello"}
		out <- engine.Chunk{Text: " world"}
		out <- engine.Chunk{Usage: &engine.Usage{CompletionTokens: 2}}
	}()
	return out
}

func newFakeHub(t *testing.T, f *fakeAdapter) (*Hub, *store.Store) {
	t.Helper()
	st := store.New()
	for _, id := range []string{"n1", "n2"} {
		st.UpsertNode(model.Node{ID: id, Name: id, Status: model.NodeOnline, Sharing: true})
	}
	reg := engine.NewRegistry("demo")
	reg.Register("fake", f)
	h := New(st, reg)
	return h, st
}

func TestHealthLoopDegradesAndRestores(t *testing.T) {
	f := &fakeAdapter{healthy: false, failFor: map[string]bool{}}
	h, st := newFakeHub(t, f)
	st.AddDeployment(&model.Deployment{
		ID: "dep1", ModelID: "m", ModelName: "m", Kind: "single", Engine: "fake",
		Nodes: []string{"n1"}, Status: model.DeployReady, TokPS: 20, CreatedAt: time.Now(),
	})
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		h.CheckHealth(ctx)
	}
	if d, _ := st.Deployment("dep1"); d.Status != model.DeployDegraded {
		t.Fatalf("three failed probes should degrade the deployment, got %s", d.Status)
	}
	f.mu.Lock()
	f.healthy = true
	f.mu.Unlock()
	h.CheckHealth(ctx)
	if d, _ := st.Deployment("dep1"); d.Status != model.DeployReady {
		t.Fatalf("a healthy probe should restore the deployment, got %s", d.Status)
	}
}

func TestOfflineNodeDegradesDeployment(t *testing.T) {
	f := &fakeAdapter{healthy: true, failFor: map[string]bool{}}
	h, st := newFakeHub(t, f)
	st.AddDeployment(&model.Deployment{
		ID: "dep1", ModelID: "m", ModelName: "m", Kind: "single", Engine: "fake",
		Nodes: []string{"n1"}, Status: model.DeployReady, TokPS: 20, CreatedAt: time.Now(),
	})
	st.SetNodeStatus("n1", model.NodeOffline)
	h.CheckHealth(context.Background())
	if d, _ := st.Deployment("dep1"); d.Status != model.DeployDegraded {
		t.Fatalf("deployment on an offline node should be degraded, got %s", d.Status)
	}
}

func TestFailedReplicaRetriesOnAnother(t *testing.T) {
	f := &fakeAdapter{healthy: true, failFor: map[string]bool{"dep_bad": true}}
	h, st := newFakeHub(t, f)
	now := time.Now()
	st.AddDeployment(&model.Deployment{
		ID: "dep_bad", ModelID: "m", ModelName: "m", Kind: "single", Engine: "fake",
		Nodes: []string{"n1"}, Status: model.DeployReady, TokPS: 80, CreatedAt: now,
	})
	st.AddDeployment(&model.Deployment{
		ID: "dep_good", ModelID: "m", ModelName: "m", Kind: "single", Engine: "fake",
		Nodes: []string{"n2"}, Status: model.DeployReady, TokPS: 10, CreatedAt: now,
	})
	ctx := context.Background()
	events, dec, err := h.CompleteWithRoute(ctx, "m", "sess", engine.ChatRequest{
		Model: "m", Messages: []engine.ChatMessage{{Role: "user", Content: "hi"}}, MaxTokens: 16,
	})
	if err != nil {
		t.Fatalf("request should fail over to the healthy replica, got %v", err)
	}
	if dec.Deployment.ID != "dep_good" {
		t.Fatalf("expected failover to dep_good, routed to %s", dec.Deployment.ID)
	}
	text := ""
	var gotRoute bool
	for ev := range events {
		if ev.Route != nil {
			gotRoute = true
		}
		text += ev.Delta
	}
	if !gotRoute || text != "hello world" {
		t.Fatalf("unexpected stream: route=%v text=%q", gotRoute, text)
	}
}

// Embedding must fail over to another healthy replica, like chat does.
func TestEmbeddingFailsOverToHealthyReplica(t *testing.T) {
	f := &fakeEmbedAdapter{failFor: map[string]bool{"dep_bad": true}}
	h, st := newFakeHubWith(t, f)
	now := time.Now()
	st.AddDeployment(&model.Deployment{
		ID: "dep_bad", ModelID: "m", ModelName: "m", Kind: "single", Engine: "fake",
		Nodes: []string{"n1"}, Status: model.DeployReady, TokPS: 80, CreatedAt: now,
	})
	st.AddDeployment(&model.Deployment{
		ID: "dep_good", ModelID: "m", ModelName: "m", Kind: "single", Engine: "fake",
		Nodes: []string{"n2"}, Status: model.DeployReady, TokPS: 10, CreatedAt: now,
	})
	vecs, dec, err := h.Embed(context.Background(), "m", "sess", []string{"hello"})
	if err != nil {
		t.Fatalf("embedding should fail over: %v", err)
	}
	if dec.Deployment.ID != "dep_good" {
		t.Fatalf("expected failover to dep_good, routed to %s", dec.Deployment.ID)
	}
	if len(vecs) != 1 || len(vecs[0]) != 4 {
		t.Fatalf("unexpected embedding shape: %v", vecs)
	}
}

type fakeEmbedAdapter struct {
	failFor map[string]bool
}

func (f *fakeEmbedAdapter) Name() string                                   { return "fake" }
func (f *fakeEmbedAdapter) Healthy(context.Context, model.Deployment) bool { return true }
func (f *fakeEmbedAdapter) Chat(context.Context, model.Deployment, engine.ChatRequest) <-chan engine.Chunk {
	out := make(chan engine.Chunk, 1)
	close(out)
	return out
}
func (f *fakeEmbedAdapter) Embed(_ context.Context, dep model.Deployment, input []string) ([][]float64, error) {
	if f.failFor[dep.ID] {
		return nil, fmt.Errorf("engine down")
	}
	out := make([][]float64, len(input))
	for i := range out {
		out[i] = []float64{1, 0, 0, 0}
	}
	return out, nil
}

// newFakeHubWith is newFakeHub with a caller-supplied adapter, so a test can
// use one that implements Embedder.
func newFakeHubWith(t *testing.T, a engine.Adapter) (*Hub, *store.Store) {
	t.Helper()
	st := store.New()
	st.UpsertNode(model.Node{ID: "n1", Name: "n1", Status: model.NodeOnline, Sharing: true})
	st.UpsertNode(model.Node{ID: "n2", Name: "n2", Status: model.NodeOnline, Sharing: true})
	reg := engine.NewRegistry("demo")
	reg.Register("fake", a)
	h := New(st, reg)
	return h, st
}
