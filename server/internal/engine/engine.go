// Package engine is the pluggable inference backend layer. The coordinator
// never speaks CUDA: it speaks to an Adapter, and Adapters are the only place
// that knows whether the backend is Ollama, llama.cpp, vLLM, or a demo.
package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/seramys/lanhive/server/internal/model"
)

type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type ChatRequest struct {
	Model     string        `json:"model"`
	Messages  []ChatMessage `json:"messages"`
	MaxTokens int           `json:"max_tokens"`
	Stream    bool          `json:"stream"`
	Temp      float64       `json:"temperature"`
	// Optional OpenAI-compatible knobs, passed through to engines that support
	// them. They are pointers so "not provided" is distinct from zero.
	TopP           *float64        `json:"top_p,omitempty"`
	Stop           []string        `json:"stop,omitempty"`
	Seed           *int            `json:"seed,omitempty"`
	Tools          json.RawMessage `json:"tools,omitempty"`
	ToolChoice     json.RawMessage `json:"tool_choice,omitempty"`
	ResponseFormat json.RawMessage `json:"response_format,omitempty"`
}

type Chunk struct {
	Text  string
	Usage *Usage
	Err   error
	// RawDelta is an OpenAI-shaped delta object (may contain tool_calls or
	// other fields the gateway does not understand). Forwarded verbatim.
	RawDelta json.RawMessage
}

type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// Adapter runs a chat completion against one deployment.
type Adapter interface {
	// Name returns the engine identifier (ollama, llamacpp, vllm, demo).
	Name() string
	// Chat streams tokens. It must close the channel when done.
	Chat(ctx context.Context, dep model.Deployment, req ChatRequest) <-chan Chunk
	// Healthy reports whether the backend is reachable.
	Healthy(ctx context.Context, dep model.Deployment) bool
}

// Lifecycle is implemented by adapters that need to allocate resources before
// serving and release them afterwards. The hub calls these around a
// deployment's life; an adapter without state simply does not implement it.
type Lifecycle interface {
	// Provision prepares the deployment (load weights, start workers, pull
	// the model, or start remote RPC workers for a split). It must be safe to
	// call more than once and should honour ctx cancellation.
	Provision(ctx context.Context, dep model.Deployment) error
	// Teardown releases everything Provision allocated.
	Teardown(ctx context.Context, dep model.Deployment) error
}

// ---------------------------------------------------------------------------
// Demo adapter: deterministic synthetic streaming so the product is fully
// explorable without a GPU. It is the default when no engine is configured.
// ---------------------------------------------------------------------------

type DemoAdapter struct {
	LatencyMs float64
}

func (d *DemoAdapter) Name() string { return "demo" }

func (d *DemoAdapter) Healthy(ctx context.Context, dep model.Deployment) bool { return true }

func (d *DemoAdapter) Chat(ctx context.Context, dep model.Deployment, req ChatRequest) <-chan Chunk {
	out := make(chan Chunk, 8)
	go func() {
		defer close(out)
		// First-token latency models model residency: a warm full replica is
		// fast, a split or SSD deployment pays cross-node / disk cost.
		ttft := 40.0
		switch dep.Kind {
		case "split":
			ttft = 260
		case "ssd":
			ttft = 900
		case "offload":
			ttft = 180
		}
		select {
		case <-time.After(time.Duration(ttft) * time.Millisecond):
		case <-ctx.Done():
			out <- Chunk{Err: ctx.Err()}
			return
		}

		tps := dep.TokPS
		if tps <= 0 {
			tps = 20
		}
		// Interval between tokens.
		interval := time.Duration(float64(time.Second) / tps)
		if interval < time.Millisecond {
			interval = time.Millisecond
		}

		prompt := lastUser(req.Messages)
		answer := synthesize(dep, prompt)

		max := req.MaxTokens
		if max <= 0 {
			max = 256
		}
		runes := []rune(answer)
		if len(runes) > max {
			runes = runes[:max]
		}
		promptTokens := len([]rune(prompt))/4 + 8
		// Stream in small groups so it looks like real tokens.
		for i := 0; i < len(runes); {
			n := 2 + (i % 3)
			if i+n > len(runes) {
				n = len(runes) - i
			}
			select {
			case <-ctx.Done():
				out <- Chunk{Err: ctx.Err()}
				return
			case <-time.After(interval * time.Duration(n)):
			}
			out <- Chunk{Text: string(runes[i : i+n])}
			i += n
		}
		out <- Chunk{Usage: &Usage{
			PromptTokens:     promptTokens,
			CompletionTokens: len(runes),
			TotalTokens:      promptTokens + len(runes),
		}}
	}()
	return out
}

