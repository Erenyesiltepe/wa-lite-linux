package ui

import (
	"image"
	"os"
	"runtime"
	"sync"
	"time"

	"gioui.org/op/paint"
	"golang.org/x/image/draw"

	"wa-lite/internal/imaging"
)

// Animated stickers play when they come into view, for a few rounds, and again
// on a click. Frames are decoded one by one off the UI goroutine and thrown
// away, so a sticker costs about its file size while it plays and nothing
// after that; an idle window stays at 0% CPU.
const (
	animMax    = 6 // playing at once; further ones stay still
	animRounds = 2
	animMin    = 3 * time.Second // short loops go round more often
	animCap    = 8 * time.Second
	animBeat   = 60 * time.Millisecond
)

type anims struct {
	mu      sync.Mutex
	m       map[string]*animSticker
	frame   int // UI frame counter
	running int
	asked   bool // a redraw is on its way
	inv     func()
	focused func() bool
}

type animSticker struct {
	cur     paint.ImageOp
	ok      bool // cur holds a frame of a running animation
	running bool
	loud    bool // its sound is on
	static  bool // a still sticker: nothing to play
	drawn   int  // UI frame it was last drawn in
}

func newAnims(inv func(), focused func() bool) *anims {
	return &anims{m: map[string]*animSticker{}, inv: inv, focused: focused}
}

func (a *anims) nextFrame() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.frame++
	if a.frame%600 != 0 {
		return
	}
	for k, st := range a.m { // forget the ones that scrolled away long ago
		if !st.running && a.frame-st.drawn > 600 {
			delete(a.m, k)
		}
	}
}

// get returns the current frame of a sticker while it plays. auto starts it
// when it has just come into view; play starts it now; loud keeps it going while
// its sound is on. path may download.
func (a *anims) get(key string, box int, auto, play, loud bool, path func() (string, error)) (paint.ImageOp, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	st := a.m[key]
	if st == nil {
		st = &animSticker{drawn: -10}
		a.m[key] = st
	}
	appeared := a.frame-st.drawn > 1
	st.drawn, st.loud = a.frame, loud
	if (play || auto && appeared) && !st.running && !st.static && a.running < animMax {
		st.running = true
		a.running++
		go a.play(st, box, path)
	}
	return st.cur, st.ok
}

// redraw asks for one frame on behalf of every sticker that changes on this
// beat; their goroutines wake up within a few milliseconds of each other.
func (a *anims) redraw() {
	a.mu.Lock()
	asked := a.asked
	a.asked = true
	a.mu.Unlock()
	if !asked {
		time.AfterFunc(6*time.Millisecond, func() {
			a.mu.Lock()
			a.asked = false
			a.mu.Unlock()
			a.inv()
		})
	}
}

func (a *anims) play(st *animSticker, box int, path func() (string, error)) {
	static := false
	defer func() {
		a.mu.Lock()
		moved := st.ok
		st.ok, st.running, st.cur = false, false, paint.ImageOp{}
		st.static = st.static || static
		a.running--
		idle := a.running == 0
		a.mu.Unlock()
		if idle && moved {
			runtime.GC() // the decoded frames are garbage now; do not sit on them
		}
		if moved {
			a.inv() // back to the still picture
		}
	}()
	p, err := path()
	if err != nil {
		return
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	an, err := imaging.OpenAnim(b)
	if err != nil {
		static = true
		return
	}
	var (
		dst    [3]*image.RGBA // reused in turn: the GPU has long copied the one from three frames ago
		scaler draw.Scaler
		start  = time.Now()
		due    = start
		rounds int
		loud   bool
		shown  time.Time // beat of the last frame on screen
	)
	for i := 0; ; {
		img, show, last, err := an.Next()
		if err != nil {
			static = i == 0
			return
		}
		at := due // when this frame belongs on screen
		due = due.Add(show)
		if last {
			rounds++
		}
		// Every sticker changes frames on the same beat, so any number of them
		// costs one redraw per beat. Frames that fall between beats are skipped.
		if beat := at.Truncate(animBeat); i == 0 || !beat.Equal(shown) {
			shown = beat
			if scaler == nil {
				sz := img.Rect.Size()
				k := min(float64(box)/float64(sz.X), float64(box)/float64(sz.Y), 1)
				w, h := max(int(float64(sz.X)*k+.5), 1), max(int(float64(sz.Y)*k+.5), 1)
				for j := range dst {
					dst[j] = image.NewRGBA(image.Rect(0, 0, w, h))
				}
				scaler = draw.BiLinear.NewScaler(w, h, sz.X, sz.Y)
			}
			d := dst[i%len(dst)]
			i++
			scaler.Scale(d, d.Rect, img, img.Rect, draw.Src, nil)
			op := paint.NewImageOp(d)
			if wait := time.Until(beat.Add(animBeat)); wait > 0 {
				time.Sleep(wait)
			} else if wait < -time.Second { // the PC was asleep or busy: do not race to catch up
				due = time.Now()
			}

			a.mu.Lock()
			visible := a.frame-st.drawn <= 2
			loud = st.loud
			st.cur, st.ok = op, true
			a.mu.Unlock()
			if !visible || !a.focused() {
				return
			}
			a.redraw()
		}
		if loud {
			continue // the clip has an end of its own
		}
		if el := time.Since(start); last && rounds >= animRounds && el >= animMin || el > animCap {
			return
		}
	}
}
