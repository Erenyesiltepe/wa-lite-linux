//go:build windows

package win32

import "unsafe"

var (
	procMonitorFromWindow = user32.NewProc("MonitorFromWindow")
	procGetMonitorInfoW   = user32.NewProc("GetMonitorInfoW")
	procGetWindowRect     = user32.NewProc("GetWindowRect")
	procSetWindowPos      = user32.NewProc("SetWindowPos")
)

type rect struct{ left, top, right, bottom int32 }

type monitorInfo struct {
	size    uint32
	monitor rect
	work    rect
	flags   uint32
}

// CenterWindow moves the window to the middle of the work area of the monitor
// it is on. The move is asynchronous: the window thread may be waiting on the
// caller's event loop, and a synchronous SetWindowPos would deadlock.
func CenterWindow(hwnd uintptr) {
	if hwnd == 0 || user32.Load() != nil {
		return
	}
	const monitorDefaultToNearest = 2
	mon, _, _ := procMonitorFromWindow.Call(hwnd, monitorDefaultToNearest)
	if mon == 0 {
		return
	}
	mi := monitorInfo{size: uint32(unsafe.Sizeof(monitorInfo{}))}
	if r, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); r == 0 {
		return
	}
	var wr rect
	if r, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wr))); r == 0 {
		return
	}
	w, h := wr.right-wr.left, wr.bottom-wr.top
	x := mi.work.left + (mi.work.right-mi.work.left-w)/2
	y := mi.work.top + (mi.work.bottom-mi.work.top-h)/2
	const flags = 0x0001 | 0x0004 | 0x0010 | 0x4000 // NOSIZE | NOZORDER | NOACTIVATE | ASYNCWINDOWPOS
	procSetWindowPos.Call(hwnd, 0, uintptr(x), uintptr(y), 0, 0, flags)
}
