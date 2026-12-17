// Package models manages GGUF files on disk: discovery, on-demand download,
// and LRU eviction against a disk budget. Before this, the catalog was a static
// table and a model had to be placed in the models directory by hand.
package models

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/seramys/lanhive/server/internal/netx"
)

// File is one GGUF on disk.
type File struct {
	Name     string    `json:"name"`
	Path     string    `json:"path"`
	SizeGB   float64   `json:"sizeGb"`
	ModelID  string    `json:"modelId,omitempty"`
	Quant    string    `json:"quant,omitempty"`
	LastUsed time.Time `json:"lastUsed"`
}

// Manager owns a models directory.
type Manager struct {
	Dir string
	// BudgetGB caps the total size of downloaded files; 0 means no cap.
	BudgetGB float64

	mu       sync.Mutex
	usage    map[string]time.Time // path -> last used
	inflight map[string]*download
}

type download struct {
	received int64
	total    int64
	err      string
	done     bool
}

func New(dir string, budgetGB float64) *Manager {
	return &Manager{Dir: dir, BudgetGB: budgetGB, usage: map[string]time.Time{}, inflight: map[string]*download{}}
}

// List returns the GGUF files in the directory, newest use first.
func (m *Manager) List() ([]File, error) {
	entries, err := os.ReadDir(m.Dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []File{}, nil
		}
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]File, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".gguf") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		f := File{
			Name:     e.Name(),
			Path:     filepath.Join(m.Dir, e.Name()),
			SizeGB:   float64(info.Size()) / (1 << 30),
			LastUsed: m.usage[fkey(e.Name())],
		}
		if f.LastUsed.IsZero() {
			f.LastUsed = info.ModTime()
		}
		f.ModelID, f.Quant = parseName(e.Name())
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LastUsed.After(out[j].LastUsed) })
	return out, nil
}

func fkey(name string) string { return strings.ToLower(name) }

// Touch records that a file was used, for LRU eviction.
func (m *Manager) Touch(name string) {
	m.mu.Lock()
	m.usage[fkey(name)] = time.Now()
	m.mu.Unlock()
}

// parseName splits "qwen2.5-32b-Q4_K_M.gguf" into model id and quant.
func parseName(name string) (modelID, quant string) {
	base := strings.TrimSuffix(name, filepath.Ext(name))
	for _, q := range []string{"Q3_K_M", "Q4_K_M", "Q5_K_M", "Q6_K", "Q8_0", "FP16"} {
		if i := strings.Index(strings.ToUpper(base), q); i > 0 {
			id := strings.TrimRight(base[:i], "-_.")
			return id, q
		}
	}
	return base, ""
}

// Progress is the state of one download.
type Progress struct {
	Running  bool    `json:"running"`
	Done     bool    `json:"done"`
	Error    string  `json:"error,omitempty"`
	Received int64   `json:"received"`
	Total    int64   `json:"total"`
	Percent  float64 `json:"percent"`
}

// Download fetches url into the models directory, enforcing the disk budget.
// It returns immediately; callers poll Progress.
func (m *Manager) Download(url, name string) error {
	if name == "" {
		name = filepath.Base(strings.ReplaceAll(url, "\\", "/"))
	}
	name = filepath.Base(name)
	if !strings.HasSuffix(strings.ToLower(name), ".gguf") {
		return fmt.Errorf("只支持 .gguf 文件")
	}
	m.mu.Lock()
	if d, ok := m.inflight[name]; ok && !d.done {
		m.mu.Unlock()
		return fmt.Errorf("该文件正在下载")
	}
	m.inflight[name] = &download{}
	m.mu.Unlock()

	go func() {
		err := m.fetch(context.Background(), url, name)
		m.mu.Lock()
		d := m.inflight[name]
		d.done = true
		if err != nil {
			d.err = err.Error()
		}
		m.mu.Unlock()
	}()
	return nil
}

