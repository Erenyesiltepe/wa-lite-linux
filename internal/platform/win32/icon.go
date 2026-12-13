//go:build windows

package win32

import "unsafe"

var (
	procCreateIconFromResourceEx = user32.NewProc("CreateIconFromResourceEx")
	procPostMessageW             = user32.NewProc("PostMessageW")
	procGetDpiForWindow          = user32.NewProc("GetDpiForWindow")
)

func hicon(src IconSource, px int) uintptr {
	b, size := src(px)
	if len(b) == 0 {
		return 0
	}
	h, _, _ := procCreateIconFromResourceEx.Call(uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), 1, 0x00030000,
		uintptr(size), uintptr(size), 0)
	return h
}

// SetWindowIcon gives the title bar and taskbar button the app icon, sized for
// the monitor's DPI. The messages are posted, not sent: the window thread may be
// waiting on the caller's event loop, and SendMessage would deadlock.
func SetWindowIcon(hwnd uintptr, src IconSource) {
	if hwnd == 0 || user32.Load() != nil {
		return
	}
	dpi := 96
	if procGetDpiForWindow.Find() == nil {
		if d, _, _ := procGetDpiForWindow.Call(hwnd); d > 0 {
			dpi = int(d)
		}
	}
	const wmSetIcon = 0x0080
	if h := hicon(src, 16*dpi/96); h != 0 {
		procPostMessageW.Call(hwnd, wmSetIcon, 0, h) // ICON_SMALL: title bar
	}
	if h := hicon(src, 32*dpi/96); h != 0 {
		procPostMessageW.Call(hwnd, wmSetIcon, 1, h) // ICON_BIG: taskbar, Alt+Tab
	}
}
