package imaging

import (
	"image"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/image/draw"
)

// animated returns the animated stickers the app has on disk.
func animated(t testing.TB) [][]byte {
	files, _ := filepath.Glob(filepath.Join(os.Getenv("APPDATA"), "wa-lite", "media", "*", "*.webp"))
	var out [][]byte
	for _, f := range files {
		if b, err := os.ReadFile(f); err == nil && IsAnimated(b) {
			out = append(out, b)
		}
	}
	if len(out) == 0 {
		t.Skip("no animated stickers on disk")
	}
	return out
}

func TestAnimPlaysThrough(t *testing.T) {
	for i, b := range animated(t) {
		a, err := OpenAnim(b)
		if err == ErrStatic {
			continue
		}
		if err != nil {
			t.Errorf("#%d: %v", i, err)
			continue
		}
		seen := false
		for n := 0; ; n++ {
			img, d, last, err := a.Next()
			if err != nil || d <= 0 {
				t.Errorf("#%d frame %d: %v (%v)", i, n, err, d)
				break
			}
			for p := 3; p < len(img.Pix) && !seen; p += 4 {
				seen = img.Pix[p] > 0
			}
			if last {
				break
			}
		}
		if !seen {
			t.Errorf("#%d: every frame is empty", i)
		}
	}
}

func BenchmarkAnimFrame(b *testing.B) {
	a, err := OpenAnim(animated(b)[0])
	if err != nil {
		b.Skip(err)
	}
	dst := image.NewRGBA(image.Rect(0, 0, 260, 260))
	sc := draw.BiLinear.NewScaler(260, 260, a.canvas.Rect.Dx(), a.canvas.Rect.Dy())
	b.ReportAllocs()
	for b.Loop() {
		img, _, _, err := a.Next()
		if err != nil {
			b.Fatal(err)
		}
		sc.Scale(dst, dst.Rect, img, img.Rect, draw.Src, nil)
	}
}
