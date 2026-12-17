package obs

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMetricsExposition(t *testing.T) {
	m := New()
	m.ObserveRequest(120, 0.4, false)
	m.ObserveRequest(0, 1.2, true)

	h := m.Handler(func() Snapshot {
		return Snapshot{
			NodesOnline: 2, NodesTotal: 3, QueueLen: 1, SharedVRAMGB: 48,
			DeploymentsBySt: map[string]int{"ready": 1, "degraded": 1},
		}
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	body := rec.Body.String()

	for _, want := range []string{
		"lanhive_up 1",
		"lanhive_requests_total 2",
		"lanhive_tokens_total 120",
		"lanhive_request_errors_total 1",
		"lanhive_nodes_online 2",
		`lanhive_deployments{status="ready"} 1`,
		`lanhive_deployments{status="degraded"} 1`,
		"lanhive_queue_length 1",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("metrics output is missing %q:\n%s", want, body)
		}
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("unexpected content type %q", ct)
	}
}
