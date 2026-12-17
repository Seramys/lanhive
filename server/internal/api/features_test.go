package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/seramys/lanhive/server/internal/engine"
	"github.com/seramys/lanhive/server/internal/hub"
	"github.com/seramys/lanhive/server/internal/model"
	"github.com/seramys/lanhive/server/internal/store"
)

// The mode toggle must persist to the server and affect planning: local mode
// forbids cross-node splits.
func TestModePersistsAndDisablesSplit(t *testing.T) {
	ts := newTestServer(t)

	body := strings.NewReader(`{"mode":"local"}`)
	resp, err := http.Post(ts.URL+"/api/mode", "application/json", body)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("set mode: HTTP %d", resp.StatusCode)
	}

	r, err := http.Get(ts.URL + "/api/settings")
	if err != nil {
		t.Fatal(err)
	}
	var st model.Settings
	json.NewDecoder(r.Body).Decode(&st)
	r.Body.Close()
	if st.Mode != "local" {
		t.Fatalf("mode should persist as local, got %q", st.Mode)
	}

	// A plain plan (no mode param) must use the persisted local mode.
	r, err = http.Get(ts.URL + "/api/plan/qwen2.5-72b")
	if err != nil {
		t.Fatal(err)
	}
	var plan model.Plan
	json.NewDecoder(r.Body).Decode(&plan)
	r.Body.Close()
	if plan.Mode != "local" {
		t.Fatalf("plan should run in local mode, got %q", plan.Mode)
	}
	for _, o := range plan.Options {
		if o.Kind == "split" && o.Viable {
			t.Fatalf("local mode must not offer a viable split: %+v", o)
		}
	}

	// Deploy carries the mode through to the deployment record.
	depBody := strings.NewReader(`{"modelId":"llama3.1-8b"}`)
	r, err = http.Post(ts.URL+"/api/deploy", "application/json", depBody)
	if err != nil {
		t.Fatal(err)
	}
	var created struct {
		ID string `json:"id"`
	}
	json.NewDecoder(r.Body).Decode(&created)
	r.Body.Close()

	dr, err := http.Get(ts.URL + "/api/deployments")
	if err != nil {
		t.Fatal(err)
	}
	var deps []model.Deployment
	json.NewDecoder(dr.Body).Decode(&deps)
	dr.Body.Close()
	found := false
	for _, d := range deps {
		if d.ID == created.ID {
			found = true
			if d.Mode != "local" {
				t.Fatalf("deployment should record local mode, got %q", d.Mode)
			}
		}
	}
	if !found {
		t.Fatal("deployment not found")
	}
}

// Once a token is configured, LAN callers must present it; loopback stays open
// so the desktop UI works without embedding a secret.
func TestAuthProtectsNonLoopback(t *testing.T) {
	st := store.New()
	h := hub.New(st, engine.NewRegistry("demo"))
	srv := New(h, st, nil, "secret")
	handler := srv.Routes()

	do := func(method, path, remote, token string) int {
		req := httptest.NewRequest(method, path, nil)
		req.RemoteAddr = remote
		// A real loopback request is also addressed to loopback; a rebound
		// request reaches the server with the attacker's Host header. Model
		// both correctly so the auth exemption is exercised as deployed.
		if strings.HasPrefix(remote, "127.0.0.1") || strings.HasPrefix(remote, "[::1]") {
			req.Host = "127.0.0.1:7777"
		} else {
			req.Host = "192.168.1.10:7777"
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code
	}

	if code := do("GET", "/api/state", "192.168.1.50:12345", ""); code != 401 {
		t.Fatalf("LAN request without token should be 401, got %d", code)
	}
	if code := do("POST", "/v1/chat/completions", "192.168.1.50:12345", ""); code != 401 {
		t.Fatalf("LAN gateway call without token should be 401, got %d", code)
	}
	if code := do("GET", "/api/state", "192.168.1.50:12345", "secret"); code != 200 {
		t.Fatalf("LAN request with token should pass, got %d", code)
	}
	if code := do("GET", "/api/state", "127.0.0.1:50000", ""); code != 200 {
		t.Fatalf("loopback request should pass without token, got %d", code)
	}
	if code := do("GET", "/api/link", "192.168.1.50:12345", ""); code != 200 {
		t.Fatalf("link probe should stay open for agents, got %d", code)
	}

	// With no token configured, LAN access remains open (trusted LAN default).
	open := New(h, st, nil, "").Routes()
	req := httptest.NewRequest("GET", "/api/state", nil)
	req.RemoteAddr = "192.168.1.50:12345"
	rec := httptest.NewRecorder()
	open.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("no-token server should allow LAN, got %d", rec.Code)
	}
}

