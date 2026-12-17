package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A loopback request addressed to loopback is exempt from the token (the
// desktop UI). The same request addressed to a public Host — which is what a
// DNS-rebinding page produces — is not.
func TestLoopbackExemptionChecksHost(t *testing.T) {
	srv, _ := authServer(t)
	handler := srv.Routes()

	cases := []struct {
		name   string
		remote string
		host   string
		want   int
	}{
		{"loopback to loopback", "127.0.0.1:5000", "127.0.0.1:7777", 200},
		{"loopback to localhost", "127.0.0.1:5000", "localhost:7777", 200},
		{"loopback to attacker host", "127.0.0.1:5000", "evil.example.com", 401},
		{"LAN to loopback", "192.168.1.9:5000", "127.0.0.1:7777", 401},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/api/state", nil)
			req.RemoteAddr = c.remote
			req.Host = c.host
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != c.want {
				t.Fatalf("got HTTP %d, want %d", rec.Code, c.want)
			}
		})
	}
}

// Multi-modal content and the legacy completions endpoint are accepted.
func TestChatAcceptsContentParts(t *testing.T) {
	ts := newTestServer(t)
	body := `{"model":"llama3.1-8b","messages":[{"role":"user","content":[{"type":"text","text":"hello"},{"type":"image_url","image_url":{"url":"http://x/y.png"}}]}],"max_tokens":8}`
	resp, err := http.Post(ts.URL+"/v1/chat/completions", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	// The model is not deployed in this fixture, so the gateway answers 409;
	// what matters is that the request body parsed (a shape error would be 400).
	if resp.StatusCode == 400 {
		t.Fatalf("content-parts message should parse, got HTTP 400")
	}
}

func TestCompletionsEndpointParses(t *testing.T) {
	ts := newTestServer(t)
	resp, err := http.Post(ts.URL+"/v1/completions", "application/json",
		strings.NewReader(`{"model":"llama3.1-8b","prompt":"hi","max_tokens":8}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == 400 {
		t.Fatal("a valid /v1/completions request must not be a 400")
	}
}
