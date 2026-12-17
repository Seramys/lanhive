package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/seramys/lanhive/server/internal/engine"
	"github.com/seramys/lanhive/server/internal/hub"
	"github.com/seramys/lanhive/server/internal/store"
)

// A machine that already runs Ollama can be added by address, with no agent.
func TestAddManualOllamaNode(t *testing.T) {
	ollama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tags" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"models":[{"name":"qwen2.5:7b"},{"name":"llama3.1:8b"}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer ollama.Close()

	st := store.New()
	h := hub.New(st, engine.NewRegistry("demo"))
	srv := New(h, st, nil, "")
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()

	body := `{"address":"` + ollama.URL + `","name":"书房PC","engine":"ollama"}`
	resp, err := http.Post(ts.URL+"/api/nodes/manual", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("add failed: HTTP %d %s", resp.StatusCode, b)
	}
	var out struct {
		ID string `json:"id"`
	}
	json.NewDecoder(resp.Body).Decode(&out)
	n, ok := st.Node(out.ID)
	if !ok {
		t.Fatal("node was not stored")
	}
	if !n.Manual || n.Status != "online" || n.Engine != "ollama" {
		t.Fatalf("unexpected node: %+v", n)
	}
	if len(n.ModelFiles) != 2 {
		t.Fatalf("expected 2 models discovered, got %v", n.ModelFiles)
	}
	// No agent means it cannot be asked to load a model.
	for _, c := range n.Capabilities {
		if c == "load" {
			t.Fatal("a manual node must not advertise the load capability")
		}
	}
}

// A wrong address is rejected immediately instead of producing a node that
// silently never becomes ready.
func TestAddManualNodeRejectsUnreachable(t *testing.T) {
	st := store.New()
	h := hub.New(st, engine.NewRegistry("demo"))
	srv := New(h, st, nil, "")
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()

	body := `{"address":"http://127.0.0.1:1","engine":"ollama"}`
	resp, err := http.Post(ts.URL+"/api/nodes/manual", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("an unreachable engine should be a 400, got %d", resp.StatusCode)
	}
}
