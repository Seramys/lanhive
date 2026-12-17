package api

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/seramys/lanhive/server/internal/demo"
	"github.com/seramys/lanhive/server/internal/engine"
	"github.com/seramys/lanhive/server/internal/hub"
	"github.com/seramys/lanhive/server/internal/model"
	"github.com/seramys/lanhive/server/internal/store"
)

func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	st := store.New()
	demo.Seed(st)
	reg := engine.NewRegistry("demo")
	h := hub.New(st, reg)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h.StartWorkers(ctx)
	srv := New(h, st, nil, "")
	ts := httptest.NewServer(srv.Routes())
	t.Cleanup(ts.Close)
	return ts
}

func TestStateAndCatalog(t *testing.T) {
	ts := newTestServer(t)

	resp, err := http.Get(ts.URL + "/api/state")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var snap struct {
		Nodes []struct{ Name string } `json:"nodes"`
		Stats struct {
			SharedVRAMGB float64 `json:"sharedVramGB"`
		} `json:"stats"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.Nodes) != 4 {
		t.Fatalf("expected 4 demo nodes, got %d", len(snap.Nodes))
	}
	if snap.Stats.SharedVRAMGB < 200 {
		t.Fatalf("expected the demo cluster to advertise a large pool, got %.0f GB", snap.Stats.SharedVRAMGB)
	}

	resp2, err := http.Get(ts.URL + "/api/catalog")
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	var cat []map[string]any
	if err := json.NewDecoder(resp2.Body).Decode(&cat); err != nil {
		t.Fatal(err)
	}
	if len(cat) < 8 {
		t.Fatalf("catalog should have at least 8 models, got %d", len(cat))
	}
}

func TestDeployAndChat(t *testing.T) {
	ts := newTestServer(t)

	// Deploy a model that fits a single node.
	body := strings.NewReader(`{"modelId":"llama3.1-8b"}`)
	resp, err := http.Post(ts.URL+"/api/deploy", "application/json", body)
	if err != nil {
		t.Fatal(err)
	}
	var dep struct {
		ID string `json:"id"`
	}
	json.NewDecoder(resp.Body).Decode(&dep)
	resp.Body.Close()
	if dep.ID == "" {
		t.Fatal("deploy returned no id")
	}

	// Wait for readiness (demo load is compressed to a few seconds).
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		r, _ := http.Get(ts.URL + "/api/deployments")
		var deps []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		}
		json.NewDecoder(r.Body).Decode(&deps)
		r.Body.Close()
		for _, d := range deps {
			if d.ID == dep.ID && d.Status == "ready" {
				goto ready
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("deployment never became ready")

ready:
	reqBody := strings.NewReader(`{"model":"llama3.1-8b","messages":[{"role":"user","content":"hi"}],"max_tokens":30,"stream":true}`)
	req, _ := http.NewRequest("POST", ts.URL+"/v1/chat/completions", reqBody)
	req.Header.Set("Content-Type", "application/json")
	cr, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer cr.Body.Close()

	if got := cr.Header.Get("X-Lanhive-Node"); got == "" {
		t.Error("gateway did not report the chosen node")
	}
	if ct := cr.Header.Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("expected SSE content type, got %q", ct)
	}

	sc := bufio.NewScanner(cr.Body)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	dataLines, sawDone := 0, false
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "data: ") {
			dataLines++
			if strings.Contains(line, "[DONE]") {
				sawDone = true
			}
		}
	}
	if dataLines < 3 {
		t.Fatalf("expected several SSE chunks, got %d", dataLines)
	}
	if !sawDone {
		t.Fatal("stream did not terminate with [DONE]")
	}
}

func TestChatWithoutDeploymentIsRejected(t *testing.T) {
	ts := newTestServer(t)
	body := strings.NewReader(`{"model":"qwen2.5-72b","messages":[{"role":"user","content":"hi"}]}`)
	resp, err := http.Post(ts.URL+"/v1/chat/completions", "application/json", body)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 409 {
		t.Fatalf("expected 409 for an undeployed model, got %d", resp.StatusCode)
	}
}

func TestJobQueue(t *testing.T) {
	ts := newTestServer(t)

	// Deploy then submit a batch job.
	resp, _ := http.Post(ts.URL+"/api/deploy", "application/json",
		strings.NewReader(`{"modelId":"llama3.1-8b"}`))
	var dep struct {
		ID string `json:"id"`
	}
	json.NewDecoder(resp.Body).Decode(&dep)
	resp.Body.Close()

	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		r, _ := http.Get(ts.URL + "/api/deployments")
		var deps []struct {
			Status string `json:"status"`
		}
		json.NewDecoder(r.Body).Decode(&deps)
		r.Body.Close()
		if len(deps) > 0 && deps[0].Status == "ready" {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}

	jr, _ := http.Post(ts.URL+"/api/jobs", "application/json",
		strings.NewReader(`{"modelId":"llama3.1-8b","prompt":"summarize","maxTokens":20}`))
	var job struct {
		ID string `json:"id"`
	}
	json.NewDecoder(jr.Body).Decode(&job)
	jr.Body.Close()
	if job.ID == "" {
		t.Fatal("job submission returned no id")
	}

	deadline = time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		r, _ := http.Get(ts.URL + "/api/jobs")
		var jobs []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		}
		json.NewDecoder(r.Body).Decode(&jobs)
		r.Body.Close()
		for _, j := range jobs {
			if j.ID == job.ID && j.Status == "done" {
				return
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
	t.Fatal("job never completed")
}

func TestSSEStream(t *testing.T) {
	ts := newTestServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", ts.URL+"/api/stream", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("expected SSE, got %q", ct)
	}
	if resp.Header.Get("X-Accel-Buffering") != "no" {
		t.Error("SSE stream must disable proxy buffering")
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64*1024), 1<<22)
	if sc.Scan() {
		if !strings.HasPrefix(sc.Text(), "data: ") {
			t.Fatalf("first SSE line should be a snapshot, got %q", sc.Text())
		}
	} else {
		t.Fatal("stream produced no first event")
	}
}

// A streaming client must be able to see which replica served it. Headers are
// committed before the body, so the route has to be decided up front.
func TestStreamingRouteHeaders(t *testing.T) {
	ts := newTestServer(t)
	resp, _ := http.Post(ts.URL+"/api/deploy", "application/json", strings.NewReader(`{"modelId":"llama3.1-8b"}`))
	var dep struct {
		ID string `json:"id"`
	}
	json.NewDecoder(resp.Body).Decode(&dep)
	resp.Body.Close()

	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		r, _ := http.Get(ts.URL + "/api/deployments")
		var deps []struct{ ID, Status string }
		json.NewDecoder(r.Body).Decode(&deps)
		r.Body.Close()
		ready := false
		for _, d := range deps {
			if d.ID == dep.ID && d.Status == "ready" {
				ready = true
			}
		}
		if ready {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}

	req, _ := http.NewRequest("POST", ts.URL+"/v1/chat/completions",
		strings.NewReader(`{"model":"llama3.1-8b","messages":[{"role":"user","content":"hi"}],"stream":true,"max_tokens":10}`))
	req.Header.Set("Content-Type", "application/json")
	cr, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer cr.Body.Close()

	if node := cr.Header.Get("X-Lanhive-Node"); node == "" {
		t.Fatal("streaming response must report the serving node in a header")
	}
	if reason := cr.Header.Get("X-Lanhive-Reason"); reason == "" {
		t.Fatal("streaming response must report the routing reason")
	}
	// Drain so the handler can finish and release its in-flight slot.
	bufio.NewScanner(cr.Body).Buffer(make([]byte, 64*1024), 1<<20)
	for bufio.NewScanner(cr.Body).Scan() {
	}
}

// A fresh coordinator must report an empty cluster: no seeded nodes, no
// invented waveform, no fake throughput. This is the regression guard against
// shipping demo data as the default.
func TestFreshClusterIsEmpty(t *testing.T) {
	st := store.New()
	reg := engine.NewRegistry("demo")
	h := hub.New(st, reg)
	srv := New(h, st, nil, "")
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/api/state")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var snap struct {
		Nodes []struct{ ID string } `json:"nodes"`
		Wave  []float64             `json:"wave"`
		Stats struct {
			NodesTotal   int     `json:"nodesTotal"`
			SharedVRAMGB float64 `json:"sharedVramGB"`
			TotalTokPS   float64 `json:"totalTokps"`
			KVHitRate    float64 `json:"kvHitRate"`
		} `json:"stats"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.Nodes) != 0 {
		t.Fatalf("a fresh cluster must have no nodes, got %d", len(snap.Nodes))
	}
	if snap.Stats.NodesTotal != 0 || snap.Stats.SharedVRAMGB != 0 || snap.Stats.TotalTokPS != 0 {
		t.Fatalf("stats must be zero on a fresh cluster, got %+v", snap.Stats)
	}
	if snap.Stats.KVHitRate != 0 {
		t.Fatalf("KV hit rate must be zero before any request, got %.2f", snap.Stats.KVHitRate)
	}
	for _, v := range snap.Wave {
		if v != 0 {
			t.Fatalf("waveform must contain only measured values, found %.2f", v)
		}
	}
}

