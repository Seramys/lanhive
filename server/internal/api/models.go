package api

// Model file management: list, download from Hugging Face, delete, and check
// progress. The catalog is static metadata; this is the actual weights on disk.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/seramys/lanhive/server/internal/model"
	"github.com/seramys/lanhive/server/internal/models"
)

func decodeJSONBody(r *http.Request, v any) error { return json.NewDecoder(r.Body).Decode(v) }

func contextWithTimeout(r *http.Request, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), d)
}

func modelTrace(title string) model.Trace {
	return model.Trace{Kind: "model", Title: title, Status: "done"}
}

func (s *Server) handleModelFiles(w http.ResponseWriter, r *http.Request) {
	if s.Models == nil {
		writeJSON(w, 200, map[string]any{"files": []any{}, "enabled": false})
		return
	}
	files, err := s.Models.List()
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]any{
		"files": files, "dir": s.Models.Dir, "budgetGB": s.Models.BudgetGB, "enabled": true,
	})
}

func (s *Server) handleModelDownload(w http.ResponseWriter, r *http.Request) {
	if s.Models == nil {
		writeErr(w, 400, fmt.Errorf("模型管理未启用"))
		return
	}
	var body struct {
		URL  string `json:"url"`
		Name string `json:"name"`
		// Dir overrides the models directory for this download, so the user can
		// put large weights on another drive instead of the system disk.
		Dir string `json:"dir"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	if body.URL == "" {
		writeErr(w, 400, fmt.Errorf("url 必填"))
		return
	}
	target := s.Models
	if dir := strings.TrimSpace(body.Dir); dir != "" {
		// The directory is created if needed and must be absolute: a relative
		// path would land somewhere unpredictable relative to the process.
		if !filepath.IsAbs(dir) {
			writeErr(w, 400, fmt.Errorf("下载目录必须是绝对路径，例如 D:\\models"))
			return
		}
		target = models.New(dir, s.Models.BudgetGB)
	}
	if err := target.Download(body.URL, body.Name); err != nil {
		writeErr(w, 409, err)
		return
	}
	writeJSON(w, 202, map[string]any{"ok": true})
}

func (s *Server) handleModelProgress(w http.ResponseWriter, r *http.Request) {
	if s.Models == nil {
		writeErr(w, 400, fmt.Errorf("模型管理未启用"))
		return
	}
	name := r.URL.Query().Get("name")
	writeJSON(w, 200, s.Models.ProgressOf(name))
}

func (s *Server) handleModelDelete(w http.ResponseWriter, r *http.Request) {
	if s.Models == nil {
		writeErr(w, 400, fmt.Errorf("模型管理未启用"))
		return
	}
	name := r.PathValue("name")
	if name == "" {
		writeErr(w, 400, fmt.Errorf("缺少文件名"))
		return
	}
	if err := s.Models.Delete(name); err != nil {
		writeErr(w, 400, err)
		return
	}
	s.Store.AddTrace(modelTrace("模型文件已删除 · " + name))
	writeJSON(w, 200, map[string]any{"ok": true})
}

// handleModelSearch serves both halves of the browser: ?q= searches the Hub
// for repositories, ?repo= lists the GGUF files inside one. The UI calls the
// first while the user types and the second when a result is opened.
func (s *Server) handleModelSearch(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := contextWithTimeout(r, 25*time.Second)
	defer cancel()

	if repo := r.URL.Query().Get("repo"); repo != "" {
		// readme=1 returns the full model card, which the detail view fetches
		// when the user asks for more than the truncated preview.
		if r.URL.Query().Get("readme") == "1" {
			text, err := models.RepoReadme(ctx, repo)
			if err != nil {
				writeErr(w, 502, err)
				return
			}
			writeJSON(w, 200, map[string]any{"readme": text})
			return
		}
		// detail=1 returns the full repository card (metadata, README, files),
		// which is what the UI shows when a search result is opened.
		if r.URL.Query().Get("detail") == "1" {
			d, err := models.RepoDetail(ctx, repo)
			if err != nil {
				writeErr(w, 502, err)
				return
			}
			writeJSON(w, 200, d)
			return
		}
		out, err := models.SearchHuggingFace(ctx, repo)
		if err != nil {
			writeErr(w, 502, err)
			return
		}
		writeJSON(w, 200, map[string]any{"files": out})
		return
	}

	q := r.URL.Query().Get("q")
	if q == "" {
		writeErr(w, 400, fmt.Errorf("q 或 repo 必填"))
		return
	}
	limit := 20
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			limit = n
		}
	}
	out, err := models.SearchHuggingFaceRepos(ctx, q, limit)
	if err != nil {
		writeErr(w, 502, err)
		return
	}
	writeJSON(w, 200, map[string]any{"repos": out})
}

// handleTrendingModels lists the most downloaded GGUF repositories, so the
// model directory shows what is actually popular on the Hub today instead of a
// hard-coded list that goes stale.
func (s *Server) handleTrendingModels(w http.ResponseWriter, r *http.Request) {
	limit := 24
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			limit = n
		}
	}
	ctx, cancel := contextWithTimeout(r, 25*time.Second)
	defer cancel()
	repos, err := models.TrendingGGUF(ctx, limit)
	if err != nil {
		// An offline machine still gets the curated catalog, so the page is
		// useful without the internet rather than empty.
		writeJSON(w, 200, map[string]any{
			"repos": []any{}, "offline": true, "error": err.Error(),
		})
		return
	}
	writeJSON(w, 200, map[string]any{"repos": repos, "offline": false})
}