func (m *Manager) fetch(ctx context.Context, url, name string) error {
	if err := os.MkdirAll(m.Dir, 0o755); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "lanhive-model-downloader")
	// A Hugging Face mirror may redirect to a CDN; follow it, and resume a
	// partial file if one is already on disk.
	if _, err := os.Stat(filepath.Join(m.Dir, name+".part")); err == nil {
		if size := partSize(m.Dir, name); size > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", size))
		}
	}
	resp, err := netx.Client(0).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	resume := resp.StatusCode == http.StatusPartialContent
	if resp.StatusCode != 200 && !resume {
		return fmt.Errorf("下载失败 HTTP %d", resp.StatusCode)
	}
	m.mu.Lock()
	d := m.inflight[name]
	if resume {
		d.total = resp.ContentLength + partSize(m.Dir, name)
	} else {
		d.total = resp.ContentLength
	}
	m.mu.Unlock()

	// Evict before writing so a download that would exceed the budget frees
	// the space it needs first.
	if m.BudgetGB > 0 && resp.ContentLength > 0 {
		if err := m.evictFor(float64(resp.ContentLength) / (1 << 30)); err != nil {
			return err
		}
	}

	tmp := filepath.Join(m.Dir, name+".part")
	var f *os.File
	if resume {
		f, err = os.OpenFile(tmp, os.O_WRONLY|os.O_APPEND, 0o644)
	} else {
		f, err = os.Create(tmp)
	}
	if err != nil {
		return err
	}
	buf := make([]byte, 1<<20)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				f.Close()
				os.Remove(tmp)
				return werr
			}
			m.mu.Lock()
			d.received += int64(n)
			m.mu.Unlock()
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			os.Remove(tmp)
			return rerr
		}
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if d.total > 0 {
		if st, err := os.Stat(tmp); err == nil && st.Size() != d.total {
			os.Remove(tmp)
			return fmt.Errorf("文件不完整（%d/%d 字节）", st.Size(), d.total)
		}
	}
	if err := os.Rename(tmp, filepath.Join(m.Dir, name)); err != nil {
		os.Remove(tmp)
		return err
	}
	m.Touch(name)
	return nil
}

// partSize returns the bytes already written for a partial download.
func partSize(dir, name string) int64 {
	if st, err := os.Stat(filepath.Join(dir, name+".part")); err == nil {
		return st.Size()
	}
	return 0
}

// evictFor removes least-recently-used files until needGB is free, then checks
// the budget. It never removes a file that is currently in use (in flight).
func (m *Manager) evictFor(needGB float64) error {
	files, err := m.List()
	if err != nil {
		return err
	}
	var total float64
	for _, f := range files {
		total += f.SizeGB
	}
	if m.BudgetGB > 0 && total+needGB <= m.BudgetGB {
		return nil
	}
	// Oldest use goes first. The list is sorted ascending by LastUsed, so the
	// loop walks forward; walking backwards (as an earlier version did)
	// removed the newest files, which is the opposite of LRU.
	sort.Slice(files, func(i, j int) bool { return files[i].LastUsed.Before(files[j].LastUsed) })
	for i := 0; i < len(files); i++ {
		if m.BudgetGB > 0 && total+needGB <= m.BudgetGB {
			return nil
		}
		if err := os.Remove(files[i].Path); err == nil {
			total -= files[i].SizeGB
			m.mu.Lock()
			delete(m.usage, fkey(files[i].Name))
			m.mu.Unlock()
		}
	}
	if m.BudgetGB > 0 && total+needGB > m.BudgetGB {
		return fmt.Errorf("磁盘预算不足：已用 %.1f GB，需要 %.1f GB，上限 %.1f GB", total, needGB, m.BudgetGB)
	}
	return nil
}

// Delete removes a model file by name. The name is reduced to its base so a
// caller cannot delete anything outside the models directory.
func (m *Manager) Delete(name string) error {
	base := filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	if !strings.HasSuffix(strings.ToLower(base), ".gguf") {
		return fmt.Errorf("只能删除 .gguf 文件")
	}
	path := filepath.Join(m.Dir, base)
	if err := os.Remove(path); err != nil {
		return err
	}
	m.mu.Lock()
	delete(m.usage, fkey(base))
	m.mu.Unlock()
	return nil
}

