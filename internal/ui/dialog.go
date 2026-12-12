package ui

import (
	"image"
	"image/color"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"
)

// dialog asks before something that cannot be undone.
type dialog struct {
	title, body string
	acts        []menuAction
	btn         [4]widget.Clickable
	back, box   widget.Clickable // back: outside the box closes; box: swallows clicks
}

func (u *UI) ask(title, body string, acts ...menuAction) {
	u.dlg = &dialog{title: title, body: body, acts: append(acts, menuAction{label: "Vazgeç"})}
}

// dialogKeys runs before the rest of the frame, so Esc closes the dialog and
// nothing behind it.
func (u *UI) dialogKeys(gtx C) {
	for u.dlg != nil {
		ev, ok := gtx.Event(key.Filter{Focus: &u.composer, Name: key.NameEscape},
			key.Filter{Focus: &u.search, Name: key.NameEscape}, key.Filter{Name: key.NameEscape})
		if !ok {
			return
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			u.dlg = nil
		}
	}
}

func (u *UI) dialogLayer(gtx C) D {
	d := u.dlg
	if d == nil {
		return D{}
	}
	full := gtx.Constraints.Max
	if d.back.Clicked(gtx) {
		u.dlg = nil
		return D{}
	}
	for i := range d.acts {
		if d.btn[i].Clicked(gtx) {
			u.dlg = nil
			if d.acts[i].run != nil {
				d.acts[i].run(gtx)
			}
			return D{}
		}
	}
	d.back.Layout(gtx, func(gtx C) D {
		fillRect(gtx, full, rgba(0x000000, 0xA6))
		return D{Size: full}
	})
	gtx.Constraints = layout.Exact(full)
	return layout.Center.Layout(gtx, func(gtx C) D {
		w := min(gtx.Dp(340), full.X-gtx.Dp(32))
		gtx.Constraints = layout.Constraints{Min: image.Pt(w, 0), Max: image.Pt(w, full.Y)}
		return d.box.Layout(gtx, func(gtx C) D {
			return surface(gtx, rgb(0x0F0F12), rgb(0x2A2A2F), 12, func(gtx C) D {
				return layout.UniformInset(18).Layout(gtx, func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					kids := []layout.FlexChild{
						layout.Rigid(u.label(14.5, d.title, colText, font.SemiBold, 2).Layout),
						layout.Rigid(layout.Spacer{Height: 6}.Layout),
						layout.Rigid(u.label(12.5, d.body, colMuted, font.Normal, 0).Layout),
						layout.Rigid(layout.Spacer{Height: 10}.Layout),
					}
					for i, a := range d.acts {
						kids = append(kids, layout.Rigid(func(gtx C) D {
							return layout.Inset{Top: 6}.Layout(gtx, func(gtx C) D { return u.dialogButton(gtx, &d.btn[i], a) })
						}))
					}
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
				})
			})
		})
	})
}

func (u *UI) dialogButton(gtx C, cl *widget.Clickable, a menuAction) D {
	return cl.Layout(gtx, func(gtx C) D {
		bg, col := colSel, colText
		if a.danger {
			bg, col = rgb(0x2A1416), colRed
		}
		hover := mix(bg, color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF}, .08)
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return withBg(gtx, hoverBg(gtx, cl, bg, hover, hover), 8, func(gtx C) D {
			return layout.Inset{Top: 8, Bottom: 8}.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Center.Layout(gtx, u.label(13, a.label, col, font.Medium, 1).Layout)
			})
		})
	})
}
