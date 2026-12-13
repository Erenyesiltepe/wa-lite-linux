//go:build windows

package win32

import (
	"encoding/binary"
	"image"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"

	"wa-lite/internal/imaging"
)

var (
	procEmptyClipboard   = user32.NewProc("EmptyClipboard")
	procSetClipboardData = user32.NewProc("SetClipboardData")
	procGlobalAlloc      = kernel32.NewProc("GlobalAlloc")
)

func setClip(format uintptr, data []byte) bool {
	const gmemMoveable = 0x0002
	h, _, _ := procGlobalAlloc.Call(gmemMoveable, uintptr(len(data)))
	if h == 0 {
		return false
	}
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		return false
	}
	copy(unsafe.Slice((*byte)(unsafe.Add(nil, p)), len(data)), data)
	procGlobalUnlock.Call(h)
	r, _, _ := procSetClipboardData.Call(format, h) // the clipboard owns h from here on
	return r != 0
}

// WriteClipboardImage puts img on the clipboard as a bitmap (for every app)
// and as PNG (keeps transparency where it is understood).
func WriteClipboardImage(hwnd uintptr, img image.Image) bool {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ok := false
	for i := 0; i < 5 && !ok; i++ {
		r, _, _ := procOpenClipboard.Call(hwnd)
		ok = r != 0
	}
	if !ok {
		return false
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()

	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	dib := make([]byte, 40+w*h*4)
	le := binary.LittleEndian
	le.PutUint32(dib[0:], 40)
	le.PutUint32(dib[4:], uint32(w))
	le.PutUint32(dib[8:], uint32(h)) // positive height: bottom-up rows
	le.PutUint16(dib[12:], 1)
	le.PutUint16(dib[14:], 32)
	le.PutUint32(dib[20:], uint32(w*h*4))
	for y := 0; y < h; y++ {
		row := dib[40+(h-1-y)*w*4:]
		for x := 0; x < w; x++ {
			r, g, bl, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			// premultiplied -> straight, over black for apps that ignore alpha
			row[x*4], row[x*4+1], row[x*4+2], row[x*4+3] = byte(bl>>8), byte(g>>8), byte(r>>8), byte(a>>8)
		}
	}
	good := setClip(cfDIB, dib)
	if name, err := windows.UTF16PtrFromString("PNG"); err == nil {
		if f, _, _ := procRegisterClipboardFmt.Call(uintptr(unsafe.Pointer(name))); f != 0 {
			setClip(f, imaging.EncodePNG(img))
		}
	}
	return good
}
