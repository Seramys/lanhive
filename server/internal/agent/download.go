package agent

// Remote model download.
//
// A deployment should not require the operator to copy a multi-gigabyte GGUF
// onto every node by hand. When the coordinator names a file the node does not
// have, the node downloads it itself from the URL the coordinator supplies and
// then starts llama-server on it. The coordinator only sends a URL and a file
// name; the bytes never travel through the coordinator, so a 40 GB model does
// not saturate the control plane or double the transfer.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/seramys/lanhive/server/internal/model"
	"github.com/seramys/lanhive/server/internal/netx"
)

// downloadProgress is reported back through EngineLoads so the coordinator can
// show a percentage instead of an indefinite "loading".
func (l *Loader) setStatus(id, status string) {
	l.mu.Lock()
	l.status[id] = status
	l.mu.Unlock()
}

// ensureGGUF returns the local path for cmd.GGUF, downloading it first when the
// coordinator supplied a URL and the file is absent.
func (l *Loader) ensureGGUF(cmd model.Command) (string, error) {
	dir := l.cfg.ModelsDir
	if dir == "" {
		dir = "models"
	}
	name := filepath.Base(strings.ReplaceAll(cmd.GGUF, "\\", "/"))
	if name == "" || name == "." {
		return "", fmt.Errorf("协调器没有给出模型文件名")
	}
	path := filepath.Join(dir, name)
	if st, err := os.Stat(path); err == nil && st.Size() > 0 {
		return path, nil
	}
	if cmd.URL == "" {
		return "", fmt.Errorf("本机没有 %s，协调器也没有提供下载地址", name)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := l.download(cmd.ID, cmd.URL, path, cmd.SHA256); err != nil {
		return "", err
	}
	return path, nil
}

// download fetches url into path, reporting progress through the load status.
// A partial file is resumed when the server supports range requests, so a
// dropped connection does not restart a multi-gigabyte transfer.
func (l *Loader) download(id, url, path, wantSHA string) error {
	tmp := path + ".part"
	var offset int64
	if st, err := os.Stat(tmp); err == nil {
		offset = st.Size()
	}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "lanhive-agent-downloader")
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	client := netx.Client(0) // bounded by the overall deadline below
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("下载模型失败: %w", err)
	}
	defer resp.Body.Close()
	resume := resp.StatusCode == http.StatusPartialContent
	if resp.StatusCode != 200 && !resume {
		return fmt.Errorf("下载模型失败: HTTP %d", resp.StatusCode)
	}
	if !resume {
		offset = 0
	}
	total := resp.ContentLength
	if total > 0 {
		total += offset
	}

	var f *os.File
	if resume {
		f, err = os.OpenFile(tmp, os.O_WRONLY|os.O_APPEND, 0o644)
	} else {
		f, err = os.Create(tmp)
	}
	if err != nil {
		return err
	}
	written := offset
	buf := make([]byte, 1<<20)
	lastReport := time.Now()
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				f.Close()
				return werr
			}
			written += int64(n)
			// Report at most once a second: the heartbeat carries this string
			// and flooding it would make the node look chatty.
			if time.Since(lastReport) >= time.Second && total > 0 {
				lastReport = time.Now()
				l.setStatus(id, fmt.Sprintf("loading: 下载模型 %d%%", written*100/total))
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			return fmt.Errorf("下载中断（已保留 %d 字节，可重试续传）: %w", written, rerr)
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	if total > 0 && written != total {
		return fmt.Errorf("模型文件不完整（%d/%d 字节）", written, total)
	}
	if wantSHA != "" {
		got, err := hashFile(tmp)
		if err != nil {
			return err
		}
		if !strings.EqualFold(got, wantSHA) {
			_ = os.Remove(tmp)
			return fmt.Errorf("模型文件校验失败：SHA-256 不匹配")
		}
	}
	return os.Rename(tmp, path)
}

func hashFile(path string) (string, error) {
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
