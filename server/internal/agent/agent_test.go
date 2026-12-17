package agent

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// The agent must report measured link values rather than the old hardcoded
// gigabit/0.6ms defaults.
func TestMeasureLinkReplacesHardcodedDefaults(t *testing.T) {
	payload := make([]byte, 1<<20) // 1 MiB is enough to get a throughput sample
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/link":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ts":1}`))
		case "/api/probe":
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	a := New(Config{Coordinator: srv.URL})
	a.measureLink()
	if a.linkRTT <= 0 {
		t.Fatalf("expected a measured RTT, got %v", a.linkRTT)
	}
	if a.linkMbps <= 0 {
		t.Fatalf("expected a measured link speed, got %d", a.linkMbps)
	}

	n := a.probe()
	if n.LinkMbps != a.linkMbps || n.LinkRTTms != a.linkRTT {
		t.Fatalf("probe should report measured values: node=%d/%.2f agent=%d/%.2f",
			n.LinkMbps, n.LinkRTTms, a.linkMbps, a.linkRTT)
	}
}

// The coordinator requires a credential once an access token exists, and the
// desktop app always generates one. Verification must present the join token,
// or every invitation is rejected with 401 and "connect" silently does nothing.
func TestVerifyInvitePresentsToken(t *testing.T) {
	var gotToken string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotToken = r.Header.Get("X-Lanhive-Token")
		if gotToken == "" {
			w.WriteHeader(401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"token":"ABC123"}`))
	}))
	defer srv.Close()

	if !VerifyInvite(srv.URL, "ABC123") {
		t.Fatalf("verification failed; presented token was %q", gotToken)
	}
	if gotToken != "ABC123" {
		t.Fatalf("the join token must be sent, got %q", gotToken)
	}
	if VerifyInvite(srv.URL, "WRONG") {
		t.Fatal("a wrong token must not verify")
	}
}
