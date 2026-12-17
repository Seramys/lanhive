package agent

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/seramys/lanhive/server/internal/model"
)

// A node without the file downloads it from the URL the coordinator sent,
// then the loader has a real path to start llama-server on.
func TestEnsureGGUFDownloadsWhenMissing(t *testing.T) {
	payload := make([]byte, 256*1024)
	for i := range payload {
		payload[i] = byte(i % 251)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "262144")
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	dir := t.TempDir()
	l := NewLoader(Config{ModelsDir: dir})
	path, err := l.ensureGGUF(model.Command{
		ID: "dep1", GGUF: "llama3.1-8b-Q4_K_M.gguf", URL: srv.URL + "/x.gguf",
	})
	if err != nil {
		t.Fatalf("download failed: %v", err)
	}
	if path != filepath.Join(dir, "llama3.1-8b-Q4_K_M.gguf") {
		t.Fatalf("unexpected path %s", path)
	}
	got, err := os.ReadFile(path)
	if err != nil || len(got) != len(payload) {
		t.Fatalf("file not written correctly: %v len=%d", err, len(got))
	}
	if _, err := os.Stat(path + ".part"); err == nil {
		t.Fatal(".part should be gone")
	}
}

// Without a URL and without the file, the error says so instead of hanging.
func TestEnsureGGUFMissingWithoutURL(t *testing.T) {
	dir := t.TempDir()
	l := NewLoader(Config{ModelsDir: dir})
	if _, err := l.ensureGGUF(model.Command{ID: "d", GGUF: "nope.gguf"}); err == nil {
		t.Fatal("expected an error when the file is absent and no URL was given")
	}
}
