package api

// Self-update.
//
// Releases are published on GitHub: a tag per version, with the installer
// attached. The app checks the release feed, offers an update when a newer tag
// exists, and downloads the installer itself. The user never leaves the app and
// never re-installs by hand, so cluster state and settings survive.
//
// Two sources, in order:
//   1. LANHIVE_UPDATE_FEED — a URL returning the GitHub releases JSON. This
//      lets a mirror or an internal server be used, and is how the updater is
//      exercised in tests without hitting github.com.
//   2. The public GitHub releases API for the project repository.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/seramys/lanhive/server/internal/minisign"
	"github.com/seramys/lanhive/server/internal/netx"
)

// Version is the running build's version. It is overridden at link time:
//
//	go build -ldflags "-X github.com/seramys/lanhive/server/internal/api.Version=1.2.0"
var Version = "1.0.0"

// Repo is the GitHub repository releases are published to. It is a variable so
// a fork can point its build at its own repository:
//
//	go build -ldflags "-X .../internal/api.Repo=me/lanhive"
var Repo = "seramys/lanhive"

// MinisignPublicKey is the minisign public key an update must be signed with.
// It is compiled into the binary, so an attacker who controls the release feed
// still cannot produce an installer this program will accept: the private key
// never leaves the build machine.
//
// The default below is this project's own release key. A fork should replace it
// with its own (see docs/RELEASE.md), either by editing this line or with:
//
//	go build -ldflags "-X .../internal/api.MinisignPublicKey=$(Get-Content key.pub -Raw)"
var MinisignPublicKey = "RWTs+JE2IBGJSV3BK0djgDuTFtX9xPCn08G15IKVPSY5vvrRoAAtgMJ7"

// defaultFeed returns the releases endpoint for Repo.
//
// A public repository's releases API needs no key: it is an ordinary
// unauthenticated GET. GitHub allows 60 of those per hour per IP, and the app
// asks once per launch, so the limit is never approached.
func defaultFeed() string {
	return "https://api.github.com/repos/" + Repo + "/releases/latest"
}

// UpdateInfo is what the UI shows about a release.
type UpdateInfo struct {
	Current   string `json:"current"`
	Latest    string `json:"latest"`
	Available bool   `json:"available"`
	Notes     string `json:"notes"`
	URL       string `json:"url"`   // release page, for the changelog
	Asset     string `json:"asset"` // installer download URL
	AssetName string `json:"assetName"`
	Size      int64  `json:"size"`
	Published string `json:"published"`
}

// githubRelease is the subset of the GitHub release payload we use.
type githubRelease struct {
	TagName     string `json:"tag_name"`
	Name        string `json:"name"`
	Body        string `json:"body"`
	HTMLURL     string `json:"html_url"`
	PublishedAt string `json:"published_at"`
	Draft       bool   `json:"draft"`
	Prerelease  bool   `json:"prerelease"`
	Assets      []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Size               int64  `json:"size"`
	} `json:"assets"`
}

func feedURL() string {
	if v := os.Getenv("LANHIVE_UPDATE_FEED"); v != "" {
		return v
	}
	return defaultFeed()
}

