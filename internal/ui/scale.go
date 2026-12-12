package ui

import (
	"image"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gioui.org/unit"

	core "wa-lite/internal/app"
)

// The whole interface is drawn at a scale that grows with the window, so a
// full-screen window shows larger text instead of more empty space. Ctrl+plus,
// Ctrl+minus and Ctrl+0 adjust it on top; the choice is remembered.
const (
	zoomMin, zoomMax = 0.7, 1.6
	columnMax        = 1080 // dp: the conversation is never wider than this
)

func zoomFile() string { return filepath.Join(core.DataDir(), "zoom") }

func loadZoom() float32 {
	b, _ := os.ReadFile(zoomFile())
	z, err := strconv.ParseFloat(strings.TrimSpace(string(b)), 32)
	if err != nil || z < zoomMin || z > zoomMax {
		return 1
	}
	return float32(z)
}

func (u *UI) setZoom(z float32) {
	z = min(max(z, zoomMin), zoomMax)
	if z == u.zoom {
		return
	}
	u.zoom = z
	os.WriteFile(zoomFile(), []byte(strconv.FormatFloat(float64(z), 'f', 2, 32)), 0o600)
	u.a.ShowToast("Boyut %" + strconv.Itoa(int(z*100+0.5)))
}

// autoScale picks the scale for a window width in dp: 1.15 for a normal
// window, up to 1.5 for a wide one. It moves in steps, so resizing does not
// re-wrap text and re-scale pictures on every pixel.
func autoScale(widthDp float32) float32 {
	s := 1.15 + (widthDp-1200)/(2400-1200)*0.35
	s = min(max(s, 1.05), 1.5)
	return float32(int(s*20+0.5)) / 20
}

func (u *UI) scaled(gtx C) C {
	s := autoScale(float32(gtx.Constraints.Max.X)/gtx.Metric.PxPerDp) * u.zoom
	gtx.Metric = unit.Metric{PxPerDp: gtx.Metric.PxPerDp * s, PxPerSp: gtx.Metric.PxPerSp * s}
	return gtx
}

// gutter is the space left and right of the conversation column.
func gutter(gtx C, width int) unit.Dp {
	return unit.Dp(float32(max(width-gtx.Dp(columnMax), 0)) / 2 / gtx.Metric.PxPerDp)
}

// sidebarWidth gives the chat list a quarter of the window, within limits.
func sidebarWidth(gtx C, size image.Point) int {
	return min(max(size.X*25/100, gtx.Dp(290)), gtx.Dp(390))
}
