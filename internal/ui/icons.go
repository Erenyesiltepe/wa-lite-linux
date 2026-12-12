package ui

import (
	"image"
	"image/color"
	"reflect"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// Thin stroked icons drawn from paths, so they stay crisp at any scale.
// Coordinates are fractions of the icon size.

type iconFn func(p *clip.Path, s float32)

func pt(x, y float32) f32.Point { return f32.Pt(x, y) }

// iconKey names one rendering of an icon. Icons are recorded once into their
// own op list and replayed: a stroked path is turned into triangles on the CPU,
// and doing that for every tick and button on every frame was the app's
// biggest cost. A stable op list also lets the GPU reuse its cached path.
type iconKey struct {
	fn     uintptr
	px, lw int
	col    color.NRGBA
	stroke bool
}

var iconOps = map[iconKey]op.CallOp{}

func cachedIcon(gtx layout.Context, size unit.Dp, col color.NRGBA, draw iconFn, stroke bool) layout.Dimensions {
	s := gtx.Dp(size)
	k := iconKey{fn: reflect.ValueOf(draw).Pointer(), px: s, lw: gtx.Dp(1.5), col: col, stroke: stroke}
	call, ok := iconOps[k]
	if !ok {
		if len(iconOps) > 512 { // colours that were only passing through an animation
			clear(iconOps)
		}
		o := new(op.Ops)
		m := op.Record(o)
		var p clip.Path
		p.Begin(o)
		draw(&p, float32(s))
		if stroke {
			paint.FillShape(o, col, clip.Stroke{Path: p.End(), Width: float32(k.lw)}.Op())
		} else {
			paint.FillShape(o, col, clip.Outline{Path: p.End()}.Op())
		}
		call = m.Stop()
		iconOps[k] = call
	}
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: image.Pt(s, s)}
}

func strokeIcon(gtx layout.Context, size unit.Dp, col color.NRGBA, draw iconFn) layout.Dimensions {
	return cachedIcon(gtx, size, col, draw, true)
}

func fillIcon(gtx layout.Context, size unit.Dp, col color.NRGBA, draw iconFn) layout.Dimensions {
	return cachedIcon(gtx, size, col, draw, false)
}