// fetchLatest asks the feed for the newest release.
func fetchLatest(ctx context.Context) (githubRelease, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", feedURL(), nil)
	if err != nil {
		return githubRelease{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "lanhive-updater")
	// A public repository needs no credential. LANHIVE_GITHUB_TOKEN exists only
	// for a private repository, whose releases API returns 404 otherwise.
	if tok := os.Getenv("LANHIVE_GITHUB_TOKEN"); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	client := netx.Client(15 * time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return githubRelease{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		// No release yet (or a private repo without a token). That is not an
		// error the user needs to see: it just means there is nothing newer.
		return githubRelease{}, errNoRelease
	}
	if resp.StatusCode != 200 {
		return githubRelease{}, fmt.Errorf("更新源返回 HTTP %d", resp.StatusCode)
	}
	var rel githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel); err != nil {
		return githubRelease{}, err
	}
	if rel.Draft || rel.Prerelease {
		return githubRelease{}, fmt.Errorf("最新版本是预发布版，已跳过")
	}
	return rel, nil
}

// errNoRelease means the feed has no published release yet.
var errNoRelease = fmt.Errorf("尚无发布版本")

// handleUpdateCheck reports whether a newer release exists.
func (s *Server) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()

	rel, err := fetchLatest(ctx)
	if err == errNoRelease {
		// Report "up to date" rather than an error: before the first release
		// is published, that is the truthful answer.
		writeJSON(w, 200, UpdateInfo{Current: Version, Latest: Version})
		return
	}
	if err != nil {
		writeErr(w, 502, err)
		return
	}

	info := UpdateInfo{
		Current:   Version,
		Latest:    strings.TrimPrefix(rel.TagName, "v"),
		Available: newerVersion(Version, rel.TagName),
		Notes:     rel.Body,
		URL:       rel.HTMLURL,
		Published: rel.PublishedAt,
	}
	for _, a := range rel.Assets {
		if !strings.HasSuffix(strings.ToLower(a.Name), ".exe") {
			continue
		}
		// Prefer the setup executable; fall back to any exe.
		if info.Asset == "" || strings.Contains(strings.ToLower(a.Name), "setup") {
			info.Asset = a.BrowserDownloadURL
			info.AssetName = a.Name
			info.Size = a.Size
		}
	}
	writeJSON(w, 200, info)
}

// newerVersion reports whether latest is a higher version than current.
//
// Tags are "v1.2.3" or "1.2.3"; anything unparseable is treated as "not
// newer" so a malformed tag never nags the user.
func newerVersion(current, latest string) bool {
	cur := parseVersion(current)
	lat := parseVersion(latest)
	for i := 0; i < 3; i++ {
		if lat[i] > cur[i] {
			return true
		}
		if lat[i] < cur[i] {
			return false
		}
	}
	return false
}

func parseVersion(v string) [3]int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	// Drop any pre-release/build suffix ("1.2.0-beta.1").
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	var out [3]int
	for i, part := range strings.SplitN(v, ".", 3) {
		if i > 2 {
			break
		}
		n, _ := strconv.Atoi(strings.TrimSpace(part))
		out[i] = n
	}
	return out
}

// downloadState tracks the installer download so the UI can show progress.
type downloadState struct {
	mu       sync.Mutex
	running  bool
	done     bool
	err      string
	received int64
	total    int64
	path     string
	version  string
}

var dl downloadState

// progress is what the UI polls.
type progress struct {
	Running  bool    `json:"running"`
	Done     bool    `json:"done"`
	Error    string  `json:"error,omitempty"`
	Received int64   `json:"received"`
	Total    int64   `json:"total"`
	Percent  float64 `json:"percent"`
	Version  string  `json:"version"`
}

func (d *downloadState) snapshot() progress {
	d.mu.Lock()
	defer d.mu.Unlock()
	p := progress{
		Running:  d.running,
		Done:     d.done,
		Error:    d.err,
		Received: d.received,
		Total:    d.total,
		Version:  d.version,
	}
	if d.total > 0 {
		p.Percent = float64(d.received) / float64(d.total) * 100
	}
	return p
}

// handleUpdateDownload starts (or reports) the installer download.
func (s *Server) handleUpdateDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" {
		writeJSON(w, 200, dl.snapshot())
		return
	}

	dl.mu.Lock()
	if dl.running {
		dl.mu.Unlock()
		writeJSON(w, 202, dl.snapshot())
		return
	}
	dl.running = true
	dl.done = false
	dl.err = ""
	dl.received = 0
	dl.total = 0
	dl.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	go func() {
		defer cancel()
		if err := downloadInstaller(ctx); err != nil {
			dl.mu.Lock()
			dl.err = err.Error()
			dl.running = false
			dl.mu.Unlock()
			return
		}
		dl.mu.Lock()
		dl.running = false
		dl.done = true
		dl.mu.Unlock()
	}()

	writeJSON(w, 202, dl.snapshot())
}

