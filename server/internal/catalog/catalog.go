package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/seramys/lanhive/server/internal/model"
	"github.com/seramys/lanhive/server/internal/netx"
)

// Q4_K_M / Q5_K_M / Q8_0 / FP16 byte-per-weight ratios.
var stdQuants = []model.Quant{
	{Name: "Q3_K_M", BytesPerWeight: 0.40},
	{Name: "Q4_K_M", BytesPerWeight: 0.53},
	{Name: "Q5_K_M", BytesPerWeight: 0.64},
	{Name: "Q6_K", BytesPerWeight: 0.74},
	{Name: "Q8_0", BytesPerWeight: 0.98},
	{Name: "FP16", BytesPerWeight: 1.90},
}

func q(name string) model.Quant {
	for _, x := range stdQuants {
		if x.Name == name {
			return x
		}
	}
	return stdQuants[1]
}

// ollamaTags maps catalog ids to the tags Ollama actually publishes. Without
// this mapping the gateway sent ids like "qwen2.5-32b" to Ollama, which has no
// such tag (it is "qwen2.5:32b"), so every deployment failed to pull.
var ollamaTags = map[string]string{
	"qwen2.5-72b":       "qwen2.5:72b",
	"qwen2.5-32b":       "qwen2.5:32b",
	"qwen2.5-coder-32b": "qwen2.5-coder:32b",
	"llama3.3-70b":      "llama3.3:70b",
	"llama3.1-8b":       "llama3.1:8b",
	"qwen3-30b-a3b":     "qwen3:30b-a3b",
	"deepseek-v3":       "deepseek-v3:671b",
	"mixtral-8x7b":      "mixtral:8x7b",
	"phi4-14b":          "phi4:14b",
	"gemma2-27b":        "gemma2:27b",
	"embedding-bge-m3":  "bge-m3",
}

// ggufRepos maps a catalog id to a Hugging Face repository that publishes its
// GGUF files. A node that does not have the file downloads it from here when
// the coordinator asks it to load the model, so a deployment never requires
// copying weights by hand.
var ggufRepos = map[string]string{
	"qwen2.5-72b":       "Qwen/Qwen2.5-72B-Instruct-GGUF",
	"qwen2.5-32b":       "Qwen/Qwen2.5-32B-Instruct-GGUF",
	"qwen2.5-coder-32b": "Qwen/Qwen2.5-Coder-32B-Instruct-GGUF",
	"llama3.3-70b":      "bartowski/Llama-3.3-70B-Instruct-GGUF",
	"llama3.1-8b":       "bartowski/Llama-3.1-8B-Instruct-GGUF",
	"qwen3-30b-a3b":     "Qwen/Qwen3-30B-A3B-GGUF",
	"deepseek-v3":       "bartowski/DeepSeek-V3-GGUF",
	"mixtral-8x7b":      "TheBloke/Mixtral-8x7B-Instruct-v0.1-GGUF",
	"phi4-14b":          "bartowski/phi-4-GGUF",
	"gemma2-27b":        "bartowski/gemma-2-27b-it-GGUF",
}

// GGUFRepo returns the Hugging Face repository that publishes a model's GGUF
// files, or "" when none is known.
func GGUFRepo(modelID string) string { return ggufRepos[modelID] }

