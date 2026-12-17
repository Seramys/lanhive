//go:build windows

package desktop

// The setup wizard window: a borderless, centred WebView2 window that renders
// the app's React bundle at /?setup=install (or /?setup=uninstall). It talks
// back to Go through the `lanhiveSetup` bridge.

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"
	"unsafe"

	webview "github.com/jchv/go-webview2"

	"github.com/seramys/lanhive/server/internal/setup"
)

// SetupOptions configures one wizard run.
type SetupOptions struct {
	Mode    string // install | uninstall
	Dir     string
	Quiet   bool
	Width   int
	Height  int
	Payload []byte
	// Launch starts the app once the install finishes. It is off unless the
	// user ticked "安装完成后立即启动", and the updater always sets it so the
	// new version comes back up by itself.
	Launch bool
}

type setupState struct {
	mu   sync.Mutex
	opts SetupOptions
}

var setupApp setupState

// RunSetup starts the installer/uninstaller and blocks until its window closes.
func RunSetup(opts SetupOptions) error {
	if opts.Width == 0 {
		opts.Width = 1040
	}
	if opts.Height == 0 {
		opts.Height = 720
	}
	setupApp.mu.Lock()
	setupApp.opts = opts
	setupApp.mu.Unlock()

	if opts.Quiet {
		// Silent mode: no window at all.
		report := func(string, int) {}
		if opts.Mode == "uninstall" {
			dir := opts.Dir
			if dir == "" {
				dir = setup.InstalledDir()
			}
			if err := setup.Uninstall(dir, report); err != nil {
				return err
			}
			// No window will close to end this process, so schedule the purge
			// and let main exit: the helper waits for us and finishes the job.
			setup.SchedulePurge(dir)
			return nil
		}
		return setup.Install(setup.Options{
			Dir:         opts.Dir,
			Payload:     opts.Payload,
			LaunchAfter: opts.Launch,
		}, report)
	}

	url, shutdown := startSetupServer()
	defer shutdown()

	// The window title follows the mode, so the taskbar and Alt-Tab say
	// "卸载程序" when the user is uninstalling, not "安装程序".
	title := "Lanhive 安装程序"
	if opts.Mode == "uninstall" {
		title = "Lanhive 卸载程序"
	}

	w := webview.NewWithOptions(webview.WebViewOptions{
		Debug: os.Getenv("LANHIVE_DEBUG") != "",
		WindowOptions: webview.WindowOptions{
			Title:  title,
			IconId: 1,
		},
	})
	if w == nil {
		return fmt.Errorf("无法创建窗口：请确认已安装 WebView2 运行时")
	}
	defer w.Destroy()

	w.SetTitle(title)
	// No SetSize here, same as the main window: go-webview2's SetSize adds
	// WS_OVERLAPPEDWINDOW and calls AdjustWindowRect, which fights the
	// borderless frame applied below and left the window with a zero client
	// rect — the wizard opened as an empty white box. centerWindow sets the
	// exact size after the frame is gone.

	hwnd := uintptr(w.Window())
	if hwnd != 0 {
		makeBorderless(hwnd)
		centerWindow(hwnd, opts.Width, opts.Height)
		setWindowIcon(hwnd)
		// Hide the frame while the page loads: showing a default-sized window
		// first and resizing it later read as a stutter on open. The page calls
		// setupShown after its first frame; a Go-side timer is the fallback for
		// a load that never gets there, so the wizard is never stuck invisible.
		procShowWindow.Call(hwnd, uintptr(swHide))

		_ = w.Bind("windowClose", func() { windowClose(hwnd) })
		_ = w.Bind("startDrag", func() { startWindowDrag(hwnd) })
		_ = w.Bind("setupInfo", setupInfo)
		_ = w.Bind("setupChooseDir", setupChooseDir)
		_ = w.Bind("setupInstall", setupInstall)
		_ = w.Bind("setupUninstall", setupUninstall)
		_ = w.Bind("setupLaunch", setupLaunch)
		_ = w.Bind("setupClose", func() { windowClose(hwnd) })
		_ = w.Bind("setupShown", func() {
			w.Dispatch(func() {
				procShowWindow.Call(hwnd, uintptr(swShow))
				procSetForegroundWnd.Call(hwnd)
			})
		})

		w.Init(`window.lanhiveSetup = {
			windowClose: () => window.windowClose(),
			startDrag: () => window.startDrag(),
			info: () => window.setupInfo(),
			chooseDir: () => window.setupChooseDir(),
			install: (opts) => window.setupInstall(opts),
			uninstall: () => window.setupUninstall(),
			launch: () => window.setupLaunch(),
			close: () => window.setupClose(),
			shown: () => window.setupShown(),
		};`)
	}

	w.Navigate(url + "?setup=" + opts.Mode)

	// Reveal the window even if the page never calls setupShown. This runs on
	// the UI thread via Dispatch; calling Eval before the first navigation
	// used to break the webview, which is what produced a blank window.
	go func() {
		time.Sleep(1500 * time.Millisecond)
		w.Dispatch(func() {
			procShowWindow.Call(hwnd, uintptr(swShow))
		})
	}()

	w.Run()
	return nil
}

