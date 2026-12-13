//go:build windows

package win32

import (
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procSetWindowLongPtr = user32.NewProc("SetWindowLongPtrW")
	procCallWindowProc   = user32.NewProc("CallWindowProcW")
	procDragAcceptFiles  = shell32.NewProc("DragAcceptFiles")
	procDragFinish       = shell32.NewProc("DragFinish")

	dropOnce sync.Once
	dropCB   uintptr
	dropOld  uintptr
	dropFn   func(files []string)
)

const (
	wmDropFiles = 0x0233
	gwlpWndProc = ^uintptr(3) // -4
)

// EnableFileDrop makes the window accept files dragged from Explorer and calls
// onDrop with their paths. It sends messages to the window's thread, so call it
// from a goroutine that is not the one driving the window's event loop.
func EnableFileDrop(hwnd uintptr, onDrop func(files []string)) {
	dropFn = onDrop
	dropOnce.Do(func() {
		dropCB = syscall.NewCallback(func(h, msg, wp, lp uintptr) uintptr {
			if r, ok := handleShell(h, msg, wp, lp); ok {
				return r
			}
			if msg == wmDropFiles {
				var files []string
				n, _, _ := procDragQueryFileW.Call(wp, 0xFFFFFFFF, 0, 0)
				for i := uintptr(0); i < n; i++ {
					buf := make([]uint16, windows.MAX_LONG_PATH)
					procDragQueryFileW.Call(wp, i, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
					files = append(files, windows.UTF16ToString(buf))
				}
				procDragFinish.Call(wp)
				if len(files) > 0 && dropFn != nil {
					go dropFn(files)
				}
				return 0
			}
			r, _, _ := procCallWindowProc.Call(dropOld, h, msg, wp, lp)
			return r
		})
		dropOld, _, _ = procSetWindowLongPtr.Call(hwnd, gwlpWndProc, dropCB)
	})
	procDragAcceptFiles.Call(hwnd, 1)
}
