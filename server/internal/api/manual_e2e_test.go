package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/seramys/lanhive/server/internal/engine"
	"github.com/seramys/lanhive/server/internal/hub"
	"github.com/seramys/lanhive/server/internal/store"
)

// End to end: a manual node (no agent) added by address must be deployable and
// must actually serve a completion through the gateway.
func TestManualNodeServesCompletion(t *testing.T) {
	var chatHits int
	ollama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			_, _ = w.Write([]byte(`{"models":[{"name":"llama3.1:8b"}]}`))
		case "/api/chat":
			chatHits++
			w.Header().Set("Content-Type", "application/x-ndjson")
			fmt.Fprint(w, `{"message":{"content":"你好"},"done":false}`+"\n")
			fmt.Fprint(w, `{"message":{"content":"，我是远端 Ollama"},"done":false}`+"\n")
			fmt.Fprint(w, `{"done":true,"prompt_eval_count":5,"eval_count":8}`+"\n")
		case "/api/generate":
			_, _ = w.Write([]byte(`{"done":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ollama.Close()

	st := store.New()
	h := hub.New(st, engine.NewRegistry("ollama"))
	srv := New(h, st, nil, "")
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()

	body := `{"address":"` + ollama.URL + `","name":"B机","engine":"ollama"}`
	resp, err := http.Post(ts.URL+"/api/nodes/manual", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	dr, err := http.Post(ts.URL+"/api/deploy", "application/json", strings.NewReader(`{"modelId":"llama3.1-8b"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer dr.Body.Close()
	if dr.StatusCode != 200 {
		var e map[string]any
		json.NewDecoder(dr.Body).Decode(&e)
		t.Fatalf("deploy failed: %v", e)
	}

	// Wait for ready.
	deadline := time.Now().Add(15 * time.Second)
	for {
		r, _ := http.Get(ts.URL + "/api/deployments")
		var ds []map[string]any
		json.NewDecoder(r.Body).Decode(&ds)
		r.Body.Close()
		if len(ds) > 0 && ds[0]["status"] == "ready" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("deployment never became ready: %v", ds)
		}
		time.Sleep(200 * time.Millisecond)
	}

	cr, err := http.Post(ts.URL+"/v1/chat/completions", "application/json",
		strings.NewReader(`{"model":"llama3.1-8b","messages":[{"role":"user","content":"hi"}],"max_tokens":16}`))
	if err != nil {
		t.Fatal(err)
	}
	defer cr.Body.Close()
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	json.NewDecoder(cr.Body).Decode(&out)
	if len(out.Choices) == 0 || !strings.Contains(out.Choices[0].Message.Content, "远端 Ollama") {
		t.Fatalf("expected the remote Ollama's answer, got %+v", out)
	}
	if chatHits == 0 {
		t.Fatal("the remote engine was never called")
	}
	if got := cr.Header.Get("X-Lanhive-Node"); !strings.HasPrefix(got, "manual-") {
		t.Fatalf("routed to %q, expected the manual node", got)
	}
	t.Logf("served by %s: %q", cr.Header.Get("X-Lanhive-Node"), out.Choices[0].Message.Content)
}
