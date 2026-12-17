package store

import (
	"testing"
	"time"

	"github.com/seramys/lanhive/server/internal/model"
)

// A node that was marked offline must come back online on its next heartbeat.
// Before this test existed, UpsertNode copied the old status, so one Wi-Fi
// hiccup left the device offline until the coordinator restarted.
func TestHeartbeatRestoresOfflineNode(t *testing.T) {
	s := New()
	s.UpsertNode(model.Node{ID: "n1", Name: "n1", Host: "10.0.0.5", Status: model.NodeOnline, Sharing: true})
	s.mu.Lock()
	s.nodes["n1"].LastSeen = time.Now().Add(-time.Minute)
	s.mu.Unlock()
	s.MarkStale(45 * time.Second)
	if n, _ := s.Node("n1"); n.Status != model.NodeOffline {
		t.Fatalf("precondition: expected offline, got %s", n.Status)
	}
	s.UpsertNode(model.Node{ID: "n1", Name: "n1", Host: "10.0.0.5"})
	if n, _ := s.Node("n1"); n.Status != model.NodeOnline {
		t.Fatalf("a heartbeating node must be online, got %s", n.Status)
	}
}

// A node the operator put to sleep must stay asleep when it heartbeats.
func TestHeartbeatKeepsSleepingNodeAsleep(t *testing.T) {
	s := New()
	s.UpsertNode(model.Node{ID: "n1", Name: "n1", Status: model.NodeOnline, Sharing: true})
	s.SetNodeSharing("n1", false)
	s.UpsertNode(model.Node{ID: "n1", Name: "n1"})
	if n, _ := s.Node("n1"); n.Status != model.NodeSleep {
		t.Fatalf("a sleeping node must stay asleep, got %s", n.Status)
	}
}

// Node secrets survive a restart, so a joining token cannot impersonate a
// node that has already registered.
func TestNodeSecretPersists(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/state.json"
	s := New()
	s.Load(path)
	s.UpsertNode(model.Node{ID: "n1", Name: "n1", Status: model.NodeOnline})
	s.SetNodeSecret("n1", "s3cret")
	s.Flush()

	s2 := New()
	s2.Load(path)
	if got := s2.NodeSecret("n1"); got != "s3cret" {
		t.Fatalf("secret should survive a restart, got %q", got)
	}
	if n, ok := s2.Node("n1"); !ok || n.Status != model.NodeOffline {
		t.Fatalf("restored nodes start offline, got %+v ok=%v", n, ok)
	}
}

// Removing a node must clean replica and split bookkeeping, or a deployment
// keeps pointing at a host that no longer exists.
func TestRemoveNodeClearsDeploymentRefs(t *testing.T) {
	s := New()
	s.UpsertNode(model.Node{ID: "n1", Name: "n1", Status: model.NodeOnline, Sharing: true})
	s.UpsertNode(model.Node{ID: "n2", Name: "n2", Status: model.NodeOnline, Sharing: true})
	s.AddDeployment(&model.Deployment{
		ID: "d1", ModelID: "m", Nodes: []string{"n1", "n2"}, ReplicaNodes: []string{"n1", "n2"},
		ReplicaAddrs: map[string]string{"n1": "http://a", "n2": "http://b"},
		LayerSplit:   map[string]int{"n1": 10, "n2": 20},
		Stages:       []model.Stage{{NodeID: "n1", Layers: 10}, {NodeID: "n2", Layers: 20}},
		Status:       model.DeployReady,
	})
	s.RemoveNode("n1")
	d, _ := s.Deployment("d1")
	if len(d.Nodes) != 1 || d.Nodes[0] != "n2" {
		t.Fatalf("nodes should drop n1: %v", d.Nodes)
	}
	if _, ok := d.ReplicaAddrs["n1"]; ok {
		t.Fatal("replica address for a removed node should be gone")
	}
	if _, ok := d.LayerSplit["n1"]; ok {
		t.Fatal("layer split for a removed node should be gone")
	}
	if len(d.Stages) != 1 || d.Stages[0].NodeID != "n2" {
		t.Fatalf("stages should drop n1: %+v", d.Stages)
	}
}
