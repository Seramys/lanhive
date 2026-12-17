// Package obs holds the coordinator's observability surface: Prometheus
// metrics and the pprof handlers. Both are plain standard library, so the
// single-binary build stays dependency-free.
package obs

import (
	"fmt"
	"net/http"
	"net/http/pprof"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Metrics is a small, dependency-free Prometheus exposition.
//
// It covers what an operator actually asks when a cluster misbehaves: is the
// gateway serving, how many tokens per second, which deployments are ready,
// how long routing takes, and how deep the queue is.
type Metrics struct {
	start time.Time

	requests atomic.Int64
	tokens   atomic.Int64
	errors   atomic.Int64

	mu          sync.Mutex
	latencySum  float64
	latencyN    int64
	lastRequest time.Time
}

func New() *Metrics { return &Metrics{start: time.Now()} }

// ObserveRequest records one gateway request.
func (m *Metrics) ObserveRequest(tokens int, latencyMs float64, failed bool) {
	m.requests.Add(1)
	if tokens > 0 {
		m.tokens.Add(int64(tokens))
	}
	if failed {
		m.errors.Add(1)
	}
	m.mu.Lock()
	m.latencySum += latencyMs
	m.latencyN++
	m.lastRequest = time.Now()
	m.mu.Unlock()
}

// Snapshot is the state gauge values are rendered from.
type Snapshot struct {
	NodesOnline     int
	NodesTotal      int
	DeploymentsBySt map[string]int
	QueueLen        int
	SharedVRAMGB    float64
}

// Handler serves the Prometheus text format.
func (m *Metrics) Handler(snap func() Snapshot) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		var b strings.Builder

		writeHelp(&b, "lanhive_up", "gauge", "1 while the coordinator is serving")
		fmt.Fprintf(&b, "lanhive_up 1\n")

		writeHelp(&b, "lanhive_uptime_seconds", "counter", "seconds since the coordinator started")
		fmt.Fprintf(&b, "lanhive_uptime_seconds %.0f\n", time.Since(m.start).Seconds())

		writeHelp(&b, "lanhive_requests_total", "counter", "gateway requests served")
		fmt.Fprintf(&b, "lanhive_requests_total %d\n", m.requests.Load())

		writeHelp(&b, "lanhive_tokens_total", "counter", "completion tokens generated")
		fmt.Fprintf(&b, "lanhive_tokens_total %d\n", m.tokens.Load())

		writeHelp(&b, "lanhive_request_errors_total", "counter", "gateway requests that failed")
		fmt.Fprintf(&b, "lanhive_request_errors_total %d\n", m.errors.Load())

		m.mu.Lock()
		sum, n := m.latencySum, m.latencyN
		last := m.lastRequest
		m.mu.Unlock()
		writeHelp(&b, "lanhive_route_latency_seconds_sum", "counter", "sum of routing latency")
		fmt.Fprintf(&b, "lanhive_route_latency_seconds_sum %.6f\n", sum/1000)
		writeHelp(&b, "lanhive_route_latency_seconds_count", "counter", "number of routed requests")
		fmt.Fprintf(&b, "lanhive_route_latency_seconds_count %d\n", n)
		if !last.IsZero() {
			writeHelp(&b, "lanhive_last_request_timestamp_seconds", "gauge", "unix time of the last gateway request")
			fmt.Fprintf(&b, "lanhive_last_request_timestamp_seconds %d\n", last.Unix())
		}

		if snap != nil {
			s := snap()
			writeHelp(&b, "lanhive_nodes_online", "gauge", "nodes currently online")
			fmt.Fprintf(&b, "lanhive_nodes_online %d\n", s.NodesOnline)
			writeHelp(&b, "lanhive_nodes_total", "gauge", "nodes known to the coordinator")
			fmt.Fprintf(&b, "lanhive_nodes_total %d\n", s.NodesTotal)
			writeHelp(&b, "lanhive_shared_vram_gigabytes", "gauge", "VRAM available on online sharing nodes")
			fmt.Fprintf(&b, "lanhive_shared_vram_gigabytes %.1f\n", s.SharedVRAMGB)
			writeHelp(&b, "lanhive_queue_length", "gauge", "queued batch jobs")
			fmt.Fprintf(&b, "lanhive_queue_length %d\n", s.QueueLen)
			writeHelp(&b, "lanhive_deployments", "gauge", "deployments by status")
			keys := make([]string, 0, len(s.DeploymentsBySt))
			for k := range s.DeploymentsBySt {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				fmt.Fprintf(&b, "lanhive_deployments{status=%q} %d\n", k, s.DeploymentsBySt[k])
			}
		}
		_, _ = w.Write([]byte(b.String()))
	})
}

func writeHelp(b *strings.Builder, name, typ, help string) {
	fmt.Fprintf(b, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, typ)
}

// MountPprof registers the standard profiling handlers under /debug/pprof.
func MountPprof(mux *http.ServeMux) {
	mux.HandleFunc("GET /debug/pprof/", pprof.Index)
	mux.HandleFunc("GET /debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("GET /debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("GET /debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("GET /debug/pprof/trace", pprof.Trace)
}
