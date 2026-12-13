//go:build windows

package win32

import (
	"log"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	winmm                = windows.NewLazySystemDLL("winmm.dll")
	procWaveOutOpen      = winmm.NewProc("waveOutOpen")
	procWaveOutPrepare   = winmm.NewProc("waveOutPrepareHeader")
	procWaveOutWrite     = winmm.NewProc("waveOutWrite")
	procWaveOutReset     = winmm.NewProc("waveOutReset")
	procWaveOutUnprepare = winmm.NewProc("waveOutUnprepareHeader")
	procWaveOutClose     = winmm.NewProc("waveOutClose")
)

// waveFormat is WAVEFORMATEX (18 bytes, packed); Go pads the tail, which is harmless.
type waveFormat struct {
	tag, channels   uint16
	rate, byteRate  uint32
	align, bits, cb uint16
}

type waveHdr struct {
	data      uintptr
	length    uint32
	recorded  uint32
	user      uintptr
	flags     uint32
	loops     uint32
	next, res uintptr
}

// PlayPCM plays 16-bit samples on the default device and returns when they
// are over or stop closes.
func PlayPCM(pcm []int16, rate, channels int, stop <-chan struct{}) {
	if len(pcm) == 0 {
		return
	}
	align := uint16(channels * 2)
	wf := waveFormat{tag: 1, channels: uint16(channels), rate: uint32(rate), byteRate: uint32(rate) * uint32(align), align: align, bits: 16}
	var h uintptr
	const waveMapper = 0xFFFFFFFF
	if r, _, _ := procWaveOutOpen.Call(uintptr(unsafe.Pointer(&h)), waveMapper, uintptr(unsafe.Pointer(&wf)), 0, 0, 0); r != 0 {
		log.Printf("waveOutOpen: %d", r)
		return
	}
	// winmm keeps using both after the call returns: pin them until it is done
	hdr := &waveHdr{length: uint32(len(pcm) * 2)}
	var pin runtime.Pinner
	pin.Pin(hdr)
	pin.Pin(&pcm[0])
	defer pin.Unpin()
	hdr.data = uintptr(unsafe.Pointer(&pcm[0]))
	size := unsafe.Sizeof(*hdr)
	procWaveOutPrepare.Call(h, uintptr(unsafe.Pointer(hdr)), size)
	procWaveOutWrite.Call(h, uintptr(unsafe.Pointer(hdr)), size)
	dur := time.Duration(len(pcm)/channels) * time.Second / time.Duration(rate)
	select {
	case <-stop:
	case <-time.After(dur + 250*time.Millisecond):
	}
	procWaveOutReset.Call(h)
	procWaveOutUnprepare.Call(h, uintptr(unsafe.Pointer(hdr)), size)
	procWaveOutClose.Call(h)
}
