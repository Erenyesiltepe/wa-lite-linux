package audio

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"wa-lite/internal/platform/win32"
)

// Decodes every Opus file the app has downloaded.
func TestDecodeStoredClips(t *testing.T) {
	base, _ := os.UserConfigDir()
	dir := filepath.Join(base, "wa-lite", "media")
	files, _ := filepath.Glob(filepath.Join(dir, "*.ogg"))
	more, _ := filepath.Glob(filepath.Join(dir, "stickercache", "*.ogg"))
	files = append(files, more...)
	if len(files) == 0 {
		t.Skip("no clips on disk")
	}
	for _, f := range files {
		b, _ := os.ReadFile(f)
		pcm, ch, err := decode(b)
		if err != nil {
			t.Errorf("%s: %v", filepath.Base(f), err)
			continue
		}
		got, want := len(pcm)/ch/rate, Seconds(b)
		if got < want-1 || got > want+1 {
			t.Errorf("%s: decoded %d s, header says %d s", filepath.Base(f), got, want)
		}
	}
}

func TestDecodeGarbage(t *testing.T) {
	if _, _, err := decode([]byte("OggS not really")); err == nil {
		t.Error("garbage decoded")
	}
}

func TestPlayStops(t *testing.T) {
	stop := make(chan struct{})
	close(stop)
	start := time.Now()
	win32.PlayPCM(make([]int16, 10*rate), rate, 1, stop) // silence
	if time.Since(start) > 3*time.Second {
		t.Error("did not stop")
	}
	win32.PlayPCM(make([]int16, rate/5), rate, 1, nil)
}

func TestStopEndsClip(t *testing.T) {
	base, _ := os.UserConfigDir()
	dir := filepath.Join(base, "wa-lite", "media", "stickercache")
	files, _ := filepath.Glob(filepath.Join(dir, "*.ogg"))
	if len(files) == 0 {
		t.Skip("no clips on disk")
	}
	done := make(chan struct{})
	if err := PlayOpus(files[0], func() { close(done) }); err != nil {
		t.Fatal(err)
	}
	Stop() // at once, so it is not heard
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Error("still playing after Stop")
	}
	Stop() // nothing playing: no panic
}
