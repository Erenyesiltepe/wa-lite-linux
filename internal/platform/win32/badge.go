package win32

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"runtime"
	"strconv"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")
	procDestroyIcon      = user32.NewProc("DestroyIcon")

	clsidTaskbarList = windows.GUID{Data1: 0x56FDF344, Data2: 0xFD6D, Data3: 0x11d0, Data4: [8]byte{0x95, 0x8A, 0x00, 0x60, 0x97, 0xC9, 0xA0, 0x90}}
	iidTaskbarList3  = windows.GUID{Data1: 0xEA1AFB91, Data2: 0x9E28, Data3: 0x4B86, Data4: [8]byte{0x90, 0xE9, 0x9E, 0x9F, 0x8A, 0x5E, 0xEF, 0xAF}}
	badgeOnce        sync.Once
	badgeReq         = make(chan badgeJob, 1)
)

type badgeJob struct {
	hwnd uintptr
	n    int
}

var (
	badgeMu   sync.Mutex
	badgeNow  badgeJob // what should be showing
	badgeBase IconSource
)

// SetBadge shows n on the taskbar button (a red dot with the count, like the
// official app) and a red dot on the tray icon; n <= 0 clears both. Safe to
// call from any goroutine, also before there is a window.
func SetBadge(n int) {
	badgeMu.Lock()
	same := badgeNow.n == n
	badgeNow.n = n
	badgeMu.Unlock()
	if !same {
		applyBadge()
	}
}

// BadgeWindow names the window whose taskbar button carries the badge, and the
// app icon to draw the tray's dot on.
func BadgeWindow(hwnd uintptr, src IconSource) {
	badgeMu.Lock()
	badgeNow.hwnd, badgeBase = hwnd, src
	badgeMu.Unlock()
	applyBadge()
}

// applyBadge sends the current badge to the shell. It runs again whenever
// Windows makes a new taskbar button (after the window was hidden in the tray,
// or Explorer restarted), because a new button starts without one.
func applyBadge() {
	badgeMu.Lock()
	job := badgeNow
	badgeMu.Unlock()
	if job.hwnd == 0 || ole32.Load() != nil || user32.Load() != nil {
		return
	}
	badgeOnce.Do(func() { go badgeLoop() })
	select { // keep only the latest request
	case badgeReq <- job:
	default:
		select {
		case <-badgeReq:
		default:
		}
		select {
		case badgeReq <- job:
		default:
		}
	}
}

func badgeLoop() {
	runtime.LockOSThread()
	procCoInitializeEx.Call(0, 0x2)
	var tb uintptr
	hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidTaskbarList)), 0, 1,
		uintptr(unsafe.Pointer(&iidTaskbarList3)), uintptr(unsafe.Pointer(&tb)))
	if hr != 0 || tb == 0 {
		return
	}
	obj := unsafe.Add(nil, tb)
	vtbl := *(*[20]uintptr)(unsafe.Add(nil, *(*uintptr)(obj)))
	syscall.SyscallN(vtbl[3], tb) // HrInit

	var prev uintptr
	for job := range badgeReq {
		var h uintptr
		desc := (*uint16)(nil)
		if job.n > 0 {
			h = badgeIcon(job.n)
			desc, _ = windows.UTF16PtrFromString(strconv.Itoa(job.n) + " okunmamış sohbet")
		}
		syscall.SyscallN(vtbl[18], tb, job.hwnd, h, uintptr(unsafe.Pointer(desc))) // SetOverlayIcon
		if prev != 0 {
			procDestroyIcon.Call(prev)
		}
		prev = h
		setTrayDot(job.n > 0)
	}
}

// dotIcon is the app icon with a red dot in its lower right corner.
func dotIcon(src IconSource) uintptr {
	b, _ := src(32)
	base, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return 0
	}
	r := base.Bounds()
	img := image.NewNRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(img, img.Rect, base, r.Min, draw.Src)
	size := float64(r.Dx())
	rad := size * .24
	cx, cy := size-rad-.5, size-rad-.5
	for y := 0; y < r.Dy(); y++ {
		for x := 0; x < r.Dx(); x++ {
			d := math.Hypot(float64(x)+.5-cx, float64(y)+.5-cy)
			switch {
			case d <= rad:
				img.SetNRGBA(x, y, color.NRGBA{0xE5, 0x48, 0x4D, 0xFF})
			case d <= rad+1.5: // a gap, so the dot stands out
				img.SetNRGBA(x, y, color.NRGBA{})
			}
		}
	}
	return pngIcon(img, r.Dx())
}

// 3x5 pixel digits and '+'.
var glyphs = map[rune][5]string{
	'0': {"###", "# #", "# #", "# #", "###"},
	'1': {" # ", "## ", " # ", " # ", "###"},
	'2': {"###", "  #", "###", "#  ", "###"},
	'3': {"###", "  #", "###", "  #", "###"},
	'4': {"# #", "# #", "###", "  #", "  #"},
	'5': {"###", "#  ", "###", "  #", "###"},
	'6': {"###", "#  ", "###", "# #", "###"},
	'7': {"###", "  #", "  #", "  #", "  #"},
	'8': {"###", "# #", "###", "# #", "###"},
	'9': {"###", "# #", "###", "  #", "###"},
	'+': {"   ", " # ", "###", " # ", "   "},
}

func badgeIcon(n int) uintptr {
	text := strconv.Itoa(n)
	if n > 99 {
		text = "99+"
	}
	const size = 32
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	red := color.NRGBA{0xE5, 0x48, 0x4D, 0xFF}
	// anti-aliased disc
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			cov := 0
			for sy := 0; sy < 4; sy++ {
				for sx := 0; sx < 4; sx++ {
					dx := float64(x) + (float64(sx)+0.5)/4 - size/2
					dy := float64(y) + (float64(sy)+0.5)/4 - size/2
					if dx*dx+dy*dy <= (size/2)*(size/2) {
						cov++
					}
				}
			}
			if cov > 0 {
				c := red
				c.A = uint8(cov * 255 / 16)
				img.SetNRGBA(x, y, c)
			}
		}
	}
	scale := 4 // glyph pixel size
	if len(text) == 2 {
		scale = 3
	} else if len(text) == 3 {
		scale = 2
	}
	gap := scale
	w := len(text)*3*scale + (len(text)-1)*gap
	x0, y0 := (size-w)/2, (size-5*scale)/2
	for i, r := range text {
		g := glyphs[r]
		ox := x0 + i*(3*scale+gap)
		for row, line := range g {
			for col, ch := range line {
				if ch != '#' {
					continue
				}
				for dy := 0; dy < scale; dy++ {
					for dx := 0; dx < scale; dx++ {
						img.SetNRGBA(ox+col*scale+dx, y0+row*scale+dy, color.NRGBA{255, 255, 255, 255})
					}
				}
			}
		}
	}
	return pngIcon(img, size)
}

func pngIcon(img image.Image, size int) uintptr {
	var buf bytes.Buffer
	if png.Encode(&buf, img) != nil {
		return 0
	}
	b := buf.Bytes()
	h, _, _ := procCreateIconFromResourceEx.Call(uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), 1, 0x00030000, uintptr(size), uintptr(size), 0)
	return h
}
