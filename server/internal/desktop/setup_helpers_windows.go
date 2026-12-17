//go:build windows

package desktop

// Helpers for the setup wizard: serving the embedded UI on a loopback port,
// the folder picker and launching the installed app.

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"syscall"
	"unsafe"
)

// startSetupServer serves the embedded web bundle on a free loopback port and
// returns its URL plus a shutdown function.
func startSetupServer() (string, func()) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", func() {}
	}
	srv := &http.Server{Handler: webHandler}
	go func() { _ = srv.Serve(ln) }()
	port := ln.Addr().(*net.TCPAddr).Port
	url := fmt.Sprintf("http://127.0.0.1:%d", port)
	return url, func() { _ = srv.Shutdown(context.Background()) }
}

var webHandler http.Handler = http.NotFoundHandler()

// SetSetupWebHandler lets the setup binary hand in the embedded UI.
func SetSetupWebHandler(h http.Handler) { webHandler = h }

// pickFolder shows the system "select folder" dialog.
func pickFolder(initial string) string {
	var out string
	procBrowseCallback := syscall.NewCallback(func(hwnd, msg, lp, data uintptr) uintptr {
		if msg == 1 { // BFFM_INITIALIZED
			if initial != "" {
				p, _ := syscall.UTF16PtrFromString(initial)
				procSendMessageW.Call(hwnd, 0x0467, 1, uintptr(unsafe.Pointer(p))) // BFFM_SETSELECTIONW
			}
		}
		return 0
	})

	var display [260]uint16
	bi := browseInfo{
		HwndOwner:      0,
		PidlRoot:       0,
		PszDisplayName: &display[0],
		LpszTitle:      mustPtr("选择安装位置"),
		UlFlags:        0x00000040 | 0x00000010, // BIF_NEWDIALOGSTYLE | BIF_EDITBOX
		Lpfn:           procBrowseCallback,
	}
	pidl, _, _ := procSHBrowseForFolder.Call(uintptr(unsafe.Pointer(&bi)))
	if pidl == 0 {
		return ""
	}
	defer procCoTaskMemFree.Call(pidl)
	buf := make([]uint16, 1024)
	if ok, _, _ := procSHGetPathFromIDList.Call(pidl, uintptr(unsafe.Pointer(&buf[0]))); ok == 0 {
		return ""
	}
	out = syscall.UTF16ToString(buf)
	return out
}

type browseInfo struct {
	HwndOwner      uintptr
	PidlRoot       uintptr
	PszDisplayName *uint16
	LpszTitle      *uint16
	UlFlags        uint32
	Lpfn           uintptr
	LParam         uintptr
	IImage         int32
}

func mustPtr(s string) *uint16 {
	p, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		return nil
	}
	return p
}

// execStart launches the installed app.
func execStart(dir string) error {
	exe := dir + `\Lanhive.exe`
	cmd := exec.Command(exe)
	return cmd.Start()
}
