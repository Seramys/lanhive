package hub

import (
	"context"
	"testing"
	"time"

	"github.com/seramys/lanhive/server/internal/engine"
	"github.com/seramys/lanhive/server/internal/model"
	"github.com/seramys/lanhive/server/internal/store"
)

func replicaDeployment(id string, nodes ...string) *model.Deployment {
	return &model.Deployment{
		ID: id, ModelID: "m", ModelName: "m", Kind: "single", Engine: "fake",
		Nodes: nodes, ReplicaNodes: nodes, Status: model.DeployReady, TokPS: 20,
		CreatedAt: time.Now(),
	}
}

// A deployment with several replica hosts must be routed per host, not as a
// single engine: otherwise "3 replicas" could never actually share load.
func TestReplicaRoutingSpreadsAcrossHosts(t *testing.T) {
	f := &fakeAdapter{healthy: true, failFor: map[string]bool{}}
	h, st := newFakeHub(t, f)
	st.AddDeployment(replicaDeployment("dep1", "n1", "n2"))

	seen := map[string]int{}
	for i := 0; i < 6; i++ {
		// Distinct sessions: one session is deliberately sticky to one replica.
		dec, err := h.Route("m", "sess-"+string(rune('a'+i)), 100, nil)
		if err != nil {
			t.Fatal(err)
		}
		seen[dec.ReplicaNode]++
		h.release(dec.TargetKey, dec.Work)
	}
	if seen["n1"] == 0 || seen["n2"] == 0 {
		t.Fatalf("requests should spread over both replica hosts, got %v", seen)
	}
}

// One replica failing must not degrade the whole model: the other copy still
// serves, and the deployment stays ready.
func TestOneReplicaDownKeepsModelReady(t *testing.T) {
	f := &fakeAdapter{healthy: true, failFor: map[string]bool{}}
	h, st := newFakeHub(t, f)
	st.AddDeployment(replicaDeployment("dep1", "n1", "n2"))

	ctx := context.Background()
	for i := 0; i < 3; i++ {
		h.noteReplicaFailure("dep1|n1", "dep1")
	}
	if d, _ := st.Deployment("dep1"); d.Status != model.DeployReady {
		t.Fatalf("one dead replica should leave the model ready, got %s", d.Status)
	}
	dec, err := h.Route("m", "", 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if dec.ReplicaNode != "n2" {
		t.Fatalf("routing should avoid the dead replica, got %s", dec.ReplicaNode)
	}
	h.release(dec.TargetKey, dec.Work)

	// Taking the second one down too degrades the deployment.
	for i := 0; i < 3; i++ {
		h.noteReplicaFailure("dep1|n2", "dep1")
	}
	if d, _ := st.Deployment("dep1"); d.Status != model.DeployDegraded {
		t.Fatalf("all replicas down should degrade the deployment, got %s", d.Status)
	}
	// Recovery of one replica restores it.
	h.noteReplicaHealthy("dep1|n1", "dep1")
	if d, _ := st.Deployment("dep1"); d.Status != model.DeployReady {
		t.Fatalf("a healthy replica should restore the deployment, got %s", d.Status)
	}
	_ = ctx
}

func TestIdleUnloadFreesDeployment(t *testing.T) {
	f := &fakeAdapter{healthy: true, failFor: map[string]bool{}}
	h, st := newFakeHub(t, f)
	now := time.Now()
	d := replicaDeployment("dep1", "n1")
	d.ReadyAt = now.Add(-2 * time.Hour)
	d.CreatedAt = d.ReadyAt
	st.AddDeployment(d)
	set := st.Settings()
	set.IdleUnloadMin = 30
	st.SetSettings(set)

	h.checkIdle(now)
	if _, ok := st.Deployment("dep1"); ok {
		t.Fatal("a deployment idle past IdleUnloadMin should be unloaded")
	}

	// 0 disables idle unloading.
	st.AddDeployment(d)
	set.IdleUnloadMin = 0
	st.SetSettings(set)
	h.checkIdle(now)
	if _, ok := st.Deployment("dep1"); !ok {
		t.Fatal("IdleUnloadMin=0 must disable idle unloading")
	}
}

func TestAutoDeployOffDropsRestoredDeployments(t *testing.T) {
	st := store.New()
	st.UpsertNode(model.Node{ID: "n1", Name: "n1", Status: model.NodeOnline, Sharing: true})
	dep := replicaDeployment("dep1", "n1")
	dep.Restored = true
	st.AddDeployment(dep)
	set := st.Settings()
	set.AutoDeploy = false
	st.SetSettings(set)

	h := New(st, engine.NewRegistry("demo"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.StartWorkers(ctx)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := st.Deployment("dep1"); !ok {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("AutoDeploy=false should drop deployments restored from disk")
}