// SetupInfo is what the wizard shows before doing anything.
type SetupInfo struct {
	Mode        string `json:"mode"`
	Version     string `json:"version"`
	DefaultDir  string `json:"defaultDir"`
	Installed   bool   `json:"installed"`
	InstallDir  string `json:"installDir"`
	PayloadSize int64  `json:"payloadSize"`
}

func setupInfo() SetupInfo {
	setupApp.mu.Lock()
	opts := setupApp.opts
	setupApp.mu.Unlock()

	info := SetupInfo{
		Mode:        opts.Mode,
		Version:     setup.Version,
		DefaultDir:  setup.DefaultDir(),
		Installed:   setup.IsInstalled(),
		InstallDir:  setup.InstalledDir(),
		PayloadSize: int64(len(opts.Payload)),
	}
	// The uninstaller runs from %TEMP% and receives the real install directory
	// through --dir. When that flag is absent (an older copy, or a manual
	// start), fall back to what the registry recorded — never to this process's
	// own location, which is a temp folder and would make the user think we
	// installed something under C:\.
	info.InstallDir = setup.InstalledDir()
	if opts.Dir != "" {
		info.InstallDir = opts.Dir
	}
	if info.InstallDir == "" {
		info.InstallDir = info.DefaultDir
	}
	return info
}

// SetupResult is returned to the wizard after an install/uninstall attempt.
type SetupResult struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	Dir   string `json:"dir,omitempty"`
}

// installRequest is the object the wizard sends.
type installRequest struct {
	Dir             string `json:"dir"`
	DesktopShortcut bool   `json:"desktopShortcut"`
	Launch          bool   `json:"launch"`
}

// setupInstall runs the install with the options the wizard collected.
func setupInstall(reqJSON string) SetupResult {
	var req installRequest
	if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
		return SetupResult{OK: false, Error: "参数无效: " + err.Error()}
	}
	dir, desktopShortcut, launch := req.Dir, req.DesktopShortcut, req.Launch
	setupApp.mu.Lock()
	payload := setupApp.opts.Payload
	setupApp.mu.Unlock()

	err := setup.Install(setup.Options{
		Dir:                   dir,
		Payload:               payload,
		CreateDesktopShortcut: desktopShortcut,
		LaunchAfter:           launch,
	}, nil)
	if err != nil {
		return SetupResult{OK: false, Error: err.Error()}
	}
	return SetupResult{OK: true, Dir: dir}
}

func setupUninstall() SetupResult {
	setupApp.mu.Lock()
	dir := setupApp.opts.Dir
	setupApp.mu.Unlock()
	if dir == "" {
		dir = setup.InstalledDir()
	}
	if err := setup.Uninstall(dir, nil); err != nil {
		return SetupResult{OK: false, Error: err.Error()}
	}
	// The uninstaller's own exe is still executing, so it cannot be deleted
	// yet. SchedulePurge starts a copy outside the directory that waits for
	// this process to exit; the wizard closes its window right after showing
	// "已卸载", and that is what ends it. Before this, the directory delete ran
	// while the wizard was still open and silently failed, leaving
	// uninstall.exe and the folder behind.
	setup.SchedulePurge(dir)
	return SetupResult{OK: true, Dir: dir}
}

func setupLaunch() {
	setupApp.mu.Lock()
	dir := setupApp.opts.Dir
	setupApp.mu.Unlock()
	if dir == "" {
		dir = setup.InstalledDir()
	}
	_ = execStart(dir)
}

// setupChooseDir opens the system folder picker. A native dialog is correct
// here: the user needs a real file browser, and it is one step of the flow.
func setupChooseDir() string {
	setupApp.mu.Lock()
	cur := setupApp.opts.Dir
	setupApp.mu.Unlock()
	return pickFolder(cur)
}

var _ = unsafe.Pointer(nil)