// downloadInstaller fetches the release's installer into the data directory.
func downloadInstaller(ctx context.Context) error {
	rel, err := fetchLatest(ctx)
	if err != nil {
		return err
	}
	var url, name string
	for _, a := range rel.Assets {
		if strings.HasSuffix(strings.ToLower(a.Name), ".exe") &&
			(strings.Contains(strings.ToLower(a.Name), "setup") || url == "") {
			url, name = a.BrowserDownloadURL, a.Name
		}
	}
	if url == "" {
		return fmt.Errorf("该版本没有可用的安装包")
	}

	dir := updateDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// The asset name comes from the release feed; never let it escape the
	// staging directory with a path separator or "..".
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	if name == "" || name == "." || name == ".." {
		return fmt.Errorf("发布包文件名无效")
	}
	dst := filepath.Join(dir, name)

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "lanhive-updater")
	if tok := os.Getenv("LANHIVE_GITHUB_TOKEN"); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	client := netx.Client(0) // bounded by ctx
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("下载失败 HTTP %d", resp.StatusCode)
	}

	dl.mu.Lock()
	dl.total = resp.ContentLength
	dl.version = strings.TrimPrefix(rel.TagName, "v")
	dl.mu.Unlock()

	tmp := dst + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	buf := make([]byte, 64*1024)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				f.Close()
				os.Remove(tmp)
				return werr
			}
			dl.mu.Lock()
			dl.received += int64(n)
			dl.mu.Unlock()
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
	f.Close()

	// A truncated download that still ends cleanly would install a broken exe,
	// so check the length the server promised.
	if dl.total > 0 {
		if st, err := os.Stat(tmp); err == nil && st.Size() != dl.total {
			os.Remove(tmp)
			return fmt.Errorf("安装包不完整（%d/%d 字节）", st.Size(), dl.total)
		}
	}
	// A published SHA-256 lets us verify the bytes came from the release we
	// read, not from a hijacked download. Releases without a digest still
	// install (older feeds), but a mismatched digest never does.
	if want := releaseDigest(ctx, rel, name); want != "" {
		got, err := fileSHA256(tmp)
		if err != nil {
			os.Remove(tmp)
			return err
		}
		if !strings.EqualFold(got, want) {
			os.Remove(tmp)
			return fmt.Errorf("安装包校验失败：SHA-256 不匹配（期望 %s，实际 %s）", want, got)
		}
	}
	// The checksum above comes from the same feed as the installer, so it only
	// catches a corrupted transfer. The signature below is the one that proves
	// authorship: it is checked against a key compiled into this binary, and a
	// feed attacker cannot forge it.
	if err := verifyUpdateSignature(ctx, rel, tmp, name); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return err
	}

	dl.mu.Lock()
	dl.path = dst
	dl.mu.Unlock()
	return nil
}

// releaseDigest finds the expected SHA-256 for an asset. Releases produced by
// the project's workflow attach a "<asset>.sha256" file next to the installer;
// a "SHA256 <hex> <name>" line in the release body is accepted too. An empty
// result means the release publishes no digest, and the download is installed
// unverified (older feeds).
func releaseDigest(ctx context.Context, rel githubRelease, name string) string {
	// 1. A sibling checksum asset.
	for _, a := range rel.Assets {
		if strings.EqualFold(a.Name, name+".sha256") {
			body, err := fetchText(ctx, a.BrowserDownloadURL, 4096)
			if err != nil {
				return ""
			}
			f := strings.Fields(body)
			if len(f) > 0 && len(f[0]) == 64 {
				return f[0]
			}
			return ""
		}
	}
	// 2. A checksum line in the release notes.
	for _, line := range strings.Split(rel.Body, "\n") {
		f := strings.Fields(line)
		for i := 0; i+1 < len(f); i++ {
			if len(f[i]) != 64 || !isHex(f[i]) {
				continue
			}
			// "<hex>  <name>" or "<hex> *<name>"
			candidate := strings.TrimPrefix(f[i+1], "*")
			if strings.EqualFold(candidate, name) {
				return f[i]
			}
		}
	}
	return ""
}