func lastUser(msgs []ChatMessage) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "user" || msgs[i].Role == "" {
			return msgs[i].Content
		}
	}
	return ""
}

func synthesize(dep model.Deployment, prompt string) string {
	short := strings.TrimSpace(prompt)
	if len([]rune(short)) > 60 {
		short = string([]rune(short)[:60]) + "…"
	}
	layerInfo := ""
	if len(dep.LayerSplit) > 0 {
		var parts []string
		for _, st := range dep.Stages {
			parts = append(parts, fmt.Sprintf("%s:%d层", st.NodeID, st.Layers))
		}
		layerInfo = "（跨机切分 " + strings.Join(parts, " + ") + "）"
	}
	switch dep.Kind {
	case "single":
		return fmt.Sprintf("【%s · 单机全量 · %s】收到：「%s」。\n\n我正完整驻留在显存中，所有 %d 层都在本机执行，没有任何跨机通信。单请求延迟最低，适合对首字延迟敏感的交互式对话。\n\n这条回答由 Lanhive 的演示引擎生成，用于验证网关路由与流式链路。接入 Ollama / llama.cpp / vLLM 后，这里会是真实模型的输出。",
			dep.ModelName, dep.Quant, short, layerCount(dep))
	case "offload":
		return fmt.Sprintf("【%s · GPU+CPU 卸载 · %s】收到：「%s」。\n\n模型的一部分层在显存中，其余层在系统内存里流式读取。这是在千兆网络下跑大模型的稳妥选择——虽然比全量副本慢，但不会因为一台机器掉线而整个请求作废。\n\n（演示输出，用于验证调度链路。）",
			dep.ModelName, dep.Quant, short)
	case "split":
		return fmt.Sprintf("【%s · 跨机切分 · %s】收到：「%s」。\n\n这个模型被切成了多段%s，每个 token 都要在节点之间传递激活值。链路质量直接决定速度——这也是 Lanhive 在规划阶段就会比较「跨机」与「CPU 卸载」孰快的原因。\n\n（演示输出，用于验证跨机流水线链路。）",
			dep.ModelName, dep.Quant, short, layerInfo)
	case "ssd":
		return fmt.Sprintf("【%s · SSD 流式 · %s】收到：「%s」。\n\n这是 MoE 模型：总参数远大于每 token 激活的参数，所以权重可以留在 SSD 上，只按需读取当前 token 用到的专家。速度慢，但它让「单机装不下的模型」变得可以运行。\n\n（演示输出。）",
			dep.ModelName, dep.Quant, short)
	default:
		return fmt.Sprintf("【%s】收到：「%s」。\n\n（演示输出。）", dep.ModelName, short)
	}
}

func layerCount(dep model.Deployment) int {
	n := 0
	for _, v := range dep.LayerSplit {
		n += v
	}
	if n == 0 {
		return 80
	}
	return n
}

// ---------------------------------------------------------------------------
// Ollama adapter (OpenAI-compatible /api/chat streaming)
// ---------------------------------------------------------------------------

type OllamaAdapter struct {
	Client *http.Client
}

func (o *OllamaAdapter) Name() string { return "ollama" }

