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

func authServer(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	st := store.New()
	h := hub.New(st, engine.NewRegistry("demo"))
	srv := New(h, st, nil, "admin-secret")
	ts := httptest.NewServer(srv.Routes())
	t.Cleanup(ts.Close)
	return srv, ts
}

// lanRequest builds a request that appears to arrive from another machine on
// the LAN, so the loopback auth exemption does not apply.
func lanRequest(method, url string, body *strings.Reader) *http.Request {
	var req *http.Request
	if body == nil {
		req = httptest.NewRequest(method, url, nil)
	} else {
		req = httptest.NewRequest(method, url, body)
	}
	req.RemoteAddr = "192.168.1.50:51000"
	return req
}

// The enrolment token is a join code, not an admin key: a device that presents
// it may register and heartbeat, and nothing else.
func TestEnrollTokenCannotControlNodes(t *testing.T) {
	srv, ts := authServer(t)
	st := srv.Store
	st.UpsertNode(model.Node{ID: "victim", Name: "victim", Status: model.NodeOnline, Sharing: true})
	enroll := srv.EnrollToken()
	handler := ts.Config.Handler

	req := lanRequest("DELETE", ts.URL+"/api/nodes/victim", nil)
	req.Header.Set("Authorization", "Bearer "+enroll)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != 401 && rec.Code != 403 {
		t.Fatalf("enrol token must not delete nodes, got HTTP %d", rec.Code)
	}
	if _, ok := st.Node("victim"); !ok {
		t.Fatal("the node was deleted")
	}

	req = lanRequest("POST", ts.URL+"/api/nodes/victim/sharing", strings.NewReader(`{"sharing":false}`))
	req.Header.Set("Authorization", "Bearer "+enroll)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != 401 && rec.Code != 403 {
		t.Fatalf("enrol token must not change sharing, got HTTP %d", rec.Code)
	}
}

// The enrolment token still lets a new device join.
func TestEnrollTokenAllowsRegistration(t *testing.T) {
	srv, ts := authServer(t)
	enroll := srv.EnrollToken()
	body := strings.NewReader(`{"name":"new-pc","host":"10.0.0.9"}`)
	req, _ := http.NewRequest("POST", ts.URL+"/api/nodes/register", body)
	req.Header.Set("Authorization", "Bearer "+enroll)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("registration with the enrol token should succeed, got HTTP %d", resp.StatusCode)
	}
	var out struct {
		ID     string `json:"id"`
		Secret string `json:"secret"`
	}
	json.NewDecoder(resp.Body).Decode(&out)
	if out.ID == "" || out.Secret == "" {
		t.Fatalf("registration must return an id and a per-node secret, got %+v", out)
	}
}

// A heartbeat that presents the wrong per-node secret must be rejected, so a
// joining token cannot impersonate a machine that already registered.
func TestHeartbeatRequiresNodeSecret(t *testing.T) {
	srv, ts := authServer(t)
	srv.Store.UpsertNode(model.Node{ID: "n1", Name: "n1", Status: model.NodeOnline, Sharing: true})
	srv.Store.SetNodeSecret("n1", "correct")

	body := strings.NewReader(`{"id":"n1","name":"n1"}`)
	req, _ := http.NewRequest("POST", ts.URL+"/api/nodes/heartbeat", body)
	req.Header.Set("Authorization", "Bearer "+srv.EnrollToken())
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Lanhive-Node-Secret", "wrong")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatalf("a wrong node secret must be rejected, got HTTP %d", resp.StatusCode)
	}

	body = strings.NewReader(`{"id":"n1","name":"n1"}`)
	req, _ = http.NewRequest("POST", ts.URL+"/api/nodes/heartbeat", body)
	req.Header.Set("Authorization", "Bearer "+srv.EnrollToken())
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Lanhive-Node-Secret", "correct")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("the correct node secret should be accepted, got HTTP %d", resp.StatusCode)
	}
}

// CORS must not reflect an origin that merely starts with "localhost".
func TestCORSRejectsLookalikeOrigin(t *testing.T) {
	_, ts := authServer(t)
	req, _ := http.NewRequest("GET", ts.URL+"/api/health", nil)
	req.Header.Set("Origin", "http://localhost.evil.com")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("a look-alike origin must not be allowed, got %q", got)
	}

	req, _ = http.NewRequest("GET", ts.URL+"/api/health", nil)
	req.Header.Set("Origin", "http://127.0.0.1:5173")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "http://127.0.0.1:5173" {
		t.Fatalf("a real loopback origin should be reflected, got %q", got)
	}
}

// A state-changing request with a body must be JSON, so a cross-site HTML form
// (which can only send text/plain or urlencoded without a preflight) cannot
// drive the control plane.
func TestNonJSONPostRejected(t *testing.T) {
	_, ts := authServer(t)
	body := strings.NewReader(`{"mode":"local"}`)
	req, _ := http.NewRequest("POST", ts.URL+"/api/mode", body)
	req.Header.Set("Content-Type", "text/plain")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 415 {
		t.Fatalf("a text/plain POST should be rejected, got HTTP %d", resp.StatusCode)
	}
}

// The update endpoints run code; they need the admin token even on loopback.
func TestUpdateApplyNeedsToken(t *testing.T) {
	_, ts := authServer(t)
	req, _ := http.NewRequest("POST", ts.URL+"/api/update/apply", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 403 && resp.StatusCode != 400 {
		t.Fatalf("update apply without a token should be refused, got HTTP %d", resp.StatusCode)
	}
}

// A settings PUT that omits fields must not clear them.
func TestSettingsPartialPutKeepsValues(t *testing.T) {
	srv, ts := authServer(t)
	before := srv.Store.Settings()
	body := strings.NewReader(`{"mode":"local"}`)
	req, _ := http.NewRequest("PUT", ts.URL+"/api/settings", body)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("settings PUT failed: HTTP %d", resp.StatusCode)
	}
	after := srv.Store.Settings()
	if after.Mode != "local" {
		t.Fatalf("mode should be local, got %q", after.Mode)
	}
	if after.MaxQueue != before.MaxQueue || after.ContextLen != before.ContextLen || after.IdleUnloadMin != before.IdleUnloadMin {
		t.Fatalf("omitted settings were cleared: before %+v after %+v", before, after)
	}
}

// A completion cut off at max_tokens must report finish_reason "length", not
// "stop": clients use it to decide whether to continue.
func TestFinishReasonLength(t *testing.T) {
	ts := newTestServer(t)
	// Deploy the demo 8B, then ask for 4 tokens.
	if _, err := http.Post(ts.URL+"/api/deploy", "application/json",
		strings.NewReader(`{"modelId":"llama3.1-8b"}`)); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		resp, err := http.Get(ts.URL + "/api/deployments")
		if err == nil {
			var ds []model.Deployment
			json.NewDecoder(resp.Body).Decode(&ds)
			resp.Body.Close()
			ready := false
			for _, d := range ds {
				if d.ModelID == "llama3.1-8b" && d.Status == model.DeployReady {
					ready = true
				}
			}
			if ready {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Skip("demo deployment did not become ready in time")
		}
		time.Sleep(300 * time.Millisecond)
	}
	resp, err := http.Post(ts.URL+"/v1/chat/completions", "application/json",
		strings.NewReader(`{"model":"llama3.1-8b","messages":[{"role":"user","content":"hi"}],"max_tokens":4}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Choices) == 0 || out.Choices[0].FinishReason != "length" {
		t.Fatalf("expected finish_reason length, got %+v", out.Choices)
	}
}
