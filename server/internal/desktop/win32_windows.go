//go:build windows

package desktop

// Shared Win32 declarations for the desktop shell: DLL handles, procedures,
// structs and message constants used by the window frame, the tray icon and
// the tray card.

import "syscall"

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	dwmapi   = syscall.NewLazyDLL("dwmapi.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	gdiplus  = syscall.NewLazyDLL("gdiplus.dll")
	shcore   = syscall.NewLazyDLL("shcore.dll")
	ole32    = syscall.NewLazyDLL("ole32.dll")

	// window
	procSetWindowLongPtr    = user32.NewProc("SetWindowLongPtrW")
	procGetWindowLongPtr    = user32.NewProc("GetWindowLongPtrW")
	procSetWindowPos        = user32.NewProc("SetWindowPos")
	procShowWindow          = user32.NewProc("ShowWindow")
	procIsZoomed            = user32.NewProc("IsZoomed")
	procPostMessage         = user32.NewProc("PostMessageW")
	procSendMessageW        = user32.NewProc("SendMessageW")
	procCallWindowProc      = user32.NewProc("CallWindowProcW")
	procDefWindowProcW      = user32.NewProc("DefWindowProcW")
	procDestroyWindowW      = user32.NewProc("DestroyWindow")
	procRegisterClassExW    = user32.NewProc("RegisterClassExW")
	procCreateWindowExW     = user32.NewProc("CreateWindowExW")
	procSetForegroundWnd    = user32.NewProc("SetForegroundWindow")
	procSetFocus            = user32.NewProc("SetFocus")
	procGetCursorPos        = user32.NewProc("GetCursorPos")
	procGetForegroundWindow = user32.NewProc("GetForegroundWindow")
	procSetTimer            = user32.NewProc("SetTimer")
	procKillTimer           = user32.NewProc("KillTimer")
	procGetDC               = user32.NewProc("GetDC")
	procReleaseDC           = user32.NewProc("ReleaseDC")
	procGetDpiForSystem     = user32.NewProc("GetDpiForSystem")
	procGetDpiForWindow     = user32.NewProc("GetDpiForWindow")
	procMonitorFromPoint    = user32.NewProc("MonitorFromPoint")
	procMonitorFromWindow   = user32.NewProc("MonitorFromWindow")
	procGetMonitorInfo      = user32.NewProc("GetMonitorInfoW")
	procGetWindowRect       = user32.NewProc("GetWindowRect")
	procUpdateLayeredWindow = user32.NewProc("UpdateLayeredWindow")
	procGetSystemMetrics    = user32.NewProc("GetSystemMetrics")
	procSetCapture          = user32.NewProc("SetCapture")
	procReleaseCapture      = user32.NewProc("ReleaseCapture")
	procGetKeyState         = user32.NewProc("GetKeyState")
	procInvalidateRect      = user32.NewProc("InvalidateRect")
	procBeginPaint          = user32.NewProc("BeginPaint")
	procEndPaint            = user32.NewProc("EndPaint")

	procDwmExtendFrame        = dwmapi.NewProc("DwmExtendFrameIntoClientArea")
	procDwmSetWindowAttribute = dwmapi.NewProc("DwmSetWindowAttribute")

	// icon / tray
	procLoadImage           = user32.NewProc("LoadImageW")
	procDestroyIcon         = user32.NewProc("DestroyIcon")
	procShellNotifyIcon     = shell32.NewProc("Shell_NotifyIconW")
	procNotifyIconGetRect   = shell32.NewProc("Shell_NotifyIconGetRect")
	procSHBrowseForFolder   = shell32.NewProc("SHBrowseForFolderW")
	procSHGetPathFromIDList = shell32.NewProc("SHGetPathFromIDListW")
	procCoTaskMemFree       = ole32.NewProc("CoTaskMemFree")
	procGetModuleHandle     = kernel32.NewProc("GetModuleHandleW")
	procGetDpiForMonitor    = shcore.NewProc("GetDpiForMonitor")

	// gdi / gdi+
	procCreateDIBSection             = gdi32.NewProc("CreateDIBSection")
	procCreateCompatibleDC           = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDC                     = gdi32.NewProc("DeleteDC")
	procSelectObject                 = gdi32.NewProc("SelectObject")
	procDeleteObject                 = gdi32.NewProc("DeleteObject")
	procGdiplusStartup               = gdiplus.NewProc("GdiplusStartup")
	procGdipCreateBitmapFromScan0    = gdiplus.NewProc("GdipCreateBitmapFromScan0")
	procGdipCreateBitmapFromHICON    = gdiplus.NewProc("GdipCreateBitmapFromHICON")
	procGdipGetImageGraphicsContext  = gdiplus.NewProc("GdipGetImageGraphicsContext")
	procGdipDeleteGraphics           = gdiplus.NewProc("GdipDeleteGraphics")
	procGdipDisposeImage             = gdiplus.NewProc("GdipDisposeImage")
	procGdipSetSmoothingMode         = gdiplus.NewProc("GdipSetSmoothingMode")
	procGdipSetTextRenderingHint     = gdiplus.NewProc("GdipSetTextRenderingHint")
	procGdipSetPixelOffsetMode       = gdiplus.NewProc("GdipSetPixelOffsetMode")
	procGdipCreateSolidFill          = gdiplus.NewProc("GdipCreateSolidFill")
	procGdipDeleteBrush              = gdiplus.NewProc("GdipDeleteBrush")
	procGdipCreatePath               = gdiplus.NewProc("GdipCreatePath")
	procGdipDeletePath               = gdiplus.NewProc("GdipDeletePath")
	procGdipAddPathArc               = gdiplus.NewProc("GdipAddPathArc")
	procGdipClosePathFigure          = gdiplus.NewProc("GdipClosePathFigure")
	procGdipFillPath                 = gdiplus.NewProc("GdipFillPath")
	procGdipDrawImageRectI           = gdiplus.NewProc("GdipDrawImageRectI")
	procGdipCreateFontFamilyFromName = gdiplus.NewProc("GdipCreateFontFamilyFromName")
	procGdipDeleteFontFamily         = gdiplus.NewProc("GdipDeleteFontFamily")
	procGdipCreateFont               = gdiplus.NewProc("GdipCreateFont")
	procGdipDeleteFont               = gdiplus.NewProc("GdipDeleteFont")
	procGdipCreateStringFormat       = gdiplus.NewProc("GdipCreateStringFormat")
	procGdipDeleteStringFormat       = gdiplus.NewProc("GdipDeleteStringFormat")
	procGdipSetStringFormatAlign     = gdiplus.NewProc("GdipSetStringFormatAlign")
	procGdipSetStringFormatLineAlign = gdiplus.NewProc("GdipSetStringFormatLineAlign")
	procGdipDrawString               = gdiplus.NewProc("GdipDrawString")
	procGdipCreateFromHDC            = gdiplus.NewProc("GdipCreateFromHDC")
	procGdipSetInterpolationMode     = gdiplus.NewProc("GdipSetInterpolationMode")
)

