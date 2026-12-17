package api

// POST /api/translate — machine-translate a model card with the cluster's own
// deployed model.
//
// The model-detail page shows the Hugging Face card, which is nearly always
// English. No third-party translation service is involved: the card is split
// into paragraph-sized chunks and each chunk is sent through the same gateway
// a chat would use, so the deployed model does the translating. Chunks stream
// back as SSE events, so the UI renders paragraphs as they arrive instead of
// waiting for the whole card.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/seramys/lanhive/server/internal/engine"
	"github.com/seramys/lanhive/server/internal/model"
	"github.com/seramys/lanhive/server/internal/models"
)

// translateChunkSize keeps each request inside a deployed model's context.
// Cards are split on paragraph boundaries so headings and code fences survive
// chunking intact.
const translateChunkSize = 2600

// translatePrompt is the system instruction for the translator model.
const translatePrompt = `你是专业的技术文档翻译器。把用户发来的 Markdown 文本从英文翻译成简体中文。要求：
1. 保留 Markdown 格式（标题、列表、代码块、表格、链接、粗体）。
2. 代码块内容、专有名词（模型名、库名、文件名、命令）不翻译。
3. 链接 URL 不翻译，链接文字可以翻译。
4. 只输出译文，不要任何解释或前后缀。`

// splitForTranslate breaks the card into chunks at paragraph boundaries.
func splitForTranslate(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	if len(s) <= translateChunkSize {
		return []string{s}
	}
	var out []string
	for s != "" {
		cut := translateChunkSize
		if cut >= len(s) {
			out = append(out, s)
			break
		}
		// Prefer the last blank line inside the window: paragraphs are the
		// natural break, and a mid-sentence cut reads badly in translation.
		if i := strings.LastIndex(s[:cut], "\n\n"); i > translateChunkSize/3 {
			cut = i + 2
		}
		out = append(out, strings.TrimSpace(s[:cut]))
		s = strings.TrimSpace(s[cut:])
	}
	return out
}

// handleTranslate is POST /api/translate {repo}. It fetches the full README,
// splits it, translates chunk-by-chunk and streams each chunk as an SSE event.
func (s *Server) handleTranslate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Repo string `json:"repo"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Repo) == "" {
		writeErr(w, 400, fmt.Errorf("repo 必填"))
		return
	}
	ctx, cancel := contextWithTimeout(r, 8*time.Minute)
	defer cancel()

	text, err := modelsRepoReadme(ctx, body.Repo)
	if err != nil {
		writeErr(w, 502, err)
		return
	}
	if strings.TrimSpace(text) == "" {
		writeErr(w, 404, fmt.Errorf("这个仓库没有模型卡"))
		return
	}

	model := s.translateModelID()
	if model == "" {
		writeErr(w, 409, fmt.Errorf("没有已部署的模型：先在「模型目录」部署一个模型，再回来翻译"))
		return
	}

	flush := func(event, data string) {
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")

	chunks := splitForTranslate(text)
	for i, chunk := range chunks {
		select {
		case <-r.Context().Done():
			return
		default:
		}
		translated, err := s.translateChunk(ctx, model, chunk)
		if err != nil {
			flush("error", fmt.Sprintf(`{"error":%q,"chunk":%d}`, err.Error(), i))
			return
		}
		payload, _ := json.Marshal(map[string]any{"chunk": i, "total": len(chunks), "text": translated})
		flush("delta", string(payload))
	}
	flush("done", `{"ok":true}`)
}

// translateChunk translates one chunk through the gateway, non-streaming on
// our side (the hub streams internally; we only need the final text).
func (s *Server) translateChunk(ctx context.Context, model, chunk string) (string, error) {
	events, _, err := s.Hub.CompleteWithRoute(ctx, model, "translate", engine.ChatRequest{
		Model: model,
		Messages: []engine.ChatMessage{
			{Role: "system", Content: translatePrompt},
			{Role: "user", Content: chunk},
		},
		MaxTokens: 4096,
		Temp:      0.1,
	})
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for ev := range events {
		if ev.Err != nil {
			return "", ev.Err
		}
		b.WriteString(ev.Delta)
	}
	return strings.TrimSpace(b.String()), nil
}

// translateModelID picks the model to translate with: the first ready
// deployment, so the gateway routes it wherever there is capacity. Empty when
// nothing is deployed — the caller reports that as a 409.
func (s *Server) translateModelID() string {
	for _, d := range s.Store.Deployments() {
		if d.Status == model.DeployReady {
			return d.ModelID
		}
	}
	return ""
}

// modelsRepoReadme fetches the complete model card for translation.
func modelsRepoReadme(ctx context.Context, repo string) (string, error) {
	return models.RepoReadme(ctx, repo)
}
