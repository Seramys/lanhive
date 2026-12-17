package models

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestListAndParseName(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"qwen2.5-32b-Q4_K_M.gguf", "llama3.1-8b-Q8_0.gguf", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m := New(dir, 0)
	files, err := m.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("expected 2 gguf files, got %d", len(files))
	}
	ids := map[string]string{}
	for _, f := range files {
		ids[f.Name] = f.Quant
	}
	if ids["qwen2.5-32b-Q4_K_M.gguf"] != "Q4_K_M" {
		t.Fatalf("wrong quant parsed: %+v", ids)
	}
	if ids["llama3.1-8b-Q8_0.gguf"] != "Q8_0" {
		t.Fatalf("wrong quant parsed: %+v", ids)
	}
}

func TestDeleteRejectsTraversal(t *testing.T) {
	dir := t.TempDir()
	m := New(dir, 0)
	if err := m.Delete("../outside.gguf"); err == nil {
		t.Fatal("deleting outside the models directory must be refused or fail")
	}
}

func TestEvictForRespectsBudget(t *testing.T) {
	dir := t.TempDir()
	// 3 files of 1 MB each.
	for i, name := range []string{"a-Q4_K_M.gguf", "b-Q4_K_M.gguf", "c-Q4_K_M.gguf"} {
		data := make([]byte, 1<<20)
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
		_ = i
	}
	m := New(dir, 2.0/1024) // 2 MB budget
	// Touch the newest file so it is kept; the others are older.
	m.Touch("c-Q4_K_M.gguf")
	// Ask for 2 MB: one existing file must go.
	if err := m.evictFor(2.0 / 1024); err != nil {
		t.Fatalf("eviction should succeed within budget: %v", err)
	}
	files, _ := m.List()
	var total float64
	for _, f := range files {
		total += f.SizeGB
	}
	if total > 2.0/1024 {
		t.Fatalf("eviction left %.3f GB, budget is %.3f GB", total, 2.0/1024)
	}
}

func TestParseNameWithoutQuant(t *testing.T) {
	id, q := parseName("custom-model.gguf")
	if id != "custom-model" || q != "" {
		t.Fatalf("unexpected parse: %q %q", id, q)
	}
}

