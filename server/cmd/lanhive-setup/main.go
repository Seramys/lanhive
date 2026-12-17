// Lanhive setup: installs and uninstalls the desktop app with its own wizard.
//
// The wizard is the app's React bundle in a WebView2 window (the same approach
// the app itself uses), so the installer matches the product instead of the
// stock system chrome. The main executable is embedded at build time.
package main

import (
	"embed"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/seramys/lanhive/server/internal/desktop"
	"github.com/seramys/lanhive/server/internal/setup"
	"github.com/seramys/lanhive/server/web"
)

// The payload is embedded as a directory so a fresh checkout still compiles
// before build-desktop.ps1 copies Lanhive.exe in; RunSetup reports the missing
// payload at runtime instead of failing the build.
//
//go:embed all:payload
var payloadFS embed.FS

func loadPayload() []byte {
	data, err := payloadFS.ReadFile("payload/Lanhive.exe")
	if err != nil {
		return nil
	}
	return data
}

func main() {
	var (
		uninstall = flag.Bool("uninstall", false, "卸载 Lanhive")
		quiet     = flag.Bool("quiet", false, "不显示界面")
		dir       = flag.String("dir", "", "安装目录")
		width     = flag.Int("width", 1040, "窗口宽度（按屏幕比例缩放）")
		height    = flag.Int("height", 720, "窗口高度（按屏幕比例缩放）")
		launch    = flag.Bool("launch", false, "安装完成后启动 Lanhive（供自动更新使用）")
		purge     = flag.String("purge", "", "内部使用：等待父进程退出后删除该目录")
		parentPID = flag.Int("parent-pid", 0, "内部使用：等待此进程退出后再清理")
	)
	flag.Parse()

	// Self-deletion helper: the uninstaller cannot remove its own file, so it
	// copies itself to %TEMP% and re-runs with --purge. This path never shows
	// a window.
	if *purge != "" {
		setup.PurgeDir(*purge, *parentPID)
		return
	}

	// The installed copy is named uninstall.exe; running it without flags is
	// the natural way a user (or Windows' "Apps & features") starts an
	// uninstall, so the file name alone selects the mode.
	mode := "install"
	if *uninstall || strings.EqualFold(filepath.Base(os.Args[0]), "uninstall.exe") {
		mode = "uninstall"
	}

	// Follow Inno Setup and NSIS: run the uninstaller from %TEMP%, never from
	// inside the directory it is about to delete. A process that lives in a
	// folder keeps it locked — its own image is a handle Windows will not
	// release until the process exits — and the folder then survives even
	// after every file in it is gone. Relaunching from %TEMP% removes that
	// whole class of failure instead of working around it afterwards.
	if mode == "uninstall" && *purge == "" && !insideTemp() {
		if relaunched := relaunchFromTemp(*dir); relaunched {
			return
		}
	}

	desktop.SetSetupWebHandler(web.Handler())

	opts := desktop.SetupOptions{
		Mode:    mode,
		Dir:     *dir,
		Quiet:   *quiet,
		Width:   *width,
		Height:  *height,
		Payload: loadPayload(),
		Launch:  *launch,
	}
	if err := desktop.RunSetup(opts); err != nil {
		fmt.Fprintf(os.Stderr, "Lanhive 安装程序: %v\n", err)
		os.Exit(1)
	}
}

// insideTemp reports whether this process is already running from %TEMP%.
func insideTemp() bool {
	self, err := os.Executable()
	if err != nil {
		return false
	}
	return strings.HasPrefix(strings.ToLower(self), strings.ToLower(os.TempDir()))
}

// relaunchFromTemp copies the uninstaller into %TEMP% and starts it there,
// then asks this process to exit. It returns true when the relaunch happened.
//
// This is the approach Inno Setup and NSIS take: the directory being removed is
// never the directory the uninstaller runs from, so nothing inside it is locked
// while it is being deleted.
func relaunchFromTemp(dir string) bool {
	self, err := os.Executable()
	if err != nil {
		return false
	}
	tmp := filepath.Join(os.TempDir(), "lanhive-uninstall.exe")
	data, err := os.ReadFile(self)
	if err != nil {
		return false
	}
	if err := os.WriteFile(tmp, data, 0o755); err != nil {
		return false
	}
	args := []string{"--uninstall", "--dir", dir}
	for _, a := range os.Args[1:] {
		if a == "--quiet" || a == "-quiet" {
			args = append(args, "--quiet")
		}
	}
	cmd := exec.Command(tmp, args...)
	cmd.Dir = os.TempDir()
	cmd.SysProcAttr = detachedSetup()
	if err := cmd.Start(); err != nil {
		return false
	}
	_ = cmd.Process.Release()
	return true
}