func TestEmbeddingsEndpoint(t *testing.T) {
	ts := newTestServer(t)
	body := strings.NewReader(`{"modelId":"embedding-bge-m3"}`)
	r, err := http.Post(ts.URL+"/api/deploy", "application/json", body)
	if err != nil {
		t.Fatal(err)
	}
	var dep struct {
		ID string `json:"id"`
	}
	json.NewDecoder(r.Body).Decode(&dep)
	r.Body.Close()
	if dep.ID == "" {
		t.Fatal("deploy returned no id")
	}

	deadline := time.Now().Add(15 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		rr, _ := http.Get(ts.URL + "/api/deployments")
		var deps []model.Deployment
		json.NewDecoder(rr.Body).Decode(&deps)
		rr.Body.Close()
		for _, d := range deps {
			if d.ID == dep.ID && d.Status == model.DeployReady {
				ready = true
			}
		}
		if ready {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !ready {
		t.Fatal("embedding deployment never became ready")
	}

	req, _ := http.NewRequest("POST", ts.URL+"/v1/embeddings",
		strings.NewReader(`{"model":"embedding-bge-m3","input":["hello","world"]}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		var e map[string]any
		json.NewDecoder(resp.Body).Decode(&e)
		t.Fatalf("embeddings: HTTP %d %v", resp.StatusCode, e)
	}
	var out struct {
		Object string `json:"object"`
		Data   []struct {
			Index     int       `json:"index"`
			Embedding []float64 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Data) != 2 || len(out.Data[0].Embedding) == 0 {
		t.Fatalf("expected 2 embeddings, got %+v", out)
	}
	if resp.Header.Get("X-Lanhive-Node") == "" {
		t.Fatal("embeddings response should carry the routing header")
	}
}

func TestJobsQueueLimitAndCancel(t *testing.T) {
	st := store.New()
	set := st.Settings()
	set.MaxQueue = 1
	st.SetSettings(set)
	h := hub.New(st, engine.NewRegistry("demo"))
	srv := New(h, st, nil, "")
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()

	cancelID := ""
	submit := func() int {
		r, err := http.Post(ts.URL+"/api/jobs", "application/json",
			strings.NewReader(`{"modelId":"llama3.1-8b","prompt":"hello","maxTokens":32}`))
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		if r.StatusCode == 200 {
			var out struct {
				ID string `json:"id"`
			}
			json.NewDecoder(r.Body).Decode(&out)
			cancelID = out.ID
		}
		return r.StatusCode
	}
	if code := submit(); code != 200 {
		t.Fatalf("first job should be accepted, got %d", code)
	}
	if code := submit(); code != 429 {
		t.Fatalf("second job over the queue limit should be 429, got %d", code)
	}

	req, _ := http.NewRequest("POST", ts.URL+"/api/jobs/"+cancelID+"/cancel", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("cancel should succeed, got %d", resp.StatusCode)
	}
	j, ok := st.Job(cancelID)
	if !ok || j.Status != model.JobCancelled {
		t.Fatalf("job should be cancelled, got %+v", j)
	}
}

func TestHeartbeatDeliversCommands(t *testing.T) {
	st := store.New()
	h := hub.New(st, engine.NewRegistry("demo"))
	srv := New(h, st, nil, "")
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()

	st.PushCommand("n1", model.Command{ID: "dep1", Action: "load", GGUF: "m.gguf"})
	body := strings.NewReader(`{"id":"n1","name":"n1","status":"online","sharing":true}`)
	resp, err := http.Post(ts.URL+"/api/nodes/heartbeat", "application/json", body)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		Commands []model.Command `json:"commands"`
	}
	json.NewDecoder(resp.Body).Decode(&out)
	if len(out.Commands) != 1 || out.Commands[0].Action != "load" {
		t.Fatalf("heartbeat should deliver the queued command, got %+v", out.Commands)
	}
	// Drained: a second heartbeat has nothing.
	resp2, _ := http.Post(ts.URL+"/api/nodes/heartbeat", "application/json", strings.NewReader(`{"id":"n1"}`))
	var out2 struct {
		Commands []model.Command `json:"commands"`
	}
	json.NewDecoder(resp2.Body).Decode(&out2)
	resp2.Body.Close()
	if len(out2.Commands) != 0 {
		t.Fatalf("commands should be delivered once, got %+v", out2.Commands)
	}
}