func isHex(s string) bool {
	for _, r := range s {
		if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return false
		}
	}
	return true
}

// fetchText downloads a small text asset (a checksum file).
func fetchText(ctx context.Context, url string, limit int64) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "lanhive-updater")
	resp, err := netx.Client(30 * time.Second).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// fileSHA256 hashes a file on disk.
func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func updateDir() string {
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		base = "."
	}
	return filepath.Join(base, "Lanhive", "updates")
}

// handleUpdateApply runs the staged installer and exits the app.
//
// The installer replaces the files in place and relaunches the app, so the
// user's settings, cluster state and deployments stay on disk where they were.
//
// Two things must be true before the installer can overwrite Lanhive.exe:
// the file must no longer be locked by this process, and the installer must
// retry until it is. The previous version launched the installer and exited
// after 600 ms, so the install silently failed whenever the write lost the
// race; setup.Install now waits for the lock itself.
func (s *Server) handleUpdateApply(w http.ResponseWriter, r *http.Request) {
	dl.mu.Lock()
	path := dl.path
	dl.mu.Unlock()
	if path == "" {
		writeErr(w, 400, fmt.Errorf("还没有下载好的安装包"))
		return
	}
	if _, err := os.Stat(path); err != nil {
		writeErr(w, 400, fmt.Errorf("安装包不存在：%w", err))
		return
	}
	// A staged installer is code that runs with the user's privileges. Require
	// the control-plane token even on loopback, so a page or a LAN client
	// cannot drive an update.
	if s.authToken() != "" && bearerToken(r) != s.authToken() && r.Header.Get("X-Lanhive-Token") != s.authToken() {
		writeErr(w, 403, fmt.Errorf("更新需要访问令牌"))
		return
	}

	writeJSON(w, 200, map[string]any{"ok": true})

	// Launch after the response is flushed so the UI sees success first.
	go func() {
		time.Sleep(400 * time.Millisecond)
		cmd := exec.Command(path, "-quiet", "-launch")
		cmd.SysProcAttr = detachedProcAttr()
		_ = cmd.Start()
		// Give the installer a moment to start, then exit so it can replace
		// this executable. quitAfterUpdate runs the normal shutdown first
		// (state flush, calibration flush, RPC teardown), so no engine process
		// is orphaned holding VRAM.
		time.Sleep(600 * time.Millisecond)
		if s.onRestart != nil {
			s.onRestart()
		}
	}()
}

// verifyUpdateSignature checks the downloaded installer against the minisign
// signature published with the release. The public key is compiled in, so this
// is the only check that survives a compromised release feed.
//
// A release with no signature is refused once a key is configured: accepting
// an unsigned update would defeat the whole point, since the attacker's goal
// is to supply exactly that.
func verifyUpdateSignature(ctx context.Context, rel githubRelease, path, name string) error {
	if strings.TrimSpace(MinisignPublicKey) == "" {
		return nil // unsigned builds: the checksum above is all we have
	}
	pk, err := minisign.ParsePublicKey(MinisignPublicKey)
	if err != nil {
		return fmt.Errorf("内置的更新公钥无效：%w", err)
	}
	// The signature is published next to the installer as <name>.minisig.
	var sigURL string
	for _, a := range rel.Assets {
		if strings.EqualFold(a.Name, name+".minisig") {
			sigURL = a.BrowserDownloadURL
			break
		}
	}
	if sigURL == "" {
		return fmt.Errorf("更新包缺少签名文件 %s.minisig，已拒绝安装", name)
	}
	body, err := fetchText(ctx, sigURL, 8192)
	if err != nil {
		return fmt.Errorf("下载更新签名失败：%w", err)
	}
	sig, err := minisign.ParseSignature(body)
	if err != nil {
		return fmt.Errorf("更新签名格式无效：%w", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := pk.Verify(data, sig); err != nil {
		return fmt.Errorf("更新签名校验失败，已拒绝安装：%w", err)
	}
	return nil
}
