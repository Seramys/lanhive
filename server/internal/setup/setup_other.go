//go:build !windows

package setup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// DefaultDir returns the per-user configuration directory used on platforms
// where the native package manager owns installation.
func DefaultDir() string {
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		base = "."
	}
	return filepath.Join(base, "Lanhive")
}

// Install copies the payload into the target directory. Non-Windows builds are
// packaged by the platform's installer, so there are no shortcuts or registry
// entries to create here.
func Install(opts Options, report Progress) error {
	if opts.Dir == "" {
		opts.Dir = DefaultDir()
	}
	if len(opts.Payload) == 0 {
		return errors.New("安装包缺少主程序")
	}
	if report == nil {
		report = func(string, int) {}
	}

	report("准备安装目录", 5)
	if err := os.MkdirAll(opts.Dir, 0o755); err != nil {
		return fmt.Errorf("无法创建安装目录 %s: %w", opts.Dir, err)
	}

	report("写入主程序", 50)
	appPath := filepath.Join(opts.Dir, appExeName)
	if err := writeFileAtomic(appPath, opts.Payload); err != nil {
		return fmt.Errorf("无法写入 %s: %w", appPath, err)
	}

	report("完成", 100)
	return nil
}

// Uninstall removes the install directory.
func Uninstall(dir string, report Progress) error {
	if dir == "" {
		dir = DefaultDir()
	}
	if report == nil {
		report = func(string, int) {}
	}

	report("删除程序文件", 50)
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("无法删除 %s: %w", dir, err)
	}
	report("完成", 100)
	return nil
}

// InstalledDir is empty on non-Windows platforms: there is no registry entry
// tracking the install location.
func InstalledDir() string { return "" }

// IsInstalled always reports false on non-Windows platforms.
func IsInstalled() bool { return false }

// RemoveInstallDir removes the install directory. On these platforms a running
// executable can be deleted, so no rename trick is needed. The same guard as
// Windows applies: refuse folders that do not look like a Lanhive install, so
// a wrong path can never take out a user's directory.
func RemoveInstallDir(dir string) error {
	if dir == "" {
		return nil
	}
	if !isOwnInstallDir(dir) {
		return fmt.Errorf("拒绝删除：%s 不像 Lanhive 的安装目录", dir)
	}
	return os.RemoveAll(dir)
}

func isOwnInstallDir(dir string) bool {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	// A root path ("/", "C:\") or a path with no parent is never ours.
	if filepath.Dir(abs) == abs {
		return false
	}
	if strings.TrimSpace(filepath.Base(abs)) == "" {
		return false
	}
	for _, name := range []string{appExeName, "uninstall.exe", "_uninstall_old.tmp"} {
		if _, err := os.Stat(filepath.Join(abs, name)); err == nil {
			return true
		}
	}
	return false
}

// PurgeDir is the post-exit cleanup helper; here the plain removal is enough.
// The parentPID parameter exists for signature parity with Windows.
func PurgeDir(dir string, parentPID int) { _ = os.RemoveAll(dir) }
