//go:build windows

// Package win32 wraps the few Windows APIs wa-lite needs: title bar colours,
// window icon, file dialog, clipboard, shell open and known folders.
package win32

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"wa-lite/internal/imaging"
)

var (
	dwmapi               = windows.NewLazySystemDLL("dwmapi.dll")
	procDwmSetWindowAttr = dwmapi.NewProc("DwmSetWindowAttribute")
	comdlg32             = windows.NewLazySystemDLL("comdlg32.dll")
	procGetOpenFileNameW = comdlg32.NewProc("GetOpenFileNameW")
	ole32                = windows.NewLazySystemDLL("ole32.dll")
	procCoInitializeEx   = ole32.NewProc("CoInitializeEx")
)

// StyleTitleBar paints the native caption in the app's own colours (Windows 11),
// so it reads as part of the window instead of a white strip.
func StyleTitleBar(hwnd uintptr, caption, text, border uint32) {
	if hwnd == 0 || dwmapi.Load() != nil {
		return
	}
	set := func(attr uint32, v uint32) {
		procDwmSetWindowAttr.Call(hwnd, uintptr(attr), uintptr(unsafe.Pointer(&v)), 4)
	}
	set(20, 1)       // DWMWA_USE_IMMERSIVE_DARK_MODE (also gives a dark caption on Windows 10)
	set(35, caption) // DWMWA_CAPTION_COLOR
	set(36, text)    // DWMWA_TEXT_COLOR
	set(34, border)  // DWMWA_BORDER_COLOR
}

// ColorRef converts 0xRRGGBB to a Win32 COLORREF (0x00BBGGRR).
func ColorRef(rgb uint32) uint32 {
	return (rgb&0xFF)<<16 | rgb&0xFF00 | (rgb>>16)&0xFF
}

type openFileName struct {
	lStructSize       uint32
	hwndOwner         uintptr
	hInstance         uintptr
	lpstrFilter       *uint16
	lpstrCustomFilter *uint16
	nMaxCustFilter    uint32
	nFilterIndex      uint32
	lpstrFile         *uint16
	nMaxFile          uint32
	lpstrFileTitle    *uint16
	nMaxFileTitle     uint32
	lpstrInitialDir   *uint16
	lpstrTitle        *uint16
	flags             uint32
	nFileOffset       uint16
	nFileExtension    uint16
	lpstrDefExt       *uint16
	lCustData         uintptr
	lpfnHook          uintptr
	lpTemplateName    *uint16
	pvReserved        uintptr
	dwReserved        uint32
	flagsEx           uint32
}

// PickFiles shows the standard Windows "Open" dialog (multi-select). Blocks until closed.
func PickFiles(owner uintptr) []string {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	procCoInitializeEx.Call(0, 0x2) // COINIT_APARTMENTTHREADED, needed by shell extensions in the dialog

	filter := utf16z("Fotoğraf ve video\x00*.jpg;*.jpeg;*.png;*.webp;*.mp4;*.m4v;*.3gp\x00Tüm dosyalar\x00*.*\x00\x00")
	buf := make([]uint16, 1<<16)
	title, _ := windows.UTF16PtrFromString("Gönderilecek dosyaları seç")
	ofn := openFileName{
		hwndOwner:   owner,
		lpstrFilter: &filter[0],
		lpstrFile:   &buf[0],
		nMaxFile:    uint32(len(buf)),
		lpstrTitle:  title,
		flags:       0x00080000 | 0x00000200 | 0x00001000 | 0x00000800 | 0x00000008, // EXPLORER|ALLOWMULTISELECT|FILEMUSTEXIST|PATHMUSTEXIST|NOCHANGEDIR
	}
	ofn.lStructSize = uint32(unsafe.Sizeof(ofn))
	r, _, _ := procGetOpenFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	if r == 0 {
		return nil
	}
	// Result is either "C:\dir\file\0\0" or "C:\dir\0a.jpg\0b.jpg\0\0".
	var parts []string
	start := 0
	for i, c := range buf {
		if c == 0 {
			if i == start {
				break
			}
			parts = append(parts, windows.UTF16ToString(buf[start:i]))
			start = i + 1
		}
	}
	if len(parts) <= 1 {
		return parts
	}
	out := make([]string, 0, len(parts)-1)
	for _, p := range parts[1:] {
		out = append(out, filepath.Join(parts[0], p))
	}
	return out
}

