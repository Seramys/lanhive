//go:build windows

package setup

// Native .lnk creation through IShellLink.
//
// The previous implementation ran PowerShell with a WScript.Shell COM object.
// That costs about half a second per shortcut (two per install) and, on some
// machines, flashes a console window. IShellLink is the same COM interface
// WScript.Shell wraps, so this does the identical job in-process and instantly.

import (
	"fmt"
	"syscall"
	"unsafe"
)

var (
	ole32                = syscall.NewLazyDLL("ole32.dll")
	procCoInitializeEx   = ole32.NewProc("CoInitializeEx")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")
	procCoUninitialize   = ole32.NewProc("CoUninitialize")
)

type guid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	// {00021401-0000-0000-C000-000000000046}
	clsidShellLink = guid{0x00021401, 0x0000, 0x0000, [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	// {000214F9-0000-0000-C000-000000000046}
	iidIShellLinkW = guid{0x000214F9, 0x0000, 0x0000, [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	// {0000010b-0000-0000-C000-000000000046}
	iidIPersistFile = guid{0x0000010B, 0x0000, 0x0000, [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
)

const (
	clsctxInprocServer = 0x1
	coinitApartment    = 0x2
	swShowNormal       = 1
)

// callMethod invokes vtable method `index` on a COM interface pointer.
func callMethod(obj unsafe.Pointer, index int, args ...uintptr) uintptr {
	vtbl := *(*unsafe.Pointer)(obj)
	fn := *(*uintptr)(unsafe.Add(vtbl, uintptr(index)*unsafe.Sizeof(uintptr(0))))
	all := append([]uintptr{uintptr(obj)}, args...)
	r, _, _ := syscall.SyscallN(fn, all...)
	return r
}

// createShortcutNative writes a .lnk with IShellLink. It returns an error so
// the caller can fall back to the PowerShell path if COM is unavailable.
func createShortcutNative(lnk, target, workDir, desc string) error {
	// COM must be initialised on this thread. A second call is harmless: it
	// returns S_FALSE when the thread is already in an apartment.
	procCoInitializeEx.Call(0, coinitApartment)
	defer procCoUninitialize.Call()

	var link unsafe.Pointer
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidShellLink)),
		0,
		clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIShellLinkW)),
		uintptr(unsafe.Pointer(&link)),
	)
	if hr != 0 || link == nil {
		return fmt.Errorf("CoCreateInstance(IShellLink) failed: 0x%x", hr)
	}
	defer callMethod(link, 2) // Release

	targetPtr, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	workPtr, _ := syscall.UTF16PtrFromString(workDir)
	descPtr, _ := syscall.UTF16PtrFromString(desc)
	iconPtr, _ := syscall.UTF16PtrFromString(target)

	// IShellLinkW vtable: 20 SetPath, 9 SetWorkingDirectory, 7 SetDescription,
	// 17 SetIconLocation, 15 SetShowCmd.
	callMethod(link, 20, uintptr(unsafe.Pointer(targetPtr)))
	if workPtr != nil {
		callMethod(link, 9, uintptr(unsafe.Pointer(workPtr)))
	}
	if descPtr != nil {
		callMethod(link, 7, uintptr(unsafe.Pointer(descPtr)))
	}
	if iconPtr != nil {
		callMethod(link, 17, uintptr(unsafe.Pointer(iconPtr)), 0)
	}
	callMethod(link, 15, swShowNormal)

	// QueryInterface(IPersistFile) is vtable index 0 on IShellLink.
	var pf unsafe.Pointer
	hr = callMethod(link, 0,
		uintptr(unsafe.Pointer(&iidIPersistFile)),
		uintptr(unsafe.Pointer(&pf)),
	)
	if hr != 0 || pf == nil {
		return fmt.Errorf("QueryInterface(IPersistFile) failed: 0x%x", hr)
	}
	defer callMethod(pf, 2) // Release

	lnkPtr, err := syscall.UTF16PtrFromString(lnk)
	if err != nil {
		return err
	}
	// IPersistFile::Save is vtable index 6.
	hr = callMethod(pf, 6, uintptr(unsafe.Pointer(lnkPtr)), 1)
	if hr != 0 {
		return fmt.Errorf("IPersistFile::Save failed: 0x%x", hr)
	}
	return nil
}
