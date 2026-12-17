package engine

// Real provisioning for the HTTP engines.
//
// A deployment is only "ready" once the engine can actually serve the model.
// For Ollama that means the model is pulled and resident; for llama.cpp the
// server reports healthy and lists the model. No timers, no estimates — the
// adapter asks the engine and waits for the real answer.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/seramys/lanhive/server/internal/model"
	"github.com/seramys/lanhive/server/internal/netx"
)

// Provision makes an Ollama deployment actually servable.
func (o *OllamaAdapter) Provision(ctx context.Context, dep model.Deployment) error {
	base := dep.EngineBase()
	if base == "" {
		return fmt.Errorf("部署没有引擎地址：请确认节点上报了 engineAddr")
	}
	name := dep.EngineModelName()

	// Pull if absent. Pull is idempotent and returns quickly when cached.
	has, err := o.hasModel(ctx, base, name)
	if err != nil {
		return err
	}
	if !has {
		if err := o.pull(ctx, base, name); err != nil {
			return err
		}
	}
	// Warm the model into memory with a 1-token completion so the first real
	// request does not pay the load cost.
	if err := o.warm(ctx, base, name); err != nil {
		return err
	}
	return nil
}

// Teardown unloads the model to free VRAM. Ollama's keep_alive=0 does this.
func (o *OllamaAdapter) Teardown(ctx context.Context, dep model.Deployment) error {
	base := dep.EngineBase()
	if base == "" {
		return nil
	}
	body, _ := json.Marshal(map[string]any{
		"model":      dep.EngineModelName(),
		"keep_alive": 0,
	})
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(base, "/")+"/api/generate", strings.NewReader(string(body)))
	if err != nil {
		return nil
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := o.client().Do(req)
	if err == nil {
		resp.Body.Close()
	}
	return nil
}

func (o *OllamaAdapter) hasModel(ctx context.Context, base, name string) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(base, "/")+"/api/tags", nil)
	if err != nil {
		return false, err
	}
	resp, err := o.client().Do(req)
	if err != nil {
		return false, fmt.Errorf("Ollama 不可达 (%s): %w", base, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return false, fmt.Errorf("Ollama /api/tags 返回 %d", resp.StatusCode)
	}
	var tags struct {
		Models []struct {
			Name  string `json:"name"`
			Model string `json:"model"`
		} `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tags); err != nil {
		return false, err
	}
	// Ollama tags carry a ":tag" suffix; compare on the base name.
	want := strings.SplitN(name, ":", 2)[0]
	for _, m := range tags.Models {
		if strings.HasPrefix(m.Name, want) || strings.HasPrefix(m.Model, want) {
			return true, nil
		}
	}
	return false, nil
}

func (o *OllamaAdapter) pull(ctx context.Context, base, name string) error {
	body, _ := json.Marshal(map[string]any{"model": name, "stream": false})
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(base, "/")+"/api/pull", strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	// Pulling tens of GB can take many minutes.
	client := netx.Client(0)
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("拉取模型 %s 失败: %w", name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("拉取模型 %s 失败: %d %s", name, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	// Drain so the pull completes before returning.
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

func (o *OllamaAdapter) warm(ctx context.Context, base, name string) error {
	body, _ := json.Marshal(map[string]any{
		"model":      name,
		"prompt":     "hi",
		"stream":     false,
		"keep_alive": "30m",
		"options":    map[string]any{"num_predict": 1},
	})
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(base, "/")+"/api/generate", strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 10 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("预热模型 %s 失败: %w", name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("预热模型 %s 返回 %d", name, resp.StatusCode)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

// ---------------------------------------------------------------------------
// llama.cpp
// ---------------------------------------------------------------------------

// Provision waits for the llama.cpp server to report healthy. The server loads
// weights at startup, so health is the real readiness signal.
func (l *LlamaCppAdapter) Provision(ctx context.Context, dep model.Deployment) error {
	base := dep.EngineBase()
	if base == "" {
		return fmt.Errorf("部署没有引擎地址：请确认节点上报了 engineAddr")
	}
	return waitHealthy(ctx, strings.TrimRight(base, "/")+"/health", 5*time.Minute)
}

// Teardown is a no-op for a shared llama-server; the process is owned by the
// node's agent, not by the deployment.
func (l *LlamaCppAdapter) Teardown(ctx context.Context, dep model.Deployment) error { return nil }
