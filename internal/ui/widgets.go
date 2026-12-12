package ui

import (
	"image"
	"image/color"
	"strings"
	"unicode"
	"unicode/utf8"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

type (
	C = layout.Context
	D = layout.Dimensions
)

func fillRR(gtx C, sz image.Point, col color.NRGBA, radius unit.Dp) {
	defer clip.UniformRRect(image.Rectangle{Max: sz}, gtx.Dp(radius)).Push(gtx.Ops).Pop()
	paint.Fill(gtx.Ops, col)
}

func fillRect(gtx C, sz image.Point, col color.NRGBA) {
	paint.FillShape(gtx.Ops, col, clip.Rect{Max: sz}.Op())
}

func withBg(gtx C, col color.NRGBA, radius unit.Dp, w layout.Widget) D {
	return layout.Background{}.Layout(gtx, func(gtx C) D {
		fillRR(gtx, gtx.Constraints.Min, col, radius)
		return D{Size: gtx.Constraints.Min}
	}, w)
}

// surface is a rounded box with a hairline border. The border is the line
// colour filled under a 1px-inset fill of bg: two cheap fills instead of a
// stroke, which Gio expands into triangles on the CPU every frame.
func surface(gtx C, bg, line color.NRGBA, radius unit.Dp, w layout.Widget) D {
	return layout.Background{}.Layout(gtx, func(gtx C) D {
		ringRR(gtx, gtx.Constraints.Min, bg, line, gtx.Dp(radius))
		return D{Size: gtx.Constraints.Min}
	}, w)
}

// ringRR fills a rounded rectangle with a 1px border.
func ringRR(gtx C, sz image.Point, bg, line color.NRGBA, r int) {
	b := gtx.Dp(1)
	paint.FillShape(gtx.Ops, line, clip.UniformRRect(image.Rectangle{Max: sz}, r).Op(gtx.Ops))
	inner := image.Rectangle{Min: image.Pt(b, b), Max: sz.Sub(image.Pt(b, b))}
	if inner.Empty() {
		return
	}
	paint.FillShape(gtx.Ops, bg, clip.UniformRRect(inner, max(r-b, 0)).Op(gtx.Ops))
}

func hline(gtx C) D {
	sz := image.Pt(gtx.Constraints.Max.X, gtx.Dp(1))
	fillRect(gtx, sz, colBorder)
	return D{Size: sz}
}

func vline(gtx C) D {
	sz := image.Pt(gtx.Dp(1), gtx.Constraints.Max.Y)
	fillRect(gtx, sz, colBorder)
	return D{Size: sz}
}

func dot(gtx C, col color.NRGBA, d unit.Dp) D {
	s := gtx.Dp(d)
	sz := image.Pt(s, s)
	defer clip.Ellipse{Max: sz}.Push(gtx.Ops).Pop()
	paint.Fill(gtx.Ops, col)
	return D{Size: sz}
}

func (u *UI) label(size unit.Sp, txt string, col color.NRGBA, weight font.Weight, maxLines int) material.LabelStyle {
	l := material.Label(u.th, size, txt)
	l.Color = col
	l.Font.Weight = weight
	l.MaxLines = maxLines
	return l
}

func (u *UI) editor(gtx C, ed *widget.Editor, hint string) D {
	e := material.Editor(u.th, ed, hint)
	e.Color = colText
	e.HintColor = colFaint
	e.SelectionColor = rgba(0x7B82E6, 0x55)
	e.TextSize = 13
	return e.Layout(gtx)
}

// iconButton is a small square hit area with an icon; hover shows a soft background.
func (u *UI) iconButton(gtx C, cl *widget.Clickable, ic iconFn, size unit.Dp, col, hoverBg0 color.NRGBA) D {
	return cl.Layout(gtx, func(gtx C) D {
		s := gtx.Dp(size)
		sz := image.Pt(s, s)
		if bg := hoverBg(gtx, cl, color.NRGBA{}, hoverBg0, colSel); bg.A > 0 {
			fillRR(gtx, sz, bg, 6)
		}
		gtx.Constraints = layout.Exact(sz)
		return layout.Center.Layout(gtx, func(gtx C) D { return strokeIcon(gtx, size*0.62, col, ic) })
	})
}

// textButton is an icon with a word beside it.
func (u *UI) textButton(gtx C, cl *widget.Clickable, ic iconFn, text string, col color.NRGBA) D {
	return cl.Layout(gtx, func(gtx C) D {
		return withBg(gtx, hoverBg(gtx, cl, color.NRGBA{}, colSel, colBorder), 7, func(gtx C) D {
			return layout.Inset{Left: 8, Right: 10, Top: 7, Bottom: 7}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return strokeIcon(gtx, 17, col, ic) }),
					layout.Rigid(layout.Spacer{Width: 5}.Layout),
					layout.Rigid(u.label(12.5, text, col, font.Medium, 1).Layout),
				)
			})
		})
	})
}

func styleScroll(ls *material.ListStyle) {
	ls.Indicator.Color = rgb(0x232327)
	ls.Indicator.HoverColor = rgb(0x38383E)
	ls.Indicator.MinorWidth = 4
	ls.Indicator.CornerRadius = 2
	ls.Track.Color = color.NRGBA{}
}

// column stacks children vertically at their natural widths.
func column(gtx C, gap int, children ...layout.Widget) D {
	gtx.Constraints.Min = image.Point{}
	type rec struct {
		call op.CallOp
		dims D
	}
	recs := make([]rec, 0, len(children))
	w := 0
	for _, ch := range children {
		m := op.Record(gtx.Ops)
		d := ch(gtx)
		recs = append(recs, rec{m.Stop(), d})
		w = max(w, d.Size.X)
	}
	y := 0
	for i, r := range recs {
		t := op.Offset(image.Pt(0, y)).Push(gtx.Ops)
		r.call.Add(gtx.Ops)
		t.Pop()
		y += r.dims.Size.Y
		if i < len(recs)-1 {
			y += gap
		}
	}
	return D{Size: image.Pt(w, y)}
}

// clickables hands out persistent click state by key.
type clickables map[string]*widget.Clickable

func (m clickables) get(k string) *widget.Clickable {
	c := m[k]
	if c == nil {
		c = new(widget.Clickable)
		m[k] = c
	}
	return c
}

func initials(name string) string {
	var out []rune
	for _, w := range strings.Fields(name) {
		r, _ := utf8.DecodeRuneInString(w)
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			out = append(out, unicode.ToUpper(r))
		}
		if len(out) == 2 {
			break
		}
	}
	if len(out) == 0 {
		return "#"
	}
	return string(out)
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
