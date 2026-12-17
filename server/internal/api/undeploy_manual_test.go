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

// Undeploying a manual node's deployment must not unload the remote engine —
// that model may belong to whoever runs the machine.
func TestUndeployManualNodeDoesNotTouchRemoteEngine(t *testing.T) {
	var generateCalls int
	ollama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			_, _ = w.Write([]byte(`{"models":[{"name":"llama3.1:8b"}]}`))
		case "/api/generate":
			generateCalls++
			_, _ = w.Write([]byte(`{"done":true}`))
		case "/api/chat":
			w.Header().Set("Content-Type", "application/x-ndjson")
			fmt.Fprint(w, `{"message":{"content":"ok"},"done":false}`+"\n")
			fmt.Fprint(w, `{"done":true,"eval_count":1}`+"\n")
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

	resp, _ := http.Post(ts.URL+"/api/nodes/manual", "application/json",
		strings.NewReader(`{"address":"`+ollama.URL+`","name":"B","engine":"ollama"}`))
	resp.Body.Close()
	dr, _ := http.Post(ts.URL+"/api/deploy", "application/json", strings.NewReader(`{"modelId":"llama3.1-8b"}`))
	var dep struct {
		ID string `json:"id"`
	}
	json.NewDecoder(dr.Body).Decode(&dep)
	dr.Body.Close()

	// Wait for ready so the deployment is real.
	deadline := time.Now().Add(10 * time.Second)
	for {
		r, _ := http.Get(ts.URL + "/api/deployments")
		var ds []map[string]any
		json.NewDecoder(r.Body).Decode(&ds)
		r.Body.Close()
		if len(ds) > 0 && ds[0]["status"] == "ready" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("deployment never became ready")
		}
		time.Sleep(150 * time.Millisecond)
	}
	before := generateCalls

	req, _ := http.NewRequest("DELETE", ts.URL+"/api/deploy/"+dep.ID, nil)
	r2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r2.Body.Close()
	time.Sleep(300 * time.Millisecond)

	if generateCalls != before {
		t.Fatalf("undeploy called the remote engine %d extra times; it must not touch it", generateCalls-before)
	}
	if _, ok := st.Deployment(dep.ID); ok {
		t.Fatal("the deployment record should be gone")
	}
}