// ProgressOf returns the state of a download by file name.
func (m *Manager) ProgressOf(name string) Progress {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.inflight[name]
	if !ok {
		return Progress{}
	}
	p := Progress{Running: !d.done, Done: d.done, Error: d.err, Received: d.received, Total: d.total}
	if d.total > 0 {
		p.Percent = float64(d.received) / float64(d.total) * 100
	}
	return p
}

// ---------------------------------------------------------------------------
// Hugging Face search
// ---------------------------------------------------------------------------

// HFCandidate is a GGUF file a user can download from the Hub.
type HFCandidate struct {
	Repo  string `json:"repo"`
	File  string `json:"file"`
	Size  int64  `json:"size"`
	URL   string `json:"url"`
	Quant string `json:"quant,omitempty"`
}

// HFRepo is a search hit: a Hugging Face repository that publishes GGUF files.
type HFRepo struct {
	ID        string `json:"id"`   // "bartowski/DeepSeek-V3-GGUF"
	Name      string `json:"name"` // short name for display
	Downloads int    `json:"downloads"`
	Likes     int    `json:"likes"`
	Updated   string `json:"updated,omitempty"`
}

// SearchHuggingFaceRepos searches the Hub for repositories the way the site's
// own search box does. A query may be a bare term ("deepseek"), an author
// ("bartowski/"), or a model name with a size ("qwen2.5 7b"). "gguf" is added
// to the query so only repositories a node can actually download appear.
//
// The previous version required an exact "owner/name" and only listed that one
// repository's files, which made the panel useless for discovery.
func SearchHuggingFaceRepos(ctx context.Context, query string, limit int) ([]HFRepo, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("请输入模型名，例如 deepseek、qwen2.5、llama3")
	}
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	q := query
	if !strings.Contains(strings.ToLower(q), "gguf") {
		q += " gguf"
	}
	params := url.Values{}
	params.Set("search", q)
	params.Set("limit", strconv.Itoa(limit))
	params.Set("sort", "downloads")
	params.Set("direction", "-1")
	endpoint := "https://huggingface.co/api/models?" + params.Encode()

	req, err := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "lanhive-model-browser")
	resp, err := netx.Client(20 * time.Second).Do(req)
	if err != nil {
		return nil, fmt.Errorf("连不上 Hugging Face：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("Hugging Face 返回 HTTP %d", resp.StatusCode)
	}
	var list []struct {
		ID        string `json:"id"`
		Downloads int    `json:"downloads"`
		Likes     int    `json:"likes"`
		Updated   string `json:"lastModified"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&list); err != nil {
		return nil, err
	}
	out := make([]HFRepo, 0, len(list))
	for _, m := range list {
		if m.ID == "" {
			continue
		}
		name := m.ID
		if i := strings.LastIndex(m.ID, "/"); i >= 0 {
			name = m.ID[i+1:]
		}
		out = append(out, HFRepo{ID: m.ID, Name: name, Downloads: m.Downloads, Likes: m.Likes, Updated: m.Updated})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("没有找到包含 GGUF 的仓库：%s", query)
	}
	return out, nil
}

// HFDetail is what the Hub reports about one repository, shaped for the UI.
type HFDetail struct {
	ID               string   `json:"id"`
	Author           string   `json:"author"`
	Downloads        int      `json:"downloads"`
	DownloadsAllTime int64    `json:"downloadsAllTime,omitempty"`
	Likes            int      `json:"likes"`
	PipelineTag      string   `json:"pipelineTag,omitempty"`
	License          string   `json:"license,omitempty"`
	Languages        []string `json:"languages,omitempty"`
	BaseModel        string   `json:"baseModel,omitempty"`
	Created          string   `json:"created,omitempty"`
	Updated          string   `json:"updated,omitempty"`
	Gated            bool     `json:"gated"`
	// GGUF metadata the Hub computes from the repo: total size of all weights,
	// the architecture and the trained context length. Empty for non-GGUF.
	GGUTotalGB  float64 `json:"ggufTotalGB,omitempty"`
	GGUFArch    string  `json:"ggufArch,omitempty"`
	GGUFContext int     `json:"ggufContext,omitempty"`
	// Readme is the repository's card, trimmed to a readable length.
	Readme string `json:"readme,omitempty"`
	// ReadmeTruncated is true when Readme is a prefix; the panel then offers
	// a "read more" action that fetches the full text.
	ReadmeTruncated bool `json:"readmeTruncated,omitempty"`
	// Files is the GGUF listing with real sizes.
	Files []HFCandidate `json:"files"`
}

// RepoDetail fetches a repository's metadata, its README and its GGUF files.
// It is what makes the browser useful: a search result alone does not say what
// the model is for, its licence, or how big each quantisation is.
func RepoDetail(ctx context.Context, repo string) (HFDetail, error) {
	repo = strings.TrimSpace(repo)
	if !strings.Contains(repo, "/") {
		return HFDetail{}, errors.New("仓库名必须是 owner/name")
	}
	out := HFDetail{ID: repo, Files: []HFCandidate{}}

	// 1. Metadata.
	req, err := http.NewRequestWithContext(ctx, "GET", "https://huggingface.co/api/models/"+repo, nil)
	if err != nil {
		return out, err
	}
	req.Header.Set("User-Agent", "lanhive-model-browser")
	resp, err := netx.Client(20 * time.Second).Do(req)
	if err != nil {
		return out, fmt.Errorf("连不上 Hugging Face：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return out, fmt.Errorf("Hugging Face 返回 HTTP %d", resp.StatusCode)
	}
	var meta struct {
		Author           string   `json:"author"`
		Downloads        int      `json:"downloads"`
		DownloadsAllTime int64    `json:"downloadsAllTime"`
		Likes            int      `json:"likes"`
		PipelineTag      string   `json:"pipeline_tag"`
		Created          string   `json:"createdAt"`
		Updated          string   `json:"lastModified"`
		Gated            any      `json:"gated"`
		Tags             []string `json:"tags"`
		GGUF             struct {
			Total         int64  `json:"total"`
			Architecture  string `json:"architecture"`
			ContextLength int    `json:"context_length"`
		} `json:"gguf"`
		CardData struct {
			License   string   `json:"license"`
			Languages []string `json:"language"`
			BaseModel any      `json:"base_model"`
		} `json:"cardData"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&meta); err != nil {
		return out, err
	}
	out.Author = meta.Author
	out.Downloads = meta.Downloads
	out.DownloadsAllTime = meta.DownloadsAllTime
	out.Likes = meta.Likes
	out.PipelineTag = meta.PipelineTag
	if meta.GGUF.Total > 0 {
		out.GGUTotalGB = float64(meta.GGUF.Total) / 1e9
		out.GGUFArch = meta.GGUF.Architecture
		out.GGUFContext = meta.GGUF.ContextLength
	}
	out.Created = meta.Created
	out.Updated = meta.Updated
	out.Gated = meta.Gated != nil && meta.Gated != false
	out.License = meta.CardData.License
	out.Languages = meta.CardData.Languages
	switch bm := meta.CardData.BaseModel.(type) {
	case string:
		out.BaseModel = bm
	case []any:
		if len(bm) > 0 {
			if s, ok := bm[0].(string); ok {
				out.BaseModel = s
			}
		}
	}
	// Licence and language also appear as tags when cardData omits them.
	for _, t := range meta.Tags {
		if out.License == "" && strings.HasPrefix(t, "license:") {
			out.License = strings.TrimPrefix(t, "license:")
		}
		if out.BaseModel == "" && strings.HasPrefix(t, "base_model:") && !strings.Contains(t, "quantized") {
			out.BaseModel = strings.TrimPrefix(t, "base_model:")
		}
	}

	// 2. README, trimmed. It is the model card the Hub shows at the top of the
	// page, and the only place the model's purpose is described in prose.
	if raw, err := fetchReadme(ctx, repo); err == nil {
		full := cleanReadme(raw)
		out.Readme = trimReadme(full)
		out.ReadmeTruncated = len(full) > len(out.Readme)
	}

	// 3. Files with sizes. The tree API is used rather than the siblings list
	// because it reports size per file.
	if files, err := SearchHuggingFace(ctx, repo); err == nil {
		out.Files = files
	}
	return out, nil
}

