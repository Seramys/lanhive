package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/seramys/lanhive/server/internal/model"
)

func decodeJSON(r *http.Request, v any) error { return json.NewDecoder(r.Body).Decode(v) }

// A real OpenAI-compatible server streams Server-Sent Events, not raw JSON.
// This test is the contract: if the adapter stops parsing "data:" lines, the
// whole llama.cpp / vLLM / remote-agent path silently returns zero tokens.
func TestLlamaCppParsesSSEStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.WriteHeader(200)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\" world\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":2,\"total_tokens\":5}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	a := &LlamaCppAdapter{}
	dep := model.Deployment{ID: "d", ModelID: "m", EngineAddr: srv.URL}
	var text strings.Builder
	var usage *Usage
	for c := range a.Chat(context.Background(), dep, ChatRequest{Model: "m", MaxTokens: 8}) {
		if c.Err != nil {
			t.Fatalf("stream error: %v", c.Err)
		}
		text.WriteString(c.Text)
		if c.Usage != nil {
			usage = c.Usage
		}
	}
	if text.String() != "hello world" {
		t.Fatalf("expected %q, got %q", "hello world", text.String())
	}
	if usage == nil || usage.CompletionTokens != 2 {
		t.Fatalf("expected usage with 2 completion tokens, got %+v", usage)
	}
}

// Multi-line data fields are legal SSE and must be joined before parsing.
func TestLlamaCppHandlesMultilineData(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":\ndata: {\"content\":\"ok\"}}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	a := &LlamaCppAdapter{}
	dep := model.Deployment{ID: "d", ModelID: "m", EngineAddr: srv.URL}
	var text strings.Builder
	for c := range a.Chat(context.Background(), dep, ChatRequest{Model: "m"}) {
		if c.Err != nil {
			t.Fatalf("stream error: %v", c.Err)
		}
		text.WriteString(c.Text)
	}
	if text.String() != "ok" {
		t.Fatalf("expected %q, got %q", "ok", text.String())
	}
}

// A malformed event is a protocol error, not a silent end of stream.
func TestLlamaCppReportsMalformedEvent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: not-json\n\n")
	}))
	defer srv.Close()

	a := &LlamaCppAdapter{}
	dep := model.Deployment{ID: "d", ModelID: "m", EngineAddr: srv.URL}
	sawErr := false
	for c := range a.Chat(context.Background(), dep, ChatRequest{Model: "m"}) {
		if c.Err != nil {
			sawErr = true
		}
	}
	if !sawErr {
		t.Fatal("a malformed SSE event should surface an error")
	}
}

// The adapter must send stream_options.include_usage, or vLLM never reports
// usage at all.
func TestLlamaCppRequestsUsage(t *testing.T) {
	got := make(chan map[string]any, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = decodeJSON(r, &body)
		got <- body
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	a := &LlamaCppAdapter{}
	dep := model.Deployment{ID: "d", ModelID: "m", EngineAddr: srv.URL}
	for range a.Chat(context.Background(), dep, ChatRequest{Model: "m"}) {
	}
	body := <-got
	opts, _ := body["stream_options"].(map[string]any)
	if opts == nil || opts["include_usage"] != true {
		t.Fatalf("expected stream_options.include_usage=true, got %+v", body["stream_options"])
	}
}
