//go:build windows

package setup

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

var (
	kernel32setup  = syscall.NewLazyDLL("kernel32.dll")
	procMoveFileEx = kernel32setup.NewProc("MoveFileExW")
)

// Version is stamped at link time by the build script so Explorer and
// "Apps & features" show the real version.
var Version = "1.0.0"

const (
	uninstName  = "uninstall.exe"
	uninstKey   = `Software\Microsoft\Windows\CurrentVersion\Uninstall\Lanhive`
	displayName = "Lanhive"
	publisher   = "Lanhive"
)

// DefaultDir picks where the app installs when the user accepts the default.
//
// The system drive is the obvious place for a program, but Lanhive is a
// compute tool: its models live in the same tree, and the system drive is
// usually the smallest. So the default is the first fixed drive other than C:
// that has at least 5 GB free; C: is the fallback when there is none.
func DefaultDir() string {
	if drive := bestDataDrive(); drive != "" {
		// "E:" is a drive-relative path; the separator is required.
		return drive + `\Lanhive`
	}
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		if d, err := os.UserConfigDir(); err == nil {
			base = d
		}
	}
	return filepath.Join(base, "Lanhive")
}

// bestDataDrive returns the first fixed drive (not C:) with room for an
// install, preferring the one with the most free space.
func bestDataDrive() string {
	var best string
	var bestFree uint64
	// Only drives that exist are probed. Scanning D:..Z: unconditionally made
	// the wizard stall for seconds on a machine with a disconnected network
	// mapping, because GetDiskFreeSpaceEx blocks on an unreachable share.
	for _, drive := range existingDrives() {
		if drive == "C:" {
			continue
		}
		root := drive + `\`
		free, ok := freeBytes(root)
		if !ok || free < 5<<30 {
			continue
		}
		if free > bestFree {
			best = drive
			bestFree = free
		}
	}
	return best
}

// Install copies the payload, creates shortcuts and registers the uninstall
// entry. It is idempotent: reinstalling over an existing copy replaces files.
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

	report("写入主程序", 25)
	appPath := filepath.Join(opts.Dir, appExeName)
	if err := writeFileAtomic(appPath, opts.Payload); err != nil {
		return fmt.Errorf("无法写入 %s: %w", appPath, err)
	}

	report("写入卸载程序", 45)
	// The uninstaller is this same binary. When the wizard runs from the
	// installed copy, its window is titled and branded as the uninstaller, so
	// the user sees the right thing in the taskbar and Alt-Tab.
	self, err := os.Executable()
	if err == nil {
		if data, rerr := os.ReadFile(self); rerr == nil {
			_ = writeFileAtomic(filepath.Join(opts.Dir, uninstName), data)
		}
	}

	report("创建开始菜单快捷方式", 60)
	_ = createShortcut(startMenuPath("Lanhive"), appPath, opts.Dir, "Lanhive · 自适应模型编排器")

	if opts.CreateDesktopShortcut {
		report("创建桌面快捷方式", 72)
		_ = createShortcut(desktopPath("Lanhive"), appPath, opts.Dir, "Lanhive · 自适应模型编排器")
	}

	report("注册卸载信息", 85)
	if err := registerUninstall(opts.Dir); err != nil {
		return fmt.Errorf("无法写入卸载信息: %w", err)
	}

	// The coordinator listens on the LAN and answers discovery broadcasts, and
	// the agent's engine binds for other machines. Without these rules, Windows
	// silently drops the traffic and the user's first multi-machine test fails
	// with "no nodes found" — the single most common setup problem. The rules
	// are scoped to the Private profile and can be removed any time.
	report("配置防火墙规则", 90)
	addFirewallRules()

	report("刷新图标缓存", 92)
	refreshIconCache()

	report("完成", 100)

	if opts.LaunchAfter {
		cmd := exec.Command(appPath)
		_ = cmd.Start()
	}
	return nil
}

// Uninstall removes shortcuts, the registry entry and the install directory.
// It returns once everything but the directory removal is done; the directory
// itself is deleted by a detached command after this process exits, because
// the running uninstaller lives inside it.
func Uninstall(dir string, report Progress) error {
	if dir == "" {
		dir = DefaultDir()
	}
	if report == nil {
		report = func(string, int) {}
	}

	report("移除快捷方式", 15)
	_ = os.Remove(startMenuPath("Lanhive"))
	_ = os.Remove(desktopPath("Lanhive"))

	report("清理注册表", 35)
	_ = registry.DeleteKey(registry.CURRENT_USER, uninstKey)

	report("停止正在运行的应用", 50)
	stopApp(dir)

	// User data (%AppData%\Lanhive, and %LocalAppData%\Lanhive which is the
	// WebView2 browser profile) is NOT deleted here. The WebView2 runtime holds
	// that profile open for as long as this process lives — deleting it is what
	// blanked the uninstall window, because we were removing the browser
	// session that was rendering the dialog. The purge helper deletes it after
	// this process is gone.

	report("删除安装目录", 70)
	// Remove the whole folder now. The rename trick inside lets this work even
	// though this executable is running from inside it.
	if err := RemoveInstallDir(dir); err != nil {
		// Fall back to the helper: it waits for this process to exit and then
		// removes what is left.
		SchedulePurge(dir)
	}

	report("完成", 100)
	return nil
}

// RemoveInstallDir deletes the install directory and everything in it,
// including the uninstaller that is running right now.
//
// A running executable cannot be deleted on Windows, but it CAN be renamed: the
// image is mapped by name, not by path. So this renames itself out of the way
// first, then deletes the whole folder in the same process. That is how NSIS,
// Inno Setup and the Chronos installer do it, and it avoids the fragile
// "spawn a helper and hope it wins the race" approach that left the folder
// behind here.
//
// If the renamed file is still mapped after the directory is gone, it is
// scheduled for deletion at the next boot, which is the same fallback Inno and
// NSIS accept.
func RemoveInstallDir(dir string) error {
	// Never let a caller delete a drive root or a folder we do not own: a
	// wrong path here would take out a user's disk.
	if !isOwnInstallDir(dir) {
		return fmt.Errorf("拒绝删除：%s 不像 Lanhive 的安装目录", dir)
	}

	// Leave the directory first: a process whose working directory is inside a
	// folder keeps that folder undeletable, even after it is empty.
	leaveInstallDir(dir)

	// Rename the running uninstaller out of the way, but only when it actually
	// lives in this directory. An uninstaller started from %TEMP% — the normal
	// case, since the wizard copies itself there before running — has nothing
	// in the folder to unlock, and renaming it would leave a stray temp file.
	self, _ := os.Executable()
	moved := ""
	if self != "" && sameDir(self, dir) {
		moved = filepath.Join(dir, "_uninstall_old.tmp")
		_ = os.Remove(moved)
		if err := os.Rename(self, moved); err != nil {
			return fmt.Errorf("无法移开正在运行的卸载程序：%w", err)
		}
	}

	// Everything else goes, including files the user added: this folder exists
	// only because the app was installed into it.
	entries, err := os.ReadDir(dir)
	if err == nil {
		for _, e := range entries {
			full := filepath.Join(dir, e.Name())
			if moved != "" && strings.EqualFold(full, moved) {
				continue
			}
			_ = os.RemoveAll(full)
		}
	}

	// The renamed image is usually released within a second of the rename.
	// Deleting the file and then the directory are separate steps: os.Remove on
	// a directory fails while anything is still inside it, so the loop has to
	// retry the file first on every pass.
	deadline := time.Now().Add(5 * time.Second)
	for {
		if moved != "" {
			_ = os.Remove(moved)
		}
		if os.Remove(dir) == nil {
			return nil
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(150 * time.Millisecond)
	}

	// Still mapped: let the next boot remove it.
	if moved != "" {
		scheduleDeleteOnReboot(moved)
	}
	scheduleDeleteOnReboot(dir)
	return nil
}

// sameDir reports whether file lives directly inside dir.
func sameDir(file, dir string) bool {
	f, err := filepath.Abs(file)
	if err != nil {
		return false
	}
	d, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	return strings.EqualFold(filepath.Dir(f), filepath.Clean(d))
}

// leaveInstallDir moves the process working directory out of dir when it is
// inside it.
func leaveInstallDir(dir string) {
	cwd, err := os.Getwd()
	if err != nil || dir == "" {
		return
	}
	if strings.HasPrefix(strings.ToLower(cwd), strings.ToLower(filepath.Clean(dir))) {
		_ = os.Chdir(os.TempDir())
	}
}

// isOwnInstallDir reports whether dir looks like an install we created: it has
// one of our executables in it, or the uninstall registry entry points at it.
func isOwnInstallDir(dir string) bool {
	if dir == "" {
		return false
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	// A drive root ("E:\") or a path with no parent is never ours.
	if filepath.Dir(abs) == abs {
		return false
	}
	if strings.TrimSpace(filepath.Base(abs)) == "" {
		return false
	}
	for _, name := range []string{appExeName, uninstName, "_uninstall_old.tmp"} {
		if _, err := os.Stat(filepath.Join(abs, name)); err == nil {
			return true
		}
	}
	if inst := InstalledDir(); inst != "" {
		if a, err := filepath.Abs(inst); err == nil && strings.EqualFold(a, abs) {
			return true
		}
	}
	return false
}

// SchedulePurge copies this executable to %TEMP% and starts it with --purge so
// the install directory can be removed after this process exits. It is the
// fallback used when RemoveInstallDir could not finish in-process.
func SchedulePurge(dir string) {
	if dir == "" {
		return
	}
	self, err := os.Executable()
	if err != nil {
		return
	}
	tmp := filepath.Join(os.TempDir(), "lanhive-uninstall.exe")
	data, rerr := os.ReadFile(self)
	if rerr != nil {
		return
	}
	if os.WriteFile(tmp, data, 0o755) != nil {
		return
	}
	cmd := exec.Command(tmp, "--purge", dir, "--parent-pid", strconv.Itoa(os.Getpid()))
	cmd.Dir = os.TempDir()
	cmd.SysProcAttr = detachedHidden()
	if err := cmd.Start(); err != nil {
		return
	}
	_ = cmd.Process.Release()
}

// PurgeDir is the helper mode. It waits for the uninstaller to exit, then
// removes what is left: the renamed image and the directory.
func PurgeDir(dir string, parentPID int) {
	// The renamed image is still mapped by the uninstaller that just exited the
	// UI but has not fully terminated. Wait for it: trying to remove the file
	// while the process lives only fails, and a fixed sleep raced the wizard's
	// own shutdown (which includes an HTTP drain). Polling the PID is exact.
	if parentPID > 0 {
		waitForProcessExit(parentPID, 30*time.Second)
	}
	_ = os.Chdir(os.TempDir())

	// The wizard process (and its WebView2 runtime) is gone now, so the browser
	// profile is no longer held open — this is the point where user data can be
	// removed. Doing it from the wizard itself blanked the uninstall window.
	removeUserData()

	deadline := time.Now().Add(60 * time.Second)
	for {
		entries, err := os.ReadDir(dir)
		if err != nil {
			break
		}
		for _, e := range entries {
			_ = os.RemoveAll(filepath.Join(dir, e.Name()))
		}
		if os.Remove(dir) == nil {
			break
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	self, _ := os.Executable()
	if strings.Contains(strings.ToLower(self), "lanhive-uninstall") {
		_ = os.Remove(self)
	}
}

// waitForProcessExit polls until a PID is gone or the timeout passes.
func waitForProcessExit(pid int, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		// OpenProcess with just SYNCHRONIZE would allow waiting on a handle,
		// but a simple existence probe is enough: the process list is updated
		// within a tick of exit.
		if !processAlive(pid) {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// InstalledDir returns the directory the app is installed in, if any.
func InstalledDir() string {
	if k, err := registry.OpenKey(registry.CURRENT_USER, uninstKey, registry.QUERY_VALUE); err == nil {
		defer k.Close()
		if v, _, err := k.GetStringValue("InstallLocation"); err == nil && v != "" {
			return v
		}
	}
	return ""
}

// IsInstalled reports whether a previous install exists.
func IsInstalled() bool {
	dir := InstalledDir()
	if dir == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(dir, appExeName))
	return err == nil
}

func registerUninstall(dir string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, uninstKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()

	uninst := filepath.Join(dir, uninstName)
	size := int64(0)
	if fi, err := os.Stat(filepath.Join(dir, appExeName)); err == nil {
		size = fi.Size()
	}
	_ = k.SetStringValue("DisplayName", displayName)
	_ = k.SetStringValue("DisplayVersion", Version)
	_ = k.SetStringValue("Publisher", publisher)
	_ = k.SetStringValue("InstallLocation", dir)
	_ = k.SetStringValue("DisplayIcon", filepath.Join(dir, appExeName))
	_ = k.SetStringValue("UninstallString", fmt.Sprintf(`"%s" --uninstall`, uninst))
	_ = k.SetStringValue("QuietUninstallString", fmt.Sprintf(`"%s" --uninstall --quiet`, uninst))
	_ = k.SetDWordValue("EstimatedSize", uint32(size/1024))
	_ = k.SetDWordValue("NoModify", 1)
	_ = k.SetDWordValue("NoRepair", 1)
	return nil
}

// stopApp asks a running Lanhive to exit, then force-terminates it.
func stopApp(dir string) {
	exe := filepath.Join(dir, appExeName)
	// A graceful WM_CLOSE first lets the app flush state; the tray turns that
	// into "hide to tray", though, so a forced kill follows. Without /F the
	// uninstaller left the process running and its files locked.
	cmd := exec.Command("taskkill", "/IM", appExeName)
	cmd.SysProcAttr = hiddenProcAttr()
	_ = cmd.Run()
	time.Sleep(700 * time.Millisecond)
	kill := exec.Command("taskkill", "/F", "/T", "/IM", appExeName)
	kill.SysProcAttr = hiddenProcAttr()
	_ = kill.Run()
	time.Sleep(300 * time.Millisecond)
	_ = exe
}

// removeUserData deletes the per-user state, calibration, downloaded models and
// the WebView2 browser profile.
func removeUserData() {
	if base, err := os.UserConfigDir(); err == nil {
		_ = os.RemoveAll(filepath.Join(base, "Lanhive"))
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		_ = os.RemoveAll(filepath.Join(local, "Lanhive"))
	}
}

// createShortcut writes a .lnk through the Windows Script Host, which is the
// only shortcut API available without CGO. The child runs with no window and
// is waited for, so it cannot flash a console or outlive the install.
func createShortcut(lnk, target, workDir, desc string) error {
	script := fmt.Sprintf(`
$s = (New-Object -ComObject WScript.Shell).CreateShortcut('%s')
$s.TargetPath = '%s'
$s.WorkingDirectory = '%s'
$s.IconLocation = '%s,0'
$s.Description = '%s'
$s.Save()
`, psQuote(lnk), psQuote(target), psQuote(workDir), psQuote(target), psQuote(desc))
	cmd := exec.Command("powershell", "-NoProfile", "-WindowStyle", "Hidden", "-Command", script)
	cmd.SysProcAttr = hiddenProcAttr()
	return cmd.Run()
}

func psQuote(s string) string { return strings.ReplaceAll(s, "'", "''") }

// refreshIconCache makes Explorer re-read the new shortcuts' icons instead of
// showing a blank document icon from its cache.
func refreshIconCache() {
	cmd := exec.Command("ie4uinit.exe", "-show")
	cmd.SysProcAttr = hiddenProcAttr()
	_ = cmd.Run()
}

func startMenuPath(name string) string {
	base := os.Getenv("APPDATA")
	return filepath.Join(base, "Microsoft", "Windows", "Start Menu", "Programs", name+".lnk")
}

func desktopPath(name string) string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Desktop", name+".lnk")
}

// scheduleDeleteOnReboot asks Windows to remove path after the next boot. It is
// the last resort for an image that is still mapped, and needs elevation to
// take effect - exactly as Inno Setup and NSIS document.
func scheduleDeleteOnReboot(path string) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return
	}
	const moveFileDelayUntilReboot = 0x4
	procMoveFileEx.Call(uintptr(unsafe.Pointer(p)), 0, moveFileDelayUntilReboot)
}

// addFirewallRules opens the ports Lanhive needs on the Private profile, so a
// second machine can actually reach this one. Doing it at install time removes
// the step users most often skipped and then could not figure out.
//
// netsh needs elevation; the installer normally runs elevated. A failure is
// not fatal — the app still works on one machine, and the rules can be added
// later — but it is reported so the user knows why discovery may not work.
func addFirewallRules() {
	rules := [][3]string{
		{"Lanhive Coordinator", "TCP", "7777,8080,8090,11434,50052-50060"},
		{"Lanhive Discovery", "UDP", "47823,47824"},
	}
	for _, r := range rules {
		cmd := exec.Command("netsh", "advfirewall", "firewall", "add", "rule",
			fmt.Sprintf("name=%s", r[0]),
			"dir=in", "action=allow",
			fmt.Sprintf("protocol=%s", r[1]),
			fmt.Sprintf("localport=%s", r[2]),
			"profile=private",
		)
		cmd.SysProcAttr = hiddenProcAttr()
		if err := cmd.Run(); err != nil {
			fmt.Fprintf(os.Stderr, "[setup] 防火墙规则 %s 添加失败（需要管理员权限）：%v\n", r[0], err)
		}
	}
}