func (o *OllamaAdapter) Healthy(ctx context.Context, dep model.Deployment) bool {
	base := dep.EngineBase()
	if base == "" {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, "GET", base+"/api/tags", nil)
	if err != nil {
		return false
	}
	resp, err := o.client().Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == 200
}

// sharedTransport bounds connection setup and header wait without capping a
// long generation: a hung engine should fail the dial, not hold a request for
// ever, while a slow first token is still allowed.
var sharedTransport = &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
	TLSHandshakeTimeout:   10 * time.Second,
	ResponseHeaderTimeout: 10 * time.Minute,
	IdleConnTimeout:       90 * time.Second,
}

func defaultHTTPClient() *http.Client { return &http.Client{Transport: sharedTransport} }

func (o *OllamaAdapter) client() *http.Client {
	if o.Client != nil {
		return o.Client
	}
	return defaultHTTPClient()
}

func (o *OllamaAdapter) Chat(ctx context.Context, dep model.Deployment, req ChatRequest) <-chan Chunk {
	out := make(chan Chunk, 8)
	go func() {
		defer close(out)
		base := dep.EngineBase()
		if base == "" {
			out <- Chunk{Err: errors.New("deployment has no engine address")}
			return
		}
		options := map[string]any{"num_predict": req.MaxTokens, "temperature": req.Temp}
		if req.TopP != nil {
			options["top_p"] = *req.TopP
		}
		if len(req.Stop) > 0 {
			options["stop"] = req.Stop
		}
		if req.Seed != nil {
			options["seed"] = *req.Seed
		}
		if dep.Ctx > 0 {
			options["num_ctx"] = dep.Ctx
		}
		payload := map[string]any{
			"model":    dep.EngineModelName(),
			"messages": req.Messages,
			"stream":   true,
			"options":  options,
		}
		if len(req.Tools) > 0 {
			payload["tools"] = json.RawMessage(req.Tools)
		}
		body, _ := json.Marshal(payload)
		url := strings.TrimRight(base, "/") + "/api/chat"
		httpReq, err := http.NewRequestWithContext(ctx, "POST", url, strings.NewReader(string(body)))
		if err != nil {
			out <- Chunk{Err: err}
			return
		}
		httpReq.Header.Set("Content-Type", "application/json")
		resp, err := o.client().Do(httpReq)
		if err != nil {
			out <- Chunk{Err: err}
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			out <- Chunk{Err: fmt.Errorf("ollama %s: %d", url, resp.StatusCode)}
			return
		}
		dec := json.NewDecoder(resp.Body)
		var promptTok, completionTok int
		for dec.More() {
			var line struct {
				Message struct {
					Content   string          `json:"content"`
					ToolCalls json.RawMessage `json:"tool_calls"`
				} `json:"message"`
				Done            bool `json:"done"`
				PromptEvalCount int  `json:"prompt_eval_count"`
				EvalCount       int  `json:"eval_count"`
			}
			if err := dec.Decode(&line); err != nil {
				out <- Chunk{Err: err}
				return
			}
			if line.Message.Content != "" {
				out <- Chunk{Text: line.Message.Content}
			}
			if len(line.Message.ToolCalls) > 0 && string(line.Message.ToolCalls) != "null" {
				// Ollama returns tool calls in nearly the OpenAI shape; the
				// gateway passes them through as a delta so clients see them.
				out <- Chunk{RawDelta: json.RawMessage(`{"tool_calls":` + string(line.Message.ToolCalls) + `}`)}
			}
			if line.Done {
				promptTok = line.PromptEvalCount
				completionTok = line.EvalCount
			}
		}
		out <- Chunk{Usage: &Usage{PromptTokens: promptTok, CompletionTokens: completionTok, TotalTokens: promptTok + completionTok}}
	}()
	return out
}

// ---------------------------------------------------------------------------
// llama.cpp server adapter (OpenAI-compatible /v1/chat/completions SSE)
// ---------------------------------------------------------------------------

type LlamaCppAdapter struct {
	Client *http.Client
}