// ResolveGGUF asks a repository's file listing for a GGUF matching the quant.
// Repositories name files inconsistently ("Qwen2.5-32B-Instruct-Q4_K_M.gguf"
// vs "qwen2.5-32b-q4_k_m.gguf"), so guessing a URL fails about as often as it
// works. It returns the file name and its download URL.
func ResolveGGUF(ctx context.Context, repo, quant string) (name, url string, err error) {
	if repo == "" {
		return "", "", fmt.Errorf("没有该模型的 GGUF 仓库")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", "https://huggingface.co/api/models/"+repo+"/tree/main", nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", "lanhive-catalog")
	resp, err := netx.Client(15 * time.Second).Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", "", fmt.Errorf("Hugging Face 返回 HTTP %d", resp.StatusCode)
	}
	var entries []struct {
		Type string `json:"type"`
		Path string `json:"path"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&entries); err != nil {
		return "", "", err
	}
	want := strings.ToLower(quant)
	// Prefer an exact quant match; fall back to the first GGUF.
	var fallback string
	for _, e := range entries {
		if e.Type != "file" || !strings.HasSuffix(strings.ToLower(e.Path), ".gguf") {
			continue
		}
		if strings.Contains(strings.ToLower(e.Path), want) {
			name = filepath.Base(e.Path)
			return name, "https://huggingface.co/" + repo + "/resolve/main/" + e.Path, nil
		}
		if fallback == "" {
			fallback = e.Path
		}
	}
	if fallback != "" {
		return filepath.Base(fallback), "https://huggingface.co/" + repo + "/resolve/main/" + fallback, nil
	}
	return "", "", fmt.Errorf("仓库 %s 中没有 GGUF 文件", repo)
}

// Catalog is a curated set of models with enough architectural detail for the
// cost model to be meaningful. Real numbers, not placeholders.
func Catalog() []model.ModelSpec {
	specs := []model.ModelSpec{
		{
			ID: "qwen2.5-72b", Name: "Qwen2.5-72B", Family: "Qwen2.5",
			ParamsB: 72.7, Layers: 80, HiddenDim: 8192, Heads: 64, KVHeads: 8, HeadDim: 128,
			ContextLen: 131072, Arch: "dense", DefaultQuant: "Q4_K_M",
			Quants:    []model.Quant{q("Q3_K_M"), q("Q4_K_M"), q("Q5_K_M"), q("Q8_0")},
			Downloads: 2840000, License: "Apache-2.0",
			Description: "通用旗舰模型，53.6 GB (Q4) 装不下 24G 单卡，是跨机切分的典型目标。",
		},
		{
			ID: "qwen2.5-32b", Name: "Qwen2.5-32B", Family: "Qwen2.5",
			ParamsB: 32.8, Layers: 64, HiddenDim: 5120, Heads: 40, KVHeads: 8, HeadDim: 128,
			ContextLen: 131072, Arch: "dense", DefaultQuant: "Q4_K_M",
			Quants:    []model.Quant{q("Q3_K_M"), q("Q4_K_M"), q("Q5_K_M"), q("Q8_0")},
			Downloads: 3910000, License: "Apache-2.0",
			Description: "单张 24G 卡可跑 Q4，双卡舒适，多副本路由的主力。",
		},
		{
			ID: "qwen2.5-coder-32b", Name: "Qwen2.5-Coder-32B", Family: "Qwen2.5",
			ParamsB: 32.8, Layers: 64, HiddenDim: 5120, Heads: 40, KVHeads: 8, HeadDim: 128,
			ContextLen: 131072, Arch: "dense", DefaultQuant: "Q4_K_M",
			Quants:    []model.Quant{q("Q4_K_M"), q("Q5_K_M"), q("Q8_0")},
			Downloads: 1720000, License: "Apache-2.0",
			Description: "代码专用，适合给多人共享的团队代码助手。",
		},
		{
			ID: "llama3.3-70b", Name: "Llama-3.3-70B", Family: "Llama",
			ParamsB: 70.6, Layers: 80, HiddenDim: 8192, Heads: 64, KVHeads: 8, HeadDim: 128,
			ContextLen: 131072, Arch: "dense", DefaultQuant: "Q4_K_M",
			Quants:    []model.Quant{q("Q3_K_M"), q("Q4_K_M"), q("Q5_K_M"), q("Q8_0")},
			Downloads: 5120000, License: "Llama-3.3",
			Description: "Meta 开源旗舰，质量高但吃显存，Q4 约 52 GB。",
		},
		{
			ID: "llama3.1-8b", Name: "Llama-3.1-8B", Family: "Llama",
			ParamsB: 8.03, Layers: 32, HiddenDim: 4096, Heads: 32, KVHeads: 8, HeadDim: 128,
			ContextLen: 131072, Arch: "dense", DefaultQuant: "Q4_K_M",
			Quants:    []model.Quant{q("Q4_K_M"), q("Q5_K_M"), q("Q8_0")},
			Downloads: 9820000, License: "Llama-3.1",
			Description: "轻量通用，任何一张 12G 卡都能跑，适合做高并发副本池。",
		},
		{
			ID: "qwen3-30b-a3b", Name: "Qwen3-30B-A3B", Family: "Qwen3",
			ParamsB: 30.5, Layers: 48, HiddenDim: 2048, Heads: 32, KVHeads: 4, HeadDim: 128,
			ContextLen: 131072, Arch: "moe", Experts: 128, ActiveExp: 8, ActiveB: 3.3, DefaultQuant: "Q4_K_M",
			Quants:    []model.Quant{q("Q4_K_M"), q("Q5_K_M"), q("Q8_0")},
			Downloads: 2340000, License: "Apache-2.0",
			Description: "MoE 架构：总参数 30B 但每 token 只激活约 3B，是 SSD 流式卸载的最佳载体。",
		},
		{
			ID: "deepseek-v3", Name: "DeepSeek-V3", Family: "DeepSeek",
			ParamsB: 671, Layers: 61, HiddenDim: 7168, Heads: 128, KVHeads: 128, HeadDim: 128,
			ContextLen: 131072, Arch: "moe", Experts: 256, ActiveExp: 8, ActiveB: 37, DefaultQuant: "Q4_K_M",
			Quants:    []model.Quant{q("Q3_K_M"), q("Q4_K_M")},
			Downloads: 1240000, License: "MIT",
			Description: "671B MoE，37B 激活。单机装不下，必须走 SSD 流式或跨机。",
		},
		{
			ID: "mixtral-8x7b", Name: "Mixtral-8x7B", Family: "Mistral",
			ParamsB: 46.7, Layers: 32, HiddenDim: 4096, Heads: 32, KVHeads: 8, HeadDim: 128,
			ContextLen: 32768, Arch: "moe", Experts: 8, ActiveExp: 2, ActiveB: 12.9, DefaultQuant: "Q4_K_M",
			Quants:    []model.Quant{q("Q4_K_M"), q("Q5_K_M"), q("Q8_0")},
			Downloads: 3010000, License: "Apache-2.0",
			Description: "经典 MoE，12.9B 激活参数，中等显存也能跑。",
		},
		{
			ID: "phi4-14b", Name: "Phi-4-14B", Family: "Phi",
			ParamsB: 14.7, Layers: 40, HiddenDim: 5120, Heads: 40, KVHeads: 10, HeadDim: 128,
			ContextLen: 16384, Arch: "dense", DefaultQuant: "Q4_K_M",
			Quants:    []model.Quant{q("Q4_K_M"), q("Q5_K_M"), q("Q8_0")},
			Downloads: 640000, License: "MIT",
			Description: "小而强的推理模型，16G 显存即可。",
		},
		{
			ID: "gemma2-27b", Name: "Gemma-2-27B", Family: "Gemma",
			ParamsB: 27.2, Layers: 46, HiddenDim: 4608, Heads: 32, KVHeads: 16, HeadDim: 128,
			ContextLen: 8192, Arch: "dense", DefaultQuant: "Q4_K_M",
			Quants:    []model.Quant{q("Q4_K_M"), q("Q5_K_M"), q("Q8_0")},
			Downloads: 880000, License: "Gemma",
			Description: "Google 开源，单卡 24G 可跑。",
		},
		{
			ID: "embedding-bge-m3", Name: "BGE-M3", Family: "BGE",
			ParamsB: 0.57, Layers: 40, HiddenDim: 1024, Heads: 16, KVHeads: 16, HeadDim: 64,
			ContextLen: 8192, Arch: "dense", DefaultQuant: "FP16",
			Quants:    []model.Quant{q("FP16")},
			Downloads: 1420000, License: "MIT",
			Description: "多语言嵌入模型，RAG 检索用，几乎不占显存。",
		},
	}
	for i := range specs {
		if tag, ok := ollamaTags[specs[i].ID]; ok {
			specs[i].OllamaTag = tag
		}
	}
	return specs
}

func ByID(id string) (model.ModelSpec, bool) {
	for _, m := range Catalog() {
		if m.ID == id {
			return m, true
		}
	}
	return model.ModelSpec{}, false
}
