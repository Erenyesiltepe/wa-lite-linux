//go:build windows

package win32

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procShellNotifyIcon = shell32.NewProc("Shell_NotifyIconW")
	procRegisterMessage = user32.NewProc("RegisterWindowMessageW")
	procShowWindow      = user32.NewProc("ShowWindow")
	procSetForeground   = user32.NewProc("SetForegroundWindow")
	procCreatePopupMenu = user32.NewProc("CreatePopupMenu")
	procAppendMenuW     = user32.NewProc("AppendMenuW")
	procTrackPopupMenu  = user32.NewProc("TrackPopupMenu")
	procDestroyMenu     = user32.NewProc("DestroyMenu")
	procGetCursorPos    = user32.NewProc("GetCursorPos")
	procFindWindowW     = user32.NewProc("FindWindowW")
	procCreateMutexW    = windows.NewLazySystemDLL("kernel32.dll").NewProc("CreateMutexW")
)

const (
	wmClose   = 0x0010
	wmTray    = 0x8001 // WM_APP+1: tray icon events
	wmRestore = 0x8002 // WM_APP+2: another launch asks us to come forward
)

// Messages the shell broadcasts; their numbers are assigned at run time.
var msgButtonCreated, msgTaskbarCreated uintptr = ^uintptr(0), ^uintptr(0)

func registerMessage(name string) uintptr {
	n, _, _ := procRegisterMessage.Call(uintptr(unsafe.Pointer(&utf16z(name)[0])))
	if n == 0 {
		return ^uintptr(0)
	}
	return n
}

type notifyIconData struct {
	cbSize           uint32
	hWnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         [16]byte
	hBalloonIcon     uintptr
}

type trayState struct {
	on      bool
	hwnd    uintptr
	onHide  func()
	onQuit  func()
	quitNow bool

	tip           string
	plain, dotted uintptr // icons without and with the unread dot
}

var tray trayState

// EnableTray keeps the app running in the notification area when its window is
// closed: the close button hides the window, the tray icon brings it back, and
// the tray menu's "Çık" really quits. onHide runs when the window is hidden;
// onQuit does the clean shutdown. Needs EnableFileDrop's window hook (it is the
// same one) and, like it, must not be called from the window's own event loop.
func EnableTray(hwnd uintptr, src IconSource, tip string, onHide, onQuit func()) {
	msgButtonCreated = registerMessage("TaskbarButtonCreated")
	msgTaskbarCreated = registerMessage("TaskbarCreated")
	tray = trayState{on: true, hwnd: hwnd, onHide: onHide, onQuit: onQuit}
	tray.tip, tray.plain, tray.dotted = tip, hicon(src, 16), dotIcon(src)
	addTray()
	applyBadge() // adds the dot if there are unread chats already
}

func addTray() {
	nid := notifyIconData{cbSize: uint32(unsafe.Sizeof(notifyIconData{})), hWnd: tray.hwnd, uID: 1,
		uFlags: 1 | 2 | 4, uCallbackMessage: wmTray, hIcon: tray.plain}
	copy(nid.szTip[:], utf16z(tray.tip))
	procShellNotifyIcon.Call(0, uintptr(unsafe.Pointer(&nid))) // NIM_ADD
}

// setTrayDot switches the tray icon between the plain one and the one with a
// red dot.
func setTrayDot(on bool) {
	if !tray.on || tray.plain == 0 || tray.dotted == 0 {
		return
	}
	nid := notifyIconData{cbSize: uint32(unsafe.Sizeof(notifyIconData{})), hWnd: tray.hwnd, uID: 1, uFlags: 2, hIcon: tray.plain}
	if on {
		nid.hIcon = tray.dotted
	}
	procShellNotifyIcon.Call(1, uintptr(unsafe.Pointer(&nid))) // NIM_MODIFY
}

func showWindow(hwnd uintptr) {
	procShowWindow.Call(hwnd, 5) // SW_SHOW
	procShowWindow.Call(hwnd, 9) // SW_RESTORE (from minimized)
	procSetForeground.Call(hwnd)
}

func removeTray() {
	nid := notifyIconData{cbSize: uint32(unsafe.Sizeof(notifyIconData{})), hWnd: tray.hwnd, uID: 1}
	procShellNotifyIcon.Call(2, uintptr(unsafe.Pointer(&nid))) // NIM_DELETE
}

func trayMenu(hwnd uintptr) {
	m, _, _ := procCreatePopupMenu.Call()
	procAppendMenuW.Call(m, 0, 1, uintptr(unsafe.Pointer(&utf16z("Aç")[0])))
	auto := AutostartEnabled()
	var check uintptr
	if auto {
		check = 0x0008 // MF_CHECKED
	}
	procAppendMenuW.Call(m, check, 3, uintptr(unsafe.Pointer(&utf16z("Windows ile başlat")[0])))
	procAppendMenuW.Call(m, 0x0800, 0, 0) // MF_SEPARATOR
	procAppendMenuW.Call(m, 0, 2, uintptr(unsafe.Pointer(&utf16z("Çık")[0])))
	var pt struct{ x, y int32 }
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForeground.Call(hwnd)                                                                     // or the menu will not close on an outside click
	cmd, _, _ := procTrackPopupMenu.Call(m, 0x0100|0x0002, uintptr(pt.x), uintptr(pt.y), 0, hwnd, 0) // RETURNCMD|RIGHTBUTTON
	procDestroyMenu.Call(m)
	switch cmd {
	case 1:
		showWindow(hwnd)
	case 2:
		quitApp()
	case 3:
		SetAutostart(!auto)
	}
}

// Quit removes the tray icon and runs the clean shutdown given to EnableTray.
func Quit() { quitApp() }

func quitApp() {
	tray.quitNow = true
	removeTray()
	if tray.onQuit != nil {
		tray.onQuit()
	}
}

// handleShell deals with the tray's window messages; ok reports it consumed one.
func handleShell(h, msg, wp, lp uintptr) (uintptr, bool) {
	if !tray.on {
		return 0, false
	}
	switch msg {
	case msgButtonCreated:
		applyBadge()
		return 0, false
	case msgTaskbarCreated: // Explorer restarted and forgot our icon
		addTray()
		applyBadge()
		return 0, false
	case wmClose:
		if tray.quitNow {
			return 0, false
		}
		procShowWindow.Call(h, 0) // SW_HIDE
		if tray.onHide != nil {
			tray.onHide()
		}
		return 0, true
	case wmTray:
		switch lp & 0xFFFF {
		case 0x0202, 0x0203: // left button up / double click
			showWindow(h)
		case 0x0205: // right button up
			trayMenu(h)
		}
		return 0, true
	case wmRestore:
		showWindow(h)
		return 0, true
	}
	return 0, false
}

// SingleInstance returns false if another copy is already running, after asking
// it to come to the front when bringForward is set.
func SingleInstance(bringForward bool) bool {
	h, _, err := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(&utf16z("wa-lite-single-instance")[0])))
	if err == windows.ERROR_ALREADY_EXISTS {
		windows.CloseHandle(windows.Handle(h)) // or the lock outlives its owner for a caller that retries
		if !bringForward {
			return false
		}
		if h, _, _ := procFindWindowW.Call(0, uintptr(unsafe.Pointer(&utf16z("wa-lite")[0]))); h != 0 {
			procPostMessageW.Call(h, wmRestore, 0, 0)
		}
		return false
	}
	return true
}