// fetchReadme downloads and trims the repository README.
func fetchReadme(ctx context.Context, repo string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", "https://huggingface.co/"+repo+"/raw/main/README.md", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "lanhive-model-browser")
	resp, err := netx.Client(20 * time.Second).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return "", err
	}
	return cleanReadme(string(b)), nil
}

// trimReadme drops the YAML front matter and stops at a reasonable length, so
// a huge model card does not bloat the response or the panel.
// cleanReadme strips the YAML front matter and normalises whitespace. It is
// the full text; trimReadme shortens it for the detail response.
func cleanReadme(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "---") {
		if end := strings.Index(s[3:], "\n---"); end >= 0 {
			s = strings.TrimSpace(s[3+end+4:])
		}
	}
	// Some model cards are mostly HTML (badge rows, <div style=...>). Rendered
	// as plain text that is unreadable, so tags are stripped and runs of blank
	// lines collapsed; the result reads as prose in the panel.
	s = stripHTML(s)
	return collapseBlankLines(s)
}

// trimReadme shortens a cleaned card for the initial detail response.
func trimReadme(s string) string {
	// Model cards can run to tens of thousands of characters. Trimming keeps
	// the response small, but the panel offers the full text on demand rather
	// than leaving the reader with a cut-off sentence.
	const max = 6000
	if len(s) > max {
		cut := s[:max]
		// Back up to the start of the last rune, so a multi-byte character is
		// never split. Checking only for continuation bytes was not enough: it
		// could leave a lead byte with its tail removed, which is still invalid.
		for len(cut) > 0 && !utf8.RuneStart(cut[len(cut)-1]) {
			cut = cut[:len(cut)-1]
		}
		if len(cut) > 0 {
			_, size := utf8.DecodeLastRuneInString(cut)
			cut = cut[:len(cut)-size]
		}
		s = cut + "\n\n…"
	}
	return s
}