var (
	icSidebar iconFn = func(p *clip.Path, s float32) {
		p.MoveTo(pt(.18*s, .24*s))
		p.LineTo(pt(.82*s, .24*s))
		p.LineTo(pt(.82*s, .76*s))
		p.LineTo(pt(.18*s, .76*s))
		p.Close()
		p.MoveTo(pt(.4*s, .24*s))
		p.LineTo(pt(.4*s, .76*s))
	}
	icPin iconFn = func(p *clip.Path, s float32) {
		p.MoveTo(pt(.38*s, .18*s))
		p.LineTo(pt(.66*s, .18*s))
		p.MoveTo(pt(.44*s, .18*s))
		p.LineTo(pt(.42*s, .46*s))
		p.LineTo(pt(.3*s, .58*s))
		p.LineTo(pt(.7*s, .58*s))
		p.LineTo(pt(.58*s, .46*s))
		p.LineTo(pt(.56*s, .18*s))
		p.MoveTo(pt(.5*s, .58*s))
		p.LineTo(pt(.5*s, .84*s))
	}
	icArchive iconFn = func(p *clip.Path, s float32) {
		p.MoveTo(pt(.16*s, .24*s))
		p.LineTo(pt(.84*s, .24*s))
		p.LineTo(pt(.84*s, .4*s))
		p.LineTo(pt(.16*s, .4*s))
		p.Close()
		p.MoveTo(pt(.22*s, .4*s))
		p.LineTo(pt(.22*s, .78*s))
		p.LineTo(pt(.78*s, .78*s))
		p.LineTo(pt(.78*s, .4*s))
		p.MoveTo(pt(.42*s, .54*s))
		p.LineTo(pt(.58*s, .54*s))
	}
	icBack iconFn = func(p *clip.Path, s float32) {
		p.MoveTo(pt(.6*s, .24*s))
		p.LineTo(pt(.34*s, .5*s))
		p.LineTo(pt(.6*s, .76*s))
	}
	icSticker iconFn = func(p *clip.Path, s float32) {
		p.MoveTo(pt(.2*s, .2*s))
		p.LineTo(pt(.8*s, .2*s))
		p.LineTo(pt(.8*s, .56*s))
		p.LineTo(pt(.56*s, .8*s))
		p.LineTo(pt(.2*s, .8*s))
		p.Close()
		p.MoveTo(pt(.8*s, .56*s))
		p.LineTo(pt(.62*s, .56*s))
		p.LineTo(pt(.56*s, .62*s))
		p.LineTo(pt(.56*s, .8*s))
		p.MoveTo(pt(.36*s, .4*s))
		p.LineTo(pt(.36*s, .44*s))
		p.MoveTo(pt(.62*s, .4*s))
		p.LineTo(pt(.62*s, .44*s))
	}
	icSmile iconFn = func(p *clip.Path, s float32) {
		p.MoveTo(pt(.5*s, .16*s))
		p.CubeTo(pt(.69*s, .16*s), pt(.84*s, .31*s), pt(.84*s, .5*s))
		p.CubeTo(pt(.84*s, .69*s), pt(.69*s, .84*s), pt(.5*s, .84*s))
		p.CubeTo(pt(.31*s, .84*s), pt(.16*s, .69*s), pt(.16*s, .5*s))
		p.CubeTo(pt(.16*s, .31*s), pt(.31*s, .16*s), pt(.5*s, .16*s))
		p.Close()
		p.MoveTo(pt(.35*s, .58*s))
		p.CubeTo(pt(.42*s, .7*s), pt(.58*s, .7*s), pt(.65*s, .58*s))
		p.MoveTo(pt(.4*s, .38*s))
		p.LineTo(pt(.4*s, .44*s))
		p.MoveTo(pt(.6*s, .38*s))
		p.LineTo(pt(.6*s, .44*s))
	}
	icTrash iconFn = func(p *clip.Path, s float32) {
		p.MoveTo(pt(.2*s, .28*s))
		p.LineTo(pt(.8*s, .28*s))
		p.MoveTo(pt(.4*s, .28*s))
		p.LineTo(pt(.42*s, .17*s))
		p.LineTo(pt(.58*s, .17*s))
		p.LineTo(pt(.6*s, .28*s))
		p.MoveTo(pt(.27*s, .28*s))
		p.LineTo(pt(.32*s, .83*s))
		p.LineTo(pt(.68*s, .83*s))
		p.LineTo(pt(.73*s, .28*s))
		p.MoveTo(pt(.43*s, .42*s))
		p.LineTo(pt(.44*s, .68*s))
		p.MoveTo(pt(.57*s, .42*s))
		p.LineTo(pt(.56*s, .68*s))
	}
	icCopy iconFn = func(p *clip.Path, s float32) {
		p.MoveTo(pt(.36*s, .34*s))
		p.LineTo(pt(.82*s, .34*s))
		p.LineTo(pt(.82*s, .82*s))
		p.LineTo(pt(.36*s, .82*s))
		p.Close()
		p.MoveTo(pt(.64*s, .34*s))
		p.LineTo(pt(.64*s, .18*s))
		p.LineTo(pt(.18*s, .18*s))
		p.LineTo(pt(.18*s, .66*s))
		p.LineTo(pt(.36*s, .66*s))
	}
	icSound iconFn = func(p *clip.Path, s float32) {
		p.MoveTo(pt(.16*s, .4*s))
		p.LineTo(pt(.3*s, .4*s))
		p.LineTo(pt(.5*s, .22*s))
		p.LineTo(pt(.5*s, .78*s))
		p.LineTo(pt(.3*s, .6*s))
		p.LineTo(pt(.16*s, .6*s))
		p.Close()
		p.MoveTo(pt(.64*s, .38*s))
		p.CubeTo(pt(.72*s, .45*s), pt(.72*s, .55*s), pt(.64*s, .62*s))
		p.MoveTo(pt(.75*s, .27*s))
		p.CubeTo(pt(.9*s, .4*s), pt(.9*s, .6*s), pt(.75*s, .73*s))
	}
	icMute iconFn = func(p *clip.Path, s float32) {
		p.MoveTo(pt(.16*s, .4*s))
		p.LineTo(pt(.3*s, .4*s))
		p.LineTo(pt(.5*s, .22*s))
		p.LineTo(pt(.5*s, .78*s))
		p.LineTo(pt(.3*s, .6*s))
		p.LineTo(pt(.16*s, .6*s))
		p.Close()
		p.MoveTo(pt(.64*s, .39*s))
		p.LineTo(pt(.86*s, .61*s))
		p.MoveTo(pt(.86*s, .39*s))
		p.LineTo(pt(.64*s, .61*s))
	}
	icReply iconFn = func(p *clip.Path, s float32) {
		p.MoveTo(pt(.42*s, .26*s))
		p.LineTo(pt(.2*s, .48*s))
		p.LineTo(pt(.42*s, .7*s))
		p.MoveTo(pt(.2*s, .48*s))
		p.LineTo(pt(.6*s, .48*s))
		p.CubeTo(pt(.8*s, .48*s), pt(.82*s, .6*s), pt(.82*s, .78*s))
	}
	icSend iconFn = func(p *clip.Path, s float32) { // paper plane pointing right
		p.MoveTo(pt(.18*s, .2*s))
		p.LineTo(pt(.84*s, .5*s))
		p.LineTo(pt(.18*s, .8*s))
		p.LineTo(pt(.28*s, .5*s))
		p.Close()
		p.MoveTo(pt(.28*s, .5*s))
		p.LineTo(pt(.52*s, .5*s))
	}
	icPlus iconFn = func(p *clip.Path, s float32) {
		p.MoveTo(pt(.22*s, .5*s))
		p.LineTo(pt(.78*s, .5*s))
		p.MoveTo(pt(.5*s, .22*s))
		p.LineTo(pt(.5*s, .78*s))
	}
	icClose iconFn = func(p *clip.Path, s float32) {
		p.MoveTo(pt(.28*s, .28*s))
		p.LineTo(pt(.72*s, .72*s))
		p.MoveTo(pt(.72*s, .28*s))
		p.LineTo(pt(.28*s, .72*s))
	}
	icDownload iconFn = func(p *clip.Path, s float32) {
		p.MoveTo(pt(.5*s, .18*s))
		p.LineTo(pt(.5*s, .64*s))
		p.MoveTo(pt(.3*s, .45*s))
		p.LineTo(pt(.5*s, .65*s))
		p.LineTo(pt(.7*s, .45*s))
		p.MoveTo(pt(.2*s, .82*s))
		p.LineTo(pt(.8*s, .82*s))
	}
	icFile iconFn = func(p *clip.Path, s float32) {
		p.MoveTo(pt(.28*s, .14*s))
		p.LineTo(pt(.58*s, .14*s))
		p.LineTo(pt(.74*s, .3*s))
		p.LineTo(pt(.74*s, .86*s))
		p.LineTo(pt(.28*s, .86*s))
		p.Close()
		p.MoveTo(pt(.57*s, .15*s))
		p.LineTo(pt(.57*s, .31*s))
		p.LineTo(pt(.73*s, .31*s))
	}
	icPlay iconFn = func(p *clip.Path, s float32) {
		p.MoveTo(pt(.36*s, .26*s))
		p.LineTo(pt(.74*s, .5*s))
		p.LineTo(pt(.36*s, .74*s))
		p.Close()
	}
	icSearch iconFn = func(p *clip.Path, s float32) {
		c, r := pt(.44*s, .44*s), .24*s
		p.MoveTo(pt(c.X+r, c.Y))
		p.ArcTo(c, c, 6.2831)
		p.MoveTo(pt(.62*s, .62*s))
		p.LineTo(pt(.8*s, .8*s))
	}
	icCheck iconFn = func(p *clip.Path, s float32) {
		p.MoveTo(pt(.2*s, .54*s))
		p.LineTo(pt(.4*s, .74*s))
		p.LineTo(pt(.8*s, .3*s))
	}
	icCheck2 iconFn = func(p *clip.Path, s float32) {
		p.MoveTo(pt(.06*s, .54*s))
		p.LineTo(pt(.26*s, .74*s))
		p.LineTo(pt(.64*s, .3*s))
		p.MoveTo(pt(.44*s, .66*s))
		p.LineTo(pt(.52*s, .74*s))
		p.LineTo(pt(.92*s, .3*s))
	}
	icExternal iconFn = func(p *clip.Path, s float32) {
		p.MoveTo(pt(.44*s, .22*s))
		p.LineTo(pt(.22*s, .22*s))
		p.LineTo(pt(.22*s, .78*s))
		p.LineTo(pt(.78*s, .78*s))
		p.LineTo(pt(.78*s, .56*s))
		p.MoveTo(pt(.56*s, .22*s))
		p.LineTo(pt(.78*s, .22*s))
		p.LineTo(pt(.78*s, .44*s))
		p.MoveTo(pt(.78*s, .22*s))
		p.LineTo(pt(.48*s, .52*s))
	}
)