func utf16z(s string) []uint16 {
	// UTF16FromString rejects embedded NULs, so encode piecewise.
	var out []uint16
	for i, part := range strings.Split(s, "\x00") {
		if i > 0 {
			out = append(out, 0)
		}
		u, _ := windows.UTF16FromString(part)
		out = append(out, u[:len(u)-1]...)
	}
	return out
}

// HideConsole keeps cmd from flashing a console window.
func HideConsole(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}

func ShellOpen(path string) {
	verb, _ := windows.UTF16PtrFromString("open")
	file, _ := windows.UTF16PtrFromString(path)
	windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL)
}

func DownloadsDir() string {
	if p, err := windows.KnownFolderPath(windows.FOLDERID_Downloads, 0); err == nil {
		return p
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Downloads")
}

// ---------- clipboard ----------

var (
	user32                     = windows.NewLazySystemDLL("user32.dll")
	procOpenClipboard          = user32.NewProc("OpenClipboard")
	procCloseClipboard         = user32.NewProc("CloseClipboard")
	procGetClipboardData       = user32.NewProc("GetClipboardData")
	procIsClipboardFormatAvail = user32.NewProc("IsClipboardFormatAvailable")
	procRegisterClipboardFmt   = user32.NewProc("RegisterClipboardFormatW")
	kernel32                   = windows.NewLazySystemDLL("kernel32.dll")
	procGlobalLock             = kernel32.NewProc("GlobalLock")
	procGlobalUnlock           = kernel32.NewProc("GlobalUnlock")
	procGlobalSize             = kernel32.NewProc("GlobalSize")
	shell32                    = windows.NewLazySystemDLL("shell32.dll")
	procDragQueryFileW         = shell32.NewProc("DragQueryFileW")
)

const (
	cfUnicodeText = 13
	cfDIB         = 8
	cfHDROP       = 15
)

// ClipboardReady reports whether ReadClipboard can work here.
func ClipboardReady() bool { return true }

func clipBytes(format uintptr) []byte {
	h, _, _ := procGetClipboardData.Call(format)
	if h == 0 {
		return nil
	}
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		return nil
	}
	defer procGlobalUnlock.Call(h)
	n, _, _ := procGlobalSize.Call(h)
	// p is a locked HGLOBAL; unsafe.Add turns it into a pointer without a uintptr->Pointer conversion.
	return append([]byte(nil), unsafe.Slice((*byte)(unsafe.Add(nil, p)), n)...)
}

func ReadClipboard(hwnd uintptr) Clip {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var c Clip
	ok := false
	for i := 0; i < 5 && !ok; i++ { // another app may hold the clipboard briefly
		r, _, _ := procOpenClipboard.Call(hwnd)
		ok = r != 0
	}
	if !ok {
		return c
	}
	defer procCloseClipboard.Call()

	avail := func(f uintptr) bool { r, _, _ := procIsClipboardFormatAvail.Call(f); return r != 0 }

	if avail(cfHDROP) {
		h, _, _ := procGetClipboardData.Call(cfHDROP)
		if h != 0 {
			n, _, _ := procDragQueryFileW.Call(h, 0xFFFFFFFF, 0, 0)
			for i := uintptr(0); i < n; i++ {
				buf := make([]uint16, windows.MAX_LONG_PATH)
				procDragQueryFileW.Call(h, i, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
				c.Files = append(c.Files, windows.UTF16ToString(buf))
			}
		}
		if len(c.Files) > 0 {
			return c
		}
	}
	pngName, _ := windows.UTF16PtrFromString("PNG")
	if f, _, _ := procRegisterClipboardFmt.Call(uintptr(unsafe.Pointer(pngName))); f != 0 && avail(f) {
		if b := clipBytes(f); len(b) > 8 {
			c.PNG = b
			return c
		}
	}
	if avail(cfDIB) {
		if img := imaging.DIBToImage(clipBytes(cfDIB)); img != nil {
			c.PNG = imaging.EncodePNG(img)
			return c
		}
	}
	if avail(cfUnicodeText) {
		if b := clipBytes(cfUnicodeText); len(b) >= 2 {
			u := unsafe.Slice((*uint16)(unsafe.Pointer(&b[0])), len(b)/2)
			c.Text = windows.UTF16ToString(u)
		}
	}
	return c
}
