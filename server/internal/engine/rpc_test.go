package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/seramys/lanhive/server/internal/model"
)

func TestResolveModelPrefersExactQuant(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"qwen2.5-32b-Q4_K_M.gguf", "qwen2.5-32b-Q8_0.gguf", "other.gguf"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m := NewRPCManager(RPCConfig{ModelDir: dir})
	got, err := m.resolveModel(model.Deployment{ModelID: "qwen2.5-32b", Quant: "Q8_0"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(got, "qwen2.5-32b-Q8_0.gguf") {
		t.Fatalf("expected the Q8_0 file, got %s", filepath.Base(got))
	}
}

func TestResolveModelFallsBackToIdMatch(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "qwen25-32b-instruct-q4.gguf"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := NewRPCManager(RPCConfig{ModelDir: dir})
	got, err := m.resolveModel(model.Deployment{ModelID: "qwen2.5-32b", Quant: "Q4_K_M"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "qwen25-32b-instruct") {
		t.Fatalf("fallback match failed, got %s", got)
	}
}

func TestResolveModelReportsMissing(t *testing.T) {
	dir := t.TempDir()
	m := NewRPCManager(RPCConfig{ModelDir: dir})
	if _, err := m.resolveModel(model.Deployment{ModelID: "nope", Quant: "Q4_K_M"}); err == nil {
		t.Fatal("expected an error when no GGUF matches")
	}
}

func TestProvisionRequiresTwoStages(t *testing.T) {
	m := NewRPCManager(RPCConfig{ModelDir: t.TempDir()})
	err := m.Provision(context.Background(), model.Deployment{
		ID: "d", Stages: []model.Stage{{NodeID: "a", Layers: 40}},
	})
	if err == nil || !strings.Contains(err.Error(), "2 个阶段") {
		t.Fatalf("a split with one stage must be rejected, got %v", err)
	}
}

func TestProvisionWithoutBinariesFailsClearly(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "m-Q4_K_M.gguf"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := NewRPCManager(RPCConfig{
		BinDir:   filepath.Join(dir, "no-binaries-here"),
		ModelDir: dir,
	})
	err := m.Provision(context.Background(), model.Deployment{
		ID: "d", ModelID: "m", Quant: "Q4_K_M",
		Stages: []model.Stage{{NodeID: "a", Layers: 40}, {NodeID: "b", Layers: 40}},
	})
	if err == nil {
		t.Fatal("expected a missing-binary error")
	}
	if !strings.Contains(err.Error(), "找不到") {
		t.Fatalf("error should name the missing tool, got %v", err)
	}
}

func TestChatWithoutProvisionReportsNotReady(t *testing.T) {
	m := NewRPCManager(RPCConfig{})
	ch := m.Chat(context.Background(), model.Deployment{ID: "absent"}, ChatRequest{})
	var got error
	for c := range ch {
		if c.Err != nil {
			got = c.Err
		}
	}
	if got == nil {
		t.Fatal("an unprovisioned split must report an error rather than hang")
	}
}
