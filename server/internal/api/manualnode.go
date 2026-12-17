package api

// Manual nodes: add an existing inference engine by address, without installing
// an agent on that machine.
//
// The normal path is "install the agent, it heartbeats". That is the right path
// for a cluster you manage, but it is a hard requirement for a first test: a
// machine that already runs Ollama should be usable by typing its address.
// A manual node has no heartbeat, so the coordinator probes its engine directly
// to decide whether it is online, and it can serve deployments but cannot be
// asked to load a model (there is no agent to ask).

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/seramys/lanhive/server/internal/model"
)

// manualProbe is what the coordinator learns about an engine it did not start.
type manualProbe struct {
	Engine     string      `json:"engine"`
	Models     []string    `json:"models"`
	GPUs       []model.GPU `json:"gpus"`
	RAMTotalMB int         `json:"ramTotalMb"`
	CPUCores   int         `json:"cpuCores"`
	Reachable  bool        `json:"reachable"`
	Detail     string      `json:"detail"`
}

// handleAddManualNode registers a node by engine address.
//
// Body: {"address":"http://192.168.1.20:11434","name":"书房PC","engine":"ollama"}
// The address is probed before it is accepted, so a typo is reported at once
// instead of showing up as a deployment that never becomes ready.
func (s *Server) handleAddManualNode(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Address string `json:"address"`
		Name    string `json:"name"`
		Engine  string `json:"engine"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, 400, err)
		return
	}
	addr := strings.TrimSpace(body.Address)
	if addr == "" {
		writeErr(w, 400, fmt.Errorf("address 必填，例如 http://192.168.1.20:11434"))
		return
	}
	if !strings.Contains(addr, "://") {
		addr = "http://" + addr
	}
	u, err := url.Parse(addr)
	if err != nil || u.Host == "" {
		writeErr(w, 400, fmt.Errorf("地址无效：%s", body.Address))
		return
	}
	engine := strings.ToLower(strings.TrimSpace(body.Engine))
	if engine == "" {
		engine = guessEngine(u)
	}
	if engine == "" {
		writeErr(w, 400, fmt.Errorf("无法判断引擎类型，请指定 engine: ollama 或 llamacpp"))
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	probe, err := probeEngine(ctx, engine, addr)
	if err != nil {
		writeErr(w, 400, err)
		return
	}

	name := strings.TrimSpace(body.Name)
	if name == "" {
		name = u.Hostname()
	}
	host := u.Hostname()
	id := "manual-" + strings.NewReplacer(":", "-", ".", "-").Replace(u.Host)

	n := model.Node{
		ID:           id,
		Name:         name,
		Host:         host,
		OS:           "unknown",
		Arch:         "unknown",
		Status:       model.NodeOnline,
		Sharing:      true,
		Engine:       engine,
		EngineAddr:   addr,
		Manual:       true,
		ModelFiles:   probe.Models,
		GPUs:         probe.GPUs,
		RAMTotalMB:   probe.RAMTotalMB,
		CPUCores:     probe.CPUCores,
		LinkMbps:     1000,
		LinkRTTms:    0.6,
		Capabilities: []string{}, // no agent: cannot be asked to load a model
	}
	s.Store.UpsertNode(n)
	// UpsertNode treats a heartbeat as proof of life and would normally set
	// online; a manual node has no heartbeat, so pin it explicitly.
	s.Store.SetNodeStatus(id, model.NodeOnline)
	s.Store.AddTrace(model.Trace{
		Kind: "node", Title: "已手动添加节点 · " + name,
		Detail: fmt.Sprintf("%s · %s · %d 个模型", addr, engine, len(probe.Models)),
		Status: "done",
	})
	writeJSON(w, 200, map[string]any{"ok": true, "id": id, "probe": probe})
}

// guessEngine picks an engine from the URL shape. Ollama's default port is
// 11434 and llama.cpp / vLLM use 8080, which covers the common cases; anything
// else must be named explicitly.
func guessEngine(u *url.URL) string {
	switch u.Port() {
	case "11434":
		return "ollama"
	case "8080", "8000":
		return "llamacpp"
	}
	return ""
}

// probeEngine asks the engine what it is and what it can serve.
func probeEngine(ctx context.Context, engine, addr string) (manualProbe, error) {
	base := strings.TrimRight(addr, "/")
	client := &http.Client{Timeout: 8 * time.Second}
	out := manualProbe{Engine: engine}

	switch engine {
	case "ollama":
		resp, err := doGET(ctx, client, base+"/api/tags")
		if err != nil {
			return out, fmt.Errorf("连不上 Ollama（%s）：%v\n检查：Ollama 是否在跑、是否设置了 OLLAMA_HOST=0.0.0.0、防火墙是否放行", addr, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return out, fmt.Errorf("Ollama 返回 HTTP %d", resp.StatusCode)
		}
		var tags struct {
			Models []struct {
				Name  string `json:"name"`
				Model string `json:"model"`
			} `json:"models"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&tags); err != nil {
			return out, fmt.Errorf("无法解析 Ollama 响应：%v", err)
		}
		for _, m := range tags.Models {
			if m.Name != "" {
				out.Models = append(out.Models, m.Name)
			} else if m.Model != "" {
				out.Models = append(out.Models, m.Model)
			}
		}
		out.Reachable = true
		out.Detail = fmt.Sprintf("Ollama 可达，%d 个模型", len(out.Models))
		// Ollama does not report hardware over HTTP. The node joins with zero
		// VRAM, which means the planner will not place a model here until the
		// operator fills it in; that is honest rather than guessing.
		return out, nil

	case "llamacpp", "vllm":
		resp, err := doGET(ctx, client, base+"/health")
		if err != nil {
			return out, fmt.Errorf("连不上引擎（%s）：%v\n检查：服务是否在跑、是否绑定 0.0.0.0、防火墙", addr, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return out, fmt.Errorf("引擎 /health 返回 HTTP %d", resp.StatusCode)
		}
		// /v1/models lists what this server has loaded.
		if r2, err := doGET(ctx, client, base+"/v1/models"); err == nil {
			var list struct {
				Data []struct {
					ID string `json:"id"`
				} `json:"data"`
			}
			if json.NewDecoder(r2.Body).Decode(&list) == nil {
				for _, m := range list.Data {
					if m.ID != "" {
						out.Models = append(out.Models, m.ID)
					}
				}
			}
			r2.Body.Close()
		}
		out.Reachable = true
		out.Detail = fmt.Sprintf("%s 可达，%d 个模型", engine, len(out.Models))
		return out, nil
	}
	return out, fmt.Errorf("不支持的引擎：%s", engine)
}

func doGET(ctx context.Context, c *http.Client, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "lanhive-probe")
	return c.Do(req)
}

// ProbeManualNodes is the exported entry point the hub's health loop calls.
func (s *Server) ProbeManualNodes(ctx context.Context) { s.probeManualNodes(ctx) }

// probeManualNodes refreshes the online state of manual nodes by asking their
// engine. Called from the health loop; a node that stops answering goes
// offline so routing stops sending it requests.
func (s *Server) probeManualNodes(ctx context.Context) {
	for _, n := range s.Store.Nodes() {
		if !n.Manual {
			continue
		}
		probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		_, err := probeEngine(probeCtx, n.Engine, n.EngineAddr)
		cancel()
		want := model.NodeOnline
		if err != nil {
			want = model.NodeOffline
		}
		if n.Status != want {
			s.Store.SetNodeStatus(n.ID, want)
		}
	}
}