// stripHTML removes tags and decodes the handful of entities that appear in
// model cards. It is deliberately simple: this is display text, not a parser.
func stripHTML(s string) string {
	var b strings.Builder
	depth := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '<':
			// Drop the tag itself.
			j := strings.IndexByte(s[i:], '>')
			if j < 0 {
				b.WriteString(s[i:])
				i = len(s)
				continue
			}
			tag := strings.ToLower(s[i : i+j])
			if strings.HasPrefix(tag, "<br") || strings.HasPrefix(tag, "<p") || strings.HasPrefix(tag, "</p") ||
				strings.HasPrefix(tag, "</div") || strings.HasPrefix(tag, "<h") || strings.HasPrefix(tag, "</h") {
				b.WriteByte('\n')
			}
			i += j
			_ = depth
		case c == '&':
			// Decode the few entities that matter for readability.
			rest := s[i:]
			switch {
			case strings.HasPrefix(rest, "&amp;"):
				b.WriteByte('&')
				i += 4
			case strings.HasPrefix(rest, "&lt;"):
				b.WriteByte('<')
				i += 3
			case strings.HasPrefix(rest, "&gt;"):
				b.WriteByte('>')
				i += 3
			case strings.HasPrefix(rest, "&quot;"):
				b.WriteByte('"')
				i += 5
			case strings.HasPrefix(rest, "&#39;"):
				b.WriteByte('\'')
				i += 4
			case strings.HasPrefix(rest, "&nbsp;"):
				b.WriteByte(' ')
				i += 5
			default:
				b.WriteByte(c)
			}
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// collapseBlankLines trims trailing spaces and folds 3+ newlines into 2.
func collapseBlankLines(s string) string {
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	blank := 0
	for _, l := range lines {
		l = strings.TrimRight(l, " \t\r")
		if strings.TrimSpace(l) == "" {
			blank++
			if blank > 1 {
				continue
			}
		} else {
			blank = 0
		}
		out = append(out, l)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// SearchHuggingFace lists the GGUF files in one repository. A bare search term
// is accepted too: the best matching repository is used, so the panel works
// with either "bartowski/Qwen2.5-7B-GGUF" or "qwen2.5 7b".
func SearchHuggingFace(ctx context.Context, repo string) ([]HFCandidate, error) {
	repo = strings.TrimSpace(repo)
	if repo == "" {
		return nil, errors.New("请输入仓库名或模型名")
	}
	if !strings.Contains(repo, "/") {
		repos, err := SearchHuggingFaceRepos(ctx, repo, 1)
		if err != nil {
			return nil, err
		}
		if len(repos) == 0 {
			return nil, fmt.Errorf("没有找到包含 GGUF 的仓库：%s", repo)
		}
		repo = repos[0].ID
	}
	url := "https://huggingface.co/api/models/" + repo + "/tree/main"
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "lanhive-model-browser")
	resp, err := netx.Client(20 * time.Second).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("Hugging Face 返回 HTTP %d", resp.StatusCode)
	}
	var entries []treeEntry
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&entries); err != nil {
		return nil, err
	}
	out := collectGGUF(repo, entries)
	// Many GGUF repositories keep the real weights in a quantisation
	// subdirectory ("UD-Q4_K_XL/...") and leave only vision projectors
	// (mmproj-*) at the root. Walking one level into directories is what makes
	// those repositories usable instead of showing three 0.9 GB projectors and
	// nothing to run.
	if len(out) == 0 || onlyProjectors(out) {
		for _, e := range entries {
			if e.Type != "directory" {
				continue
			}
			sub, err := listTree(ctx, repo, e.Path)
			if err != nil {
				continue
			}
			out = append(out, collectGGUF(repo, sub)...)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Size < out[j].Size })
	return out, nil
}

