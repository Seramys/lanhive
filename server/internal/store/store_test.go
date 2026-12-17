package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/seramys/lanhive/server/internal/model"
)

func TestLoadRestoresDeploymentsAsDegraded(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	raw := `{
  "deployments": [
    {"id":"dep_1","modelId":"qwen2.5-32b","modelName":"Qwen","quant":"Q4_K_M","kind":"single",
     "nodes":["n1"],"status":"ready","tokps":20,"createdAt":"2026-01-01T00:00:00Z"}
  ],
  "jobs": [],
  "traces": []
}`
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	s := New()
	s.Load(path)
	d, ok := s.Deployment("dep_1")
	if !ok {
		t.Fatal("deployment should be restored from disk")
	}
	if d.Status != model.DeployDegraded {
		t.Fatalf("restored deployment must start degraded until health check passes, got %s", d.Status)
	}
	// Snapshot derives each node's deployment list from the deployments.
	s.UpsertNode(model.Node{ID: "n1", Name: "node", Status: model.NodeOnline, Sharing: true})
	snap := s.Snapshot()
	if len(snap.Nodes) != 1 || len(snap.Nodes[0].Deployments) != 1 || snap.Nodes[0].Deployments[0] != "dep_1" {
		t.Fatalf("node deployments should be derived from live deployments, got %+v", snap.Nodes)
	}
}

func TestRollDayResetsTodayCounters(t *testing.T) {
	s := New()
	s.RecordRequest(42)
	if s.Snapshot().Stats.RequestsToday != 1 || s.Snapshot().Stats.TokensToday != 42 {
		t.Fatalf("counters not recorded")
	}
	s.mu.Lock()
	s.statsDay = time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	s.mu.Unlock()
	s.RollDay()
	st := s.Snapshot().Stats
	if st.RequestsToday != 0 || st.TokensToday != 0 {
		t.Fatalf("counters must reset on a new day, got %d/%d", st.RequestsToday, st.TokensToday)
	}
}

func TestCommandQueueDrains(t *testing.T) {
	s := New()
	s.PushCommand("n1", model.Command{ID: "dep1", Action: "load", GGUF: "m.gguf", NGL: 20})
	s.PushCommand("n1", model.Command{ID: "dep2", Action: "unload"})
	cmds := s.DrainCommands("n1")
	if len(cmds) != 2 || cmds[0].Action != "load" || cmds[1].Action != "unload" {
		t.Fatalf("unexpected commands: %+v", cmds)
	}
	if again := s.DrainCommands("n1"); len(again) != 0 {
		t.Fatalf("commands should be drained once, got %+v", again)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	s := New()
	s.Load(path)
	s.AddJob(&model.Job{ID: "job_1", ModelID: "llama3.1-8b", Prompt: "hi", Status: model.JobQueued})
	s.save()

	loaded := New()
	loaded.Load(path)
	j, ok := loaded.Job("job_1")
	if !ok || j.Prompt != "hi" {
		t.Fatalf("job should survive save/load, got %+v ok=%v", j, ok)
	}
}
