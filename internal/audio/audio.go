// Package audio plays short Opus clips (the sound of a sticker) through the
// default output device.
package audio

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"

	"github.com/kazzmir/opus-go/ogg"
	"github.com/kazzmir/opus-go/opus"

	"wa-lite/internal/platform/win32"
)

const (
	rate   = 48000 // Opus always decodes to 48 kHz
	maxSec = 60
)

var (
	mu   sync.Mutex
	stop chan struct{} // closes to end the clip that is playing
)

// PlayOpus starts playing an Ogg Opus file and returns; done runs when it is
// over or cut off. A clip that is still playing is cut off.
func PlayOpus(path string, done func()) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	pcm, ch, err := decode(b)
	if err != nil {
		return err
	}
	mu.Lock()
	defer mu.Unlock()
	if stop != nil {
		close(stop)
	}
	end := make(chan struct{})
	stop = end
	go func() {
		win32.PlayPCM(pcm, rate, ch, end)
		done()
	}()
	return nil
}

// Stop ends the clip that is playing, if any.
func Stop() {
	mu.Lock()
	defer mu.Unlock()
	if stop != nil {
		close(stop)
		stop = nil
	}
}

// decode turns an Ogg Opus file into 16-bit samples. The file comes from
// whoever sent it, so a decoder panic is an error, not a crash.
func decode(b []byte) (pcm []int16, channels int, err error) {
	defer func() {
		if r := recover(); r != nil {
			pcm, err = nil, fmt.Errorf("opus: %v", r)
		}
	}()
	r, err := ogg.NewOpusReader(bytes.NewReader(b))
	if err != nil {
		return nil, 0, err
	}
	channels = int(r.Head.Channels)
	if channels < 1 || channels > 2 {
		return nil, 0, errors.New("opus: unsupported channel count")
	}
	dec, err := opus.NewDecoderFromHead(r.Head)
	if err != nil {
		return nil, 0, err
	}
	for len(pcm) < maxSec*rate*channels {
		pkt, err := r.ReadAudioPacket()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if len(pcm) > 0 {
				break // cut short: play what is there
			}
			return nil, 0, err
		}
		s, n, err := dec.DecodePacket(pkt, nil)
		if err != nil {
			return nil, 0, err
		}
		pcm = append(pcm, s[:n*channels]...)
	}
	if len(pcm) == 0 {
		return nil, 0, errors.New("opus: no audio")
	}
	return pcm, channels, nil
}

// Seconds is the length of an Ogg Opus file, at least 1.
func Seconds(b []byte) int {
	i := bytes.LastIndex(b, []byte("OggS")) // the last page carries the sample count
	if i < 0 || i+14 > len(b) {
		return 1
	}
	var n uint64
	for k := 7; k >= 0; k-- {
		n = n<<8 | uint64(b[i+6+k])
	}
	return int(min(max(n/rate, 1), maxSec))
}