const (
	gwlStyle    = ^uintptr(15) // GWL_STYLE == -16
	gwlpWndProc = ^uintptr(3)  // GWLP_WNDPROC == -4

	wsCaption     = 0x00C00000
	wsThickFrame  = 0x00040000
	wsSysMenu     = 0x00080000
	wsMinimizeBox = 0x00020000
	wsMaximizeBox = 0x00010000
	wsBorder      = 0x00800000
	wsPopup       = 0x80000000
	wsVisible     = 0x10000000

	wsExLayered    = 0x00080000
	wsExToolWindow = 0x00000080
	wsExTopmost    = 0x00000008

	swpNoMove       = 0x0002
	swpNoSize       = 0x0001
	swpNoZOrder     = 0x0004
	swpFrameChanged = 0x0020
	swpNoActivate   = 0x0010

	swHide     = 0
	swShow     = 5
	swRestore  = 9
	swMinimize = 6
	swMaximize = 3

	wmClose      = 0x0010
	wmDestroy    = 0x0002
	wmCommand    = 0x0111
	wmActivate   = 0x0006
	wmKeyDown    = 0x0100
	wmMouseMove  = 0x0200
	wmMouseLUp   = 0x0202
	wmRButtonUp  = 0x0205
	wmLButtonUp  = 0x0202
	wmLButtonDbl = 0x0203
	wmEraseBkgnd = 0x0014
	wmPaint      = 0x000F
	wmSetIcon    = 0x0080
	wmNCHitTest  = 0x0084

	waInactive = 0

	htCaption = 2

	iconSmall = 0
	iconBig   = 1

	imageIcon     = 1
	lrDefaultSize = 0x00000040
	lrShared      = 0x00008000

	wmApp        = 0x8000
	trayCallback = wmApp + 1

	nimAdd = 0x00000000
	nimDel = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	ulwAlpha = 0x00000002

	pixelFormat32bppPARGB           = 0x000E200B
	smoothingAntiAlias              = 4
	pixelOffsetHalf                 = 4
	textRenderingAntiAlias          = 4
	textRenderingClearType          = 5
	interpolationHighQualityBicubic = 7
	unitPixel                       = 2
	fontStyleRegular                = 0
	fontStyleBold                   = 1

	smCXScreen = 0
	smCYScreen = 1
)

// trayPoint mirrors POINT.
type trayPoint struct{ X, Y int32 }

// rect mirrors RECT.
type rect struct{ Left, Top, Right, Bottom int32 }

type monitorInfo struct {
	CbSize    uint32
	RcMonitor rect
	RcWork    rect
	DwFlags   uint32
}

type size struct{ CX, CY int32 }

type blendFunction struct {
	BlendOp             byte
	BlendFlags          byte
	SourceConstantAlpha byte
	AlphaFormat         byte
}

type bitmapInfoHeader struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type bitmapInfo struct {
	Header bitmapInfoHeader
	Colors uint32
}

type gdiplusStartupInput struct {
	GdiplusVersion           uint32
	DebugEventCallback       uintptr
	SuppressBackgroundThread int32
	SuppressExternalCodecs   int32
}

type rectF struct {
	X, Y, Width, Height float32
}

// wndClassEx mirrors WNDCLASSEXW.
type wndClassEx struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

// notIconData mirrors NOTIFYICONDATAW for the fields the tray uses.
// paintStruct mirrors PAINTSTRUCT.
type paintStruct struct {
	Hdc         uintptr
	FErase      int32
	RcPaint     rect
	FRestore    int32
	FIncUpdate  int32
	RgbReserved [32]byte
}

// notifyIconIdentifier mirrors NOTIFYICONIDENTIFIER, the argument
// Shell_NotifyIconGetRect takes to report where the icon actually is.
type notifyIconIdentifier struct {
	CbSize uint32
	Hwnd   uintptr
	UID    uint32
	Guid   [16]byte
}

type notIconData struct {
	CbSize           uint32
	Hwnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
}
