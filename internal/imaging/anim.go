package imaging

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"time"

	"golang.org/x/image/draw"
)

// Anim steps through an animated WebP one frame at a time. Only the canvas is
// kept, never the decoded frames: a 100-frame sticker would take ~15 MB.
type Anim struct {
	frames []animFrame
	canvas *image.RGBA
	next   int
	wipe   image.Rectangle // area to clear before the next frame
}

type animFrame struct {
	rect  image.Rectangle
	dur   time.Duration
	blend bool // draw over the canvas instead of replacing the area
	clear bool // clear the area afterwards
	data  []byte
}

// ErrStatic reports a WebP that does not move.
var ErrStatic = errors.New("not animated")

// OpenAnim reads the frame list of an animated WebP. b must stay unchanged.
func OpenAnim(b []byte) (*Anim, error) {
	if len(b) < 30 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WEBP" {
		return nil, errors.New("not webp")
	}
	a := &Anim{}
	var w, h int
	le := binary.LittleEndian
	for p := 12; p+8 <= len(b); {
		n, body := int(le.Uint32(b[p+4:])), p+8
		if n < 0 || body+n > len(b) {
			break
		}
		c := b[body : body+n]
		switch string(b[p : p+4]) {
		case "VP8X":
			if n >= 10 {
				w, h = int(u24(c[4:]))+1, int(u24(c[7:]))+1
			}
		case "ANMF":
			if n < 24 {
				return nil, errors.New("bad frame")
			}
			x, y := int(u24(c))*2, int(u24(c[3:]))*2
			r := image.Rect(x, y, x+int(u24(c[6:]))+1, y+int(u24(c[9:]))+1)
			d := time.Duration(u24(c[12:])) * time.Millisecond
			if d < 20*time.Millisecond { // browsers do the same with "as fast as possible"
				d = 100 * time.Millisecond
			}
			a.frames = append(a.frames, animFrame{rect: r, dur: d, blend: c[15]&2 == 0, clear: c[15]&1 != 0, data: c[16:]})
		}
		p = body + n + n&1
	}
	if len(a.frames) < 2 {
		return nil, ErrStatic
	}
	if w <= 0 || h <= 0 || w > 2048 || h > 2048 {
		return nil, errors.New("bad canvas size")
	}
	a.canvas = image.NewRGBA(image.Rect(0, 0, w, h))
	return a, nil
}

// Next draws the next frame and returns the canvas (valid until the following
// call), how long to show it, and whether it was the last one of a round.
func (a *Anim) Next() (img *image.RGBA, show time.Duration, last bool, err error) {
	if a.next == 0 {
		clear(a.canvas.Pix)
	} else if !a.wipe.Empty() {
		draw.Draw(a.canvas, a.wipe, image.Transparent, image.Point{}, draw.Src)
	}
	f := a.frames[a.next]
	m, err := decodeFrame(f.data, f.rect.Dx(), f.rect.Dy())
	if err != nil {
		return nil, 0, false, err
	}
	a.paint(m, f)
	a.wipe = image.Rectangle{}
	if f.clear {
		a.wipe = f.rect
	}
	a.next = (a.next + 1) % len(a.frames)
	return a.canvas, f.dur, a.next == 0, nil
}

// paint puts a decoded frame on the canvas. Lossy frames with alpha have no
// fast path in image/draw, so they are converted here.
func (a *Anim) paint(m image.Image, f animFrame) {
	op := draw.Src
	if f.blend {
		op = draw.Over
	}
	src, ok := m.(*image.NYCbCrA)
	if !ok {
		draw.Draw(a.canvas, f.rect, m, m.Bounds().Min, op)
		return
	}
	sb := src.Bounds()
	r := f.rect.Intersect(a.canvas.Rect).Intersect(image.Rectangle{Min: f.rect.Min, Max: f.rect.Min.Add(sb.Size())})
	for y := r.Min.Y; y < r.Max.Y; y++ {
		sy := sb.Min.Y + y - f.rect.Min.Y
		d := a.canvas.Pix[a.canvas.PixOffset(r.Min.X, y):]
		for x := r.Min.X; x < r.Max.X; x, d = x+1, d[4:] {
			sx := sb.Min.X + x - f.rect.Min.X
			al := uint32(src.A[src.AOffset(sx, sy)])
			if al == 0 {
				if !f.blend {
					d[0], d[1], d[2], d[3] = 0, 0, 0, 0
				}
				continue
			}
			ci := src.COffset(sx, sy)
			cr, cg, cb := color.YCbCrToRGB(src.Y[src.YOffset(sx, sy)], src.Cb[ci], src.Cr[ci])
			if al == 255 {
				d[0], d[1], d[2], d[3] = cr, cg, cb, 255
				continue
			}
			inv := uint32(0)
			if f.blend {
				inv = 255 - al
			}
			d[0] = uint8((uint32(cr)*al + uint32(d[0])*inv + 127) / 255)
			d[1] = uint8((uint32(cg)*al + uint32(d[1])*inv + 127) / 255)
			d[2] = uint8((uint32(cb)*al + uint32(d[2])*inv + 127) / 255)
			d[3] = uint8(al + (uint32(d[3])*inv+127)/255)
		}
	}
}

// IsAnimated reports whether a WebP has an animation header, without reading
// its frames.
func IsAnimated(b []byte) bool { return bytes.Contains(b[:min(len(b), 64)], []byte("ANIM")) }