// treeEntry is one entry of the Hub's tree listing.
type treeEntry struct {
	Type string `json:"type"`
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// collectGGUF turns tree entries into candidates, skipping vision projectors
// and calibration files, which are not runnable models.
func collectGGUF(repo string, entries []treeEntry) []HFCandidate {
	var out []HFCandidate
	for _, e := range entries {
		if e.Type != "file" || !strings.HasSuffix(strings.ToLower(e.Path), ".gguf") {
			continue
		}
		base := strings.ToLower(filepath.Base(e.Path))
		if strings.HasPrefix(base, "mmproj") || strings.Contains(base, "imatrix") {
			continue
		}
		// Split repos keep the weights in per-quant subdirectories and next to
		// auxiliary files (MTP/, dflash-*.gguf) whose names also carry a quant
		// tag. The subdirectory is the truth: a file inside Q8_0/ IS the Q8_0
		// weights, while dflash-Q4_K_M.gguf is a 0.2 GB attachment that must
		// not surface as the quant's main download.
		dir := strings.ToUpper(filepath.Base(filepath.Dir(e.Path)))
		file := filepath.Base(e.Path)
		var quant string
		if isQuantName(dir) && dir != "." {
			// Split repos: the subdirectory is the truth — a file inside Q8_0/
			// IS the Q8_0 weights. The shard prefix must match; UD-IQ1_S/
			// dflash-Q8_0.gguf would otherwise present a 0.4 GB file as Q8_0.
			if !strings.Contains(strings.ToUpper(file), dir) {
				continue
			}
			quant = dir
		} else if dir == "." {
			// Flat repos: the weights sit in the repository root and the
			// filename carries the quant.
			_, q := parseName(file)
			if !isQuantName(strings.ToUpper(q)) {
				continue
			}
			quant = strings.ToUpper(q)
		} else {
			// A named non-quant directory (MTP/, dflash/, engram/) holds draft
			// and auxiliary models, never the runnable weights. Even though
			// their file names carry a quant tag, they are 0.2-2 GB stubs that
			// must not surface next to the real downloads.
			continue
		}
		out = append(out, HFCandidate{
			Repo:  repo,
			File:  file,
			Size:  e.Size,
			URL:   "https://huggingface.co/" + repo + "/resolve/main/" + e.Path,
			Quant: quant,
		})
	}
	return out
}

// isQuantName reports whether s looks like a GGUF quantisation tag (Q4_K_M,
// UD-IQ2_XXS, Q8_0, BF16, F16, MXFP4). Empty is never a quant.
func isQuantName(s string) bool {
	if s == "" {
		return false
	}
	for _, prefix := range []string{"Q", "IQ", "UD-Q", "UD-IQ", "BF16", "F16", "F32", "FP16", "FP8", "MXFP4", "TQ"} {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

// onlyProjectors reports whether every candidate is a vision projector, which
// means the real weights live in a subdirectory.
func onlyProjectors(cs []HFCandidate) bool {
	if len(cs) == 0 {
		return true
	}
	for _, c := range cs {
		if !strings.HasPrefix(strings.ToLower(c.File), "mmproj") {
			return false
		}
	}
	return true
}

// listTree fetches one directory of a repository.
func listTree(ctx context.Context, repo, dir string) ([]treeEntry, error) {
	u := "https://huggingface.co/api/models/" + repo + "/tree/main/" + dir
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "lanhive-model-browser")
	resp, err := netx.Client(20 * time.Second).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var out []treeEntry
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// VerifyFile checks a downloaded file against an expected SHA-256.
func VerifyFile(path, want string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	got := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(got, want) {
		return fmt.Errorf("SHA-256 不匹配")
	}
	return nil
}

// HFModelCard is a catalog entry built from a Hugging Face repository: what the
// model directory shows for a popular model, with enough architecture detail
// for the planner when it is known.
type HFModelCard struct {
	ID          string   `json:"id"` // repo id
	Name        string   `json:"name"`
	Author      string   `json:"author"`
	Downloads   int      `json:"downloads"`
	Likes       int      `json:"likes"`
	PipelineTag string   `json:"pipelineTag,omitempty"`
	License     string   `json:"license,omitempty"`
	Updated     string   `json:"updated,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	// GGUFFiles lists the quantisations available, with sizes when the tree
	// API reports them.
	GGUFFiles []HFCandidate `json:"ggufFiles"`
	// TotalGB is the sum of the smallest GGUF, a rough "how big is this".
	SmallestGB float64 `json:"smallestGB"`
}

// TrendingGGUF returns the most downloaded GGUF repositories, which is what
// "popular local models" means in practice: the Hub's own download ranking.
// The static catalog is a fallback for an offline machine, not the source.
func TrendingGGUF(ctx context.Context, limit int) ([]HFRepo, error) {
	if limit <= 0 || limit > 50 {
		limit = 24
	}
	params := url.Values{}
	params.Set("filter", "gguf")
	params.Set("sort", "downloads")
	params.Set("direction", "-1")
	params.Set("limit", strconv.Itoa(limit))
	endpoint := "https://huggingface.co/api/models?" + params.Encode()

	req, err := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "lanhive-model-browser")
	resp, err := netx.Client(20 * time.Second).Do(req)
	if err != nil {
		return nil, fmt.Errorf("连不上 Hugging Face：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("Hugging Face 返回 HTTP %d", resp.StatusCode)
	}
	var list []struct {
		ID          string   `json:"id"`
		Author      string   `json:"author"`
		Downloads   int      `json:"downloads"`
		Likes       int      `json:"likes"`
		PipelineTag string   `json:"pipeline_tag"`
		Updated     string   `json:"lastModified"`
		Tags        []string `json:"tags"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&list); err != nil {
		return nil, err
	}
	out := make([]HFRepo, 0, len(list))
	for _, m := range list {
		if m.ID == "" {
			continue
		}
		name := m.ID
		if i := strings.LastIndex(m.ID, "/"); i >= 0 {
			name = m.ID[i+1:]
		}
		out = append(out, HFRepo{ID: m.ID, Name: name, Downloads: m.Downloads, Likes: m.Likes, Updated: m.Updated})
	}
	return out, nil
}

// RepoReadme returns the full, cleaned model card without truncation. The
// detail response carries only the first few thousand characters; this is what
// the "read more" action fetches.
func RepoReadme(ctx context.Context, repo string) (string, error) {
	repo = strings.TrimSpace(repo)
	if !strings.Contains(repo, "/") {
		return "", errors.New("仓库名必须是 owner/name")
	}
	raw, err := fetchReadme(ctx, repo)
	if err != nil {
		return "", err
	}
	return cleanReadme(raw), nil
}