func (l *LlamaCppAdapter) Name() string { return "llamacpp" }

func (l *LlamaCppAdapter) Healthy(ctx context.Context, dep model.Deployment) bool {
	base := dep.EngineBase()
	if base == "" {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, "GET", base+"/health", nil)
	if err != nil {
		return false
	}
	resp, err := l.client().Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == 200
}

func (l *LlamaCppAdapter) client() *http.Client {
	if l.Client != nil {
		return l.Client
	}
	return defaultHTTPClient()
}

func (l *LlamaCppAdapter) Chat(ctx context.Context, dep model.Deployment, req ChatRequest) <-chan Chunk {
	out := make(chan Chunk, 8)
	go func() {
		defer close(out)
		base := dep.EngineBase()
		if base == "" {
			out <- Chunk{Err: errors.New("deployment has no engine address")}
			return
		}
		payload := map[string]any{
			"model":       dep.EngineModelName(),
			"messages":    req.Messages,
			"max_tokens":  req.MaxTokens,
			"temperature": req.Temp,
			"stream":      true,
			// Ask for usage in the final SSE chunk (vLLM and llama.cpp both
			// honour this; without it usage is never reported).
			"stream_options": map[string]any{"include_usage": true},
		}
		if req.TopP != nil {
			payload["top_p"] = *req.TopP
		}
		if len(req.Stop) > 0 {
			payload["stop"] = req.Stop
		}
		if req.Seed != nil {
			payload["seed"] = *req.Seed
		}
		if len(req.Tools) > 0 {
			payload["tools"] = json.RawMessage(req.Tools)
		}
		if len(req.ToolChoice) > 0 {
			payload["tool_choice"] = json.RawMessage(req.ToolChoice)
		}
		if len(req.ResponseFormat) > 0 {
			payload["response_format"] = json.RawMessage(req.ResponseFormat)
		}
		body, _ := json.Marshal(payload)
		url := strings.TrimRight(base, "/") + "/v1/chat/completions"
		httpReq, err := http.NewRequestWithContext(ctx, "POST", url, strings.NewReader(string(body)))
		if err != nil {
			out <- Chunk{Err: err}
			return
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Accept", "text/event-stream")
		resp, err := l.client().Do(httpReq)
		if err != nil {
			out <- Chunk{Err: err}
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
			out <- Chunk{Err: fmt.Errorf("llamacpp %s: %d %s", url, resp.StatusCode, strings.TrimSpace(string(msg)))}
			return
		}

		// OpenAI-compatible servers stream Server-Sent Events:
		//   data: {"choices":[{"delta":{...}}]}\n\n
		//   data: [DONE]\n\n
		// json.Decoder cannot parse the "data:" prefix; this used to produce
		// zero tokens with zero errors. Scan lines, accumulate multi-line data
		// fields, and parse each event.
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
		var dataBuf strings.Builder
		var usage *Usage
		flush := func() bool {
			raw := strings.TrimSpace(dataBuf.String())
			dataBuf.Reset()
			if raw == "" {
				return true
			}
			if raw == "[DONE]" {
				return false
			}
			var ev struct {
				Choices []struct {
					Delta json.RawMessage `json:"delta"`
					Text  string          `json:"text"` // legacy /v1/completions
				} `json:"choices"`
				Usage *Usage `json:"usage"`
			}
			if err := json.Unmarshal([]byte(raw), &ev); err != nil {
				// An unparseable event is a protocol error, not an EOF.
				out <- Chunk{Err: fmt.Errorf("引擎 SSE 数据无法解析: %w", err)}
				return false
			}
			if ev.Usage != nil {
				usage = ev.Usage
			}
			for _, c := range ev.Choices {
				if c.Text != "" {
					out <- Chunk{Text: c.Text}
				}
				if len(c.Delta) > 0 && string(c.Delta) != "null" {
					var d struct {
						Content string `json:"content"`
					}
					_ = json.Unmarshal(c.Delta, &d)
					if d.Content != "" {
						out <- Chunk{Text: d.Content, RawDelta: c.Delta}
					} else {
						// Tool calls, role-only deltas, etc.: forward verbatim so
						// OpenAI clients still see them.
						out <- Chunk{RawDelta: c.Delta}
					}
				}
			}
			return true
		}
		done := false
		for scanner.Scan() {
			line := scanner.Text()
			if line == "" {
				if !flush() {
					done = true
					break
				}
				continue
			}
			if strings.HasPrefix(line, ":") {
				continue // SSE comment / keep-alive
			}
			if strings.HasPrefix(line, "data:") {
				part := strings.TrimPrefix(line, "data:")
				part = strings.TrimPrefix(part, " ")
				if dataBuf.Len() > 0 {
					dataBuf.WriteByte('\n')
				}
				dataBuf.WriteString(part)
				continue
			}
			// event: / id: / retry: are ignored; the data line carries the payload.
		}
		if !done {
			flush()
		}
		if err := scanner.Err(); err != nil && ctx.Err() == nil {
			out <- Chunk{Err: fmt.Errorf("读取引擎流失败: %w", err)}
			return
		}
		if usage != nil {
			out <- Chunk{Usage: usage}
		}
	}()
	return out
}

// ---------------------------------------------------------------------------
// Registry
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Embeddings. Embedding models in the catalog are served through the same
// OpenAI-compatible gateway, so RAG clients do not need a second endpoint.
// ---------------------------------------------------------------------------

// Embedder is implemented by adapters whose backend can produce embeddings.
// The optional interface mirrors Lifecycle: adapters that cannot embed simply
// do not implement it.
type Embedder interface {
	Embed(ctx context.Context, dep model.Deployment, input []string) ([][]float64, error)
}

// Demo embeddings are deterministic unit vectors derived from the input, so
// the endpoint and its shape can be exercised without a real backend.
func (d *DemoAdapter) Embed(ctx context.Context, dep model.Deployment, input []string) ([][]float64, error) {
	out := make([][]float64, len(input))
	for i, s := range input {
		v := make([]float64, 16)
		var h uint64 = 1469598103934665603
		for j := 0; j < len(s); j++ {
			h ^= uint64(s[j])
			h *= 1099511628211
		}
		for k := range v {
			h = h*6364136223846793005 + 1442695040888963407
			v[k] = float64(int64(h>>11)%2000-1000) / 1000
		}
		out[i] = v
	}
	return out, nil
}

// Embed calls Ollama's /api/embed, falling back to the older per-prompt
// /api/embeddings endpoint used by pre-0.3 releases.
func (o *OllamaAdapter) Embed(ctx context.Context, dep model.Deployment, input []string) ([][]float64, error) {
	base := dep.EngineBase()
	if base == "" {
		return nil, errors.New("deployment has no engine address")
	}
	body, _ := json.Marshal(map[string]any{"model": dep.EngineModelName(), "input": input})
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(base, "/")+"/api/embed", strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := o.client().Do(req)
	if err == nil && resp.StatusCode == 200 {
		defer resp.Body.Close()
		var out struct {
			Embeddings [][]float64 `json:"embeddings"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			return nil, err
		}
		if len(out.Embeddings) == len(input) {
			return out.Embeddings, nil
		}
	} else if resp != nil {
		resp.Body.Close()
	}

	// Legacy endpoint: one request per prompt.
	out := make([][]float64, 0, len(input))
	for _, s := range input {
		b, _ := json.Marshal(map[string]any{"model": dep.EngineModelName(), "prompt": s})
		r, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(base, "/")+"/api/embeddings", strings.NewReader(string(b)))
		if err != nil {
			return nil, err
		}
		r.Header.Set("Content-Type", "application/json")
		resp, err := o.client().Do(r)
		if err != nil {
			return nil, fmt.Errorf("ollama embed: %w", err)
		}
		var one struct {
			Embedding []float64 `json:"embedding"`
		}
		derr := json.NewDecoder(resp.Body).Decode(&one)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("ollama /api/embeddings: %d", resp.StatusCode)
		}
		if derr != nil {
			return nil, derr
		}
		out = append(out, one.Embedding)
	}
	return out, nil
}

// Embed uses the OpenAI-compatible /v1/embeddings endpoint (llama.cpp, vLLM).
func (l *LlamaCppAdapter) Embed(ctx context.Context, dep model.Deployment, input []string) ([][]float64, error) {
	base := dep.EngineBase()
	if base == "" {
		return nil, errors.New("deployment has no engine address")
	}
	body, _ := json.Marshal(map[string]any{"model": dep.EngineModelName(), "input": input})
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(base, "/")+"/v1/embeddings", strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := l.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("llamacpp /v1/embeddings: %d", resp.StatusCode)
	}
	var out struct {
		Data []struct {
			Embedding []float64 `json:"embedding"`
			Index     int       `json:"index"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	vecs := make([][]float64, len(out.Data))
	for i, d := range out.Data {
		idx := d.Index
		if idx < 0 || idx >= len(vecs) {
			idx = i
		}
		vecs[idx] = d.Embedding
	}
	return vecs, nil
}

// Registry resolves an engine name to an adapter. Deploy registers the RPC
// adapter at runtime while request goroutines read the map, so it is guarded.
type Registry struct {
	mu       sync.RWMutex
	adapters map[string]Adapter
	fallback Adapter
	warned   map[string]bool // engine names already reported as unknown
}

func NewRegistry(engineName string) *Registry {
	r := &Registry{
		adapters: map[string]Adapter{
			"ollama":   &OllamaAdapter{},
			"llamacpp": &LlamaCppAdapter{},
			"vllm":     &LlamaCppAdapter{}, // vLLM exposes the same OpenAI SSE shape
			// "agent" is a llama-server a node agent started on request.
			"agent": &LlamaCppAdapter{},
		},
		fallback: &DemoAdapter{},
		warned:   map[string]bool{},
	}
	if engineName != "" && engineName != "auto" {
		if a, ok := r.adapters[engineName]; ok {
			r.fallback = a
		}
	}
	return r
}

func (r *Registry) For(dep model.Deployment) Adapter {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if dep.Mode == "demo" {
		return &DemoAdapter{}
	}
	if a, ok := r.adapters[dep.Engine]; ok {
		return a
	}
	// An unknown engine silently became the demo adapter, so a typo in the
	// engine setting looked like "it works" while every answer was synthetic.
	// Say so once per engine name instead of on every request.
	if dep.Engine != "" && dep.Engine != "auto" {
		if _, seen := r.warned[dep.Engine]; !seen {
			r.warned[dep.Engine] = true
			log.Printf("[engine] 未知引擎 %q，回退到 %s。可选: demo, ollama, llamacpp, vllm, rpc, agent",
				dep.Engine, r.fallback.Name())
		}
	}
	return r.fallback
}

// IsDemo reports whether this registry resolves unknown engines to the demo
// adapter, i.e. whether the coordinator is running without a real backend.
func (r *Registry) IsDemo() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.fallback.(*DemoAdapter)
	return ok
}

// Register installs or replaces an adapter, so the RPC manager can serve split
// deployments under the name "rpc".
func (r *Registry) Register(name string, a Adapter) {
	r.mu.Lock()
	r.adapters[name] = a
	r.mu.Unlock()
}

// SetDefault swaps the fallback adapter when the operator changes the engine
// in Settings. Deployments record their own engine name, so this only affects
// deployments that do not name a known adapter.
func (r *Registry) SetDefault(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if a, ok := r.adapters[name]; ok {
		r.fallback = a
		return
	}
	r.fallback = &DemoAdapter{}
}

// Lookup returns the adapter registered for a name, or nil.
func (r *Registry) Lookup(name string) Adapter {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.adapters[name]
}
