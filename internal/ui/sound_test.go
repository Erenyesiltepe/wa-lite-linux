package ui

import (
	"image"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"

	core "wa-lite/internal/app"
)

// The speaker sits on the sticker but is a button of its own: a click on it
// must not also reach the sticker, which would start the sound it just stopped.
func TestSoundSwitchIsSeparate(t *testing.T) {
	u := New(core.New(func() {}), func() {})
	var pic, snd widget.Clickable
	var r input.Router
	var ops op.Ops
	box := image.Pt(150, 150)
	var pics, snds int
	frame := func() {
		ops.Reset()
		gtx := layout.Context{Ops: &ops, Source: r.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Constraints{Max: image.Pt(400, 400)}}
		for pic.Clicked(gtx) {
			pics++
		}
		for snd.Clicked(gtx) {
			snds++
		}
		layout.Stack{Alignment: layout.NE}.Layout(gtx,
			layout.Stacked(func(gtx C) D { return pic.Layout(gtx, func(gtx C) D { return D{Size: box} }) }),
			layout.Expanded(func(gtx C) D {
				return layout.SW.Layout(gtx, func(gtx C) D { return u.soundSwitch(gtx, &snd, false) })
			}))
		r.Frame(&ops)
	}
	click := func(x, y float32) {
		for _, k := range []pointer.Kind{pointer.Press, pointer.Release} {
			b := pointer.ButtonPrimary
			if k == pointer.Release {
				b = 0
			}
			r.Queue(pointer.Event{Kind: k, Source: pointer.Mouse, Buttons: b, Position: f32.Pt(x, y)})
			frame()
		}
		frame()
	}
	frame()
	click(15, 135) // the speaker, lower left
	if snds != 1 || pics != 0 {
		t.Errorf("speaker: switch %d, sticker %d clicks; want 1, 0", snds, pics)
	}
	click(100, 50)
	if snds != 1 || pics != 1 {
		t.Errorf("sticker: switch %d, sticker %d clicks; want 1, 1", snds, pics)
	}
}
