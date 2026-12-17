package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/seramys/lanhive/server/internal/engine"
	"github.com/seramys/lanhive/server/internal/hub"
	"github.com/seramys/lanhive/server/internal/store"
)

// Can the planner actually place a model on a manually added node?
func TestManualNodeCanHostDeployment(t *testing.T) {
	ollama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tags" {
			_, _ = w.Write([]byte(`{"models":[{"name":"llama3.1:8b"}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer ollama.Close()

	st := store.New()
	h := hub.New(st, engine.NewRegistry("ollama"))
	srv := New(h, st, nil, "")
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()

	body := `{"address":"` + ollama.URL + `","name":"B机","engine":"ollama"}`
	resp, _ := http.Post(ts.URL+"/api/nodes/manual", "application/json", strings.NewReader(body))
	resp.Body.Close()

	// Ask the planner where llama3.1-8b would go.
	pr, err := http.Get(ts.URL + "/api/plan/llama3.1-8b")
	if err != nil {
		t.Fatal(err)
	}
	defer pr.Body.Close()
	var plan struct {
		Chosen struct {
			Kind   string   `json:"kind"`
			Viable bool     `json:"viable"`
			Nodes  []string `json:"nodes"`
			Reason string   `json:"reason"`
		} `json:"chosen"`
	}
	json.NewDecoder(pr.Body).Decode(&plan)
	t.Logf("chosen: kind=%s viable=%v nodes=%v reason=%s", plan.Chosen.Kind, plan.Chosen.Viable, plan.Chosen.Nodes, plan.Chosen.Reason)
	if !plan.Chosen.Viable {
		t.Fatalf("BUG: a manually added node cannot host any model: %s", plan.Chosen.Reason)
	}
}
