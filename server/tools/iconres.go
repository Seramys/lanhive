//go:build ignore

// Generates the Windows resource object (rsrc_windows_amd64.syso) that gives
// the desktop binary its Explorer/taskbar icon, version info and manifest.
//
// Run from the server directory:
//
//	go run tools/iconres.go
//
// The output is checked in so a plain `go build` produces a branded exe.
package main

import (
	"fmt"
	"os"

	"github.com/tc-hib/winres"
	"github.com/tc-hib/winres/version"
)

func main() {
	ico, err := os.Open("internal/desktop/assets/app.ico")
	must(err)
	defer ico.Close()
	icon, err := winres.LoadICO(ico)
	must(err)

	rs := winres.ResourceSet{}
	must(rs.SetIcon(winres.ID(1), icon))

	vi := version.Info{
		FileVersion:    [4]uint16{1, 0, 0, 0},
		ProductVersion: [4]uint16{1, 0, 0, 0},
	}
	set := func(key, val string) { must(vi.Set(version.LangDefault, key, val)) }
	set(version.ProductName, "Lanhive")
	set(version.FileDescription, "Lanhive · 自适应模型编排器")
	set(version.CompanyName, "Lanhive")
	set(version.InternalName, "Lanhive")
	set(version.OriginalFilename, "Lanhive.exe")
	set(version.FileVersion, "1.0.0.0")
	set(version.ProductVersion, "1.0.0.0")
	set(version.LegalCopyright, "MIT License")
	rs.SetVersionInfo(vi)

	rs.SetManifest(winres.AppManifest{
		Description:         "Lanhive",
		Compatibility:       winres.Win10AndAbove,
		DPIAwareness:        winres.DPIPerMonitorV2,
		LongPathAware:       true,
		UseCommonControlsV6: true,
	})

	// The desktop app and the installer both carry the product icon, so the
	// taskbar, Alt-Tab and Explorer show it for each.
	for _, dir := range []string{"cmd/lanhive-desktop", "cmd/lanhive-setup"} {
		out, err := os.Create(dir + "/rsrc_windows_amd64.syso")
		must(err)
		must(rs.WriteObject(out, winres.ArchAMD64))
		out.Close()
		fmt.Println("wrote", dir+"/rsrc_windows_amd64.syso")
	}
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "iconres:", err)
		os.Exit(1)
	}
}