// Enrolment: a device can fetch join info and register with the token it got.
func TestEnrollAndRegister(t *testing.T) {
	st := store.New()
	h := hub.New(st, engine.NewRegistry("demo"))
	srv := New(h, st, nil, "fixed-token")
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()

	// Enrol info is public: a new device needs it before it can authenticate.
	resp, err := http.Get(ts.URL + "/api/enroll/info")
	if err != nil {
		t.Fatal(err)
	}
	var info struct {
		Token string `json:"token"`
		Port  int    `json:"port"`
	}
	json.NewDecoder(resp.Body).Decode(&info)
	resp.Body.Close()
	if len(info.Token) != 6 {
		t.Fatalf("enrol token should be 6 characters, got %q", info.Token)
	}

	// Registering with the enrol token succeeds.
	body := strings.NewReader(`{"id":"n1","name":"测试机","os":"linux"}`)
	req, _ := http.NewRequest("POST", ts.URL+"/api/nodes/register", body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Lanhive-Token", info.Token)
	rr, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	rr.Body.Close()
	if rr.StatusCode != 200 {
		t.Fatalf("registration with the enrol token should succeed, got %d", rr.StatusCode)
	}

	// A wrong token is refused.
	body2 := strings.NewReader(`{"id":"n2","name":"坏机器"}`)
	req2, _ := http.NewRequest("POST", ts.URL+"/api/nodes/register", body2)
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("X-Lanhive-Token", "WRONG1")
	rr2, _ := http.DefaultClient.Do(req2)
	rr2.Body.Close()
	if rr2.StatusCode != 401 {
		t.Fatalf("a wrong token must be rejected, got %d", rr2.StatusCode)
	}

	// The registered node is visible.
	s, _ := http.Get(ts.URL + "/api/state")
	var snap struct {
		Nodes []struct{ Name string } `json:"nodes"`
	}
	json.NewDecoder(s.Body).Decode(&snap)
	s.Body.Close()
	if len(snap.Nodes) != 1 || snap.Nodes[0].Name != "测试机" {
		t.Fatalf("registered node missing from state: %+v", snap.Nodes)
	}
}

// Rotating the token invalidates the old one.
func TestRotateEnrollToken(t *testing.T) {
	st := store.New()
	h := hub.New(st, engine.NewRegistry("demo"))
	srv := New(h, st, nil, "")
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()

	first := srv.ensureEnrollToken()
	resp, _ := http.Post(ts.URL+"/api/enroll/rotate", "application/json", nil)
	var out struct {
		Token string `json:"token"`
	}
	json.NewDecoder(resp.Body).Decode(&out)
	resp.Body.Close()

	if out.Token == first {
		t.Fatal("rotation must produce a new token")
	}
	if out.Token == "" || len(out.Token) != 6 {
		t.Fatalf("rotated token malformed: %q", out.Token)
	}
}

// Removing a node takes it out of the cluster and off its deployments.
func TestRemoveNode(t *testing.T) {
	st := store.New()
	h := hub.New(st, engine.NewRegistry("demo"))
	srv := New(h, st, nil, "")
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()

	st.UpsertNode(model.Node{ID: "gone", Name: "即将移除", Status: model.NodeOnline})

	req, _ := http.NewRequest("DELETE", ts.URL+"/api/nodes/gone", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	if _, ok := st.Node("gone"); ok {
		t.Fatal("node should be gone after DELETE")
	}
}