// LRU eviction must remove the least-recently-used file, not the newest. An
// earlier version walked the sorted list backwards and evicted the file that
// had just been touched.
func TestEvictRemovesOldestFirst(t *testing.T) {
	dir := t.TempDir()
	oldName := "old-Q4_K_M.gguf"
	newName := "new-Q4_K_M.gguf"
	for _, name := range []string{oldName, newName} {
		if err := os.WriteFile(filepath.Join(dir, name), make([]byte, 1<<20), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// 2 MB on disk, 2 MB budget, and a 1 MB download: exactly one file must
	// go, and it must be the older one.
	m := New(dir, 2.0/1024)
	m.Touch(oldName)
	time.Sleep(20 * time.Millisecond)
	m.Touch(newName)
	if err := m.evictFor(1.0 / 1024); err != nil {
		t.Fatalf("eviction should succeed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, newName)); err != nil {
		t.Fatal("the most recently used file was evicted; LRU order is inverted")
	}
	if _, err := os.Stat(filepath.Join(dir, oldName)); err == nil {
		t.Fatal("the least recently used file should have been evicted")
	}
}

// A download must land as a complete file, with the .part removed, and be
// visible in List with its quant parsed. This exercises the whole fetch path
// against a local server, so the completion logic is proven without a
// multi-hundred-megabyte external download.
func TestDownloadCompletes(t *testing.T) {
	payload := make([]byte, 512*1024)
	for i := range payload {
		payload[i] = byte(i)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	dir := t.TempDir()
	m := New(dir, 0)
	if err := m.Download(srv.URL+"/tiny-model-Q4_K_M.gguf", ""); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		p := m.ProgressOf("tiny-model-Q4_K_M.gguf")
		if p.Done {
			if p.Error != "" {
				t.Fatalf("download reported an error: %s", p.Error)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("download did not finish in time")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, err := os.Stat(filepath.Join(dir, "tiny-model-Q4_K_M.gguf.part")); err == nil {
		t.Fatal("the .part file should be gone after a completed download")
	}
	got, err := os.ReadFile(filepath.Join(dir, "tiny-model-Q4_K_M.gguf"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(payload) {
		t.Fatalf("downloaded %d bytes, want %d", len(got), len(payload))
	}
	files, _ := m.List()
	if len(files) != 1 || files[0].Quant != "Q4_K_M" {
		t.Fatalf("downloaded file should be listed with its quant: %+v", files)
	}
}

// A download interrupted after a partial file exists must resume from that
// offset instead of restarting, so a dropped connection does not throw away
// gigabytes already fetched.
func TestDownloadResumesFromPart(t *testing.T) {
	payload := make([]byte, 256*1024)
	for i := range payload {
		payload[i] = byte(i % 251)
	}
	var sawRange string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawRange = r.Header.Get("Range")
		if sawRange != "" {
			// Serve the remainder with 206 so the client knows it resumed.
			var start int
			_, _ = fmt.Sscanf(sawRange, "bytes=%d-", &start)
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(payload)-1, len(payload)))
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)-start))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(payload[start:])
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	dir := t.TempDir()
	// Pre-create a 100 KB partial file.
	part := filepath.Join(dir, "resume-Q4_K_M.gguf.part")
	if err := os.WriteFile(part, payload[:100*1024], 0o644); err != nil {
		t.Fatal(err)
	}
	m := New(dir, 0)
	if err := m.Download(srv.URL+"/resume-Q4_K_M.gguf", "resume-Q4_K_M.gguf"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for !m.ProgressOf("resume-Q4_K_M.gguf").Done {
		if time.Now().After(deadline) {
			t.Fatal("resume did not finish")
		}
		time.Sleep(30 * time.Millisecond)
	}
	if sawRange != "bytes=102400-" {
		t.Fatalf("expected a Range request from the partial offset, got %q", sawRange)
	}
	got, err := os.ReadFile(filepath.Join(dir, "resume-Q4_K_M.gguf"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(payload) {
		t.Fatalf("resumed file is %d bytes, want %d", len(got), len(payload))
	}
	for i := range payload {
		if got[i] != payload[i] {
			t.Fatalf("resumed file differs at byte %d", i)
		}
	}
}

// trimReadme drops the YAML front matter the Hub puts at the top of every
// model card, and caps the length so one huge card cannot bloat the response.
func TestTrimReadme(t *testing.T) {
	in := "---\nlicense: apache-2.0\ntags:\n- gguf\n---\n# Model\n\nBody text."
	got := cleanReadme(in)
	if strings.HasPrefix(got, "---") {
		t.Fatalf("front matter should be removed, got %q", got)
	}
	if !strings.HasPrefix(got, "# Model") {
		t.Fatalf("body should start at the first heading, got %q", got)
	}

	// Trimming happens after cleaning, and must not cut a UTF-8 rune in half.
	long := strings.Repeat("模", 10000)
	out := trimReadme(long)
	if len(out) > 6200 {
		t.Fatalf("long readme should be truncated, got %d chars", len(out))
	}
	if !utf8.ValidString(out) {
		t.Fatal("truncation split a multi-byte character")
	}
}

// Model cards are often mostly HTML; rendered as plain text that is noise.
func TestStripHTML(t *testing.T) {
	in := "<div style=\"display: flex\"><a href=\"https://x\">Link</a><p>Hello &amp; welcome</p></div>"
	got := stripHTML(in)
	if strings.Contains(got, "<") || strings.Contains(got, "href") {
		t.Fatalf("tags should be gone, got %q", got)
	}
	if !strings.Contains(got, "Link") || !strings.Contains(got, "Hello & welcome") {
		t.Fatalf("text and entities should survive, got %q", got)
	}
}

// Vision projectors and calibration files are not runnable models.
func TestCollectGGUFSkipsProjectors(t *testing.T) {
	entries := []treeEntry{
		{Type: "file", Path: "mmproj-F16.gguf", Size: 900},
		{Type: "file", Path: "imatrix_unsloth.gguf_file", Size: 1},
		{Type: "file", Path: "model-Q4_K_M.gguf", Size: 100},
		{Type: "directory", Path: "UD-Q4_K_XL"},
	}
	got := collectGGUF("o/r", entries)
	if len(got) != 1 || got[0].File != "model-Q4_K_M.gguf" {
		t.Fatalf("only the real weight file should remain, got %+v", got)
	}
	if !onlyProjectors([]HFCandidate{{File: "mmproj-F16.gguf"}}) {
		t.Fatal("a projector-only listing should be detected")
	}
	if onlyProjectors(got) {
		t.Fatal("a listing with real weights is not projector-only")
	}
}
