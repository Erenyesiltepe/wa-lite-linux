package win32

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
)

// TrayFlag on the command line starts wa-lite hidden in the notification area;
// the autostart entry passes it so signing in opens no window.
const TrayFlag = "--tray"

// IconSource returns PNG bytes of the app icon at the smallest size >= px.
type IconSource func(px int) (png []byte, size int)

// Clip is what Ctrl+V found on the clipboard.
type Clip struct {
	Files []string // copied files
	PNG   []byte   // an image, re-encoded as PNG
	Text  string
}

// dotImage is the app icon with a red dot in its lower right corner.
func dotImage(src IconSource) *image.NRGBA {
	b, _ := src(32)
	base, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return nil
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
	return img
}
