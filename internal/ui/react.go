package ui

import (
	"image"
	"image/color"
	"slices"
	"strconv"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"

	core "wa-lite/internal/app"
	"wa-lite/internal/store"
)

var quickEmoji = []string{"👍", "❤️", "😂", "😮", "😢", "🙏"}

// moreEmoji is the full set; it includes the quick ones.
var moreEmoji = []string{
	"👍", "👎", "❤️", "🔥", "🎉", "👏", "🙏",
	"😂", "🤣", "😅", "😊", "😍", "🥰", "😘",
	"😎", "🤩", "🥳", "😉", "😋", "🤔", "🙄",
	"😮", "😱", "😳", "🥺", "😢", "😭", "😔",
	"😡", "🤬", "🤯", "😴", "🤮", "🤡", "💀",
	"💯", "✅", "❌", "👀", "💪", "🤝", "👌",
	"✌️", "🤞", "🫶", "💔", "💙", "💚", "🚀",
}

// emojiColor tints the one-colour emoji font, so a heart is red and a face yellow.
func emojiColor(e string) color.NRGBA {
	switch e {
	case "❤️", "❤", "💔", "❌", "😡", "🤬", "💯":
		return rgb(0xF0565B)
	case "🔥", "🎉", "🥳":
		return rgb(0xF58A3C)
	case "💙", "😢", "😭", "🚀":
		return rgb(0x5BA8F5)
	case "💚", "✅", "🤮":
		return rgb(0x4CB782)
	case "💀", "👀":
		return rgb(0xD8DAE2)
	}
	return rgb(0xF2C14E)
}

func canReact(m store.Msg) bool { return canReply(m) && m.State == store.StateOK }

// emojiCell is one emoji of the picker; ctxLayer handles the click.
func (u *UI) emojiCell(gtx C, e string, mine bool) D {
	cl := u.ctx.emo.get(e)
	return cl.Layout(gtx, func(gtx C) D {
		sz := image.Pt(gtx.Dp(32), gtx.Dp(32))
		base := color.NRGBA{}
		if mine {
			base = mix(colSel, colAccent, .35)
		}
		if bg := hoverBg(gtx, cl, base, colSel, colBorder); bg.A > 0 {
			fillRR(gtx, sz, bg, 8)
		}
		gtx.Constraints = layout.Exact(sz)
		return layout.Center.Layout(gtx, u.label(18, e, emojiColor(e), font.Normal, 1).Layout)
	})
}

// emojiPicker is the top of the message menu: the usual six and a "+" that
// opens the rest.
func (u *UI) emojiPicker(gtx C, m store.Msg, own string) D {
	mine := ""
	for _, r := range m.Reactions {
		if r.Sender == own {
			mine = r.Emoji
		}
	}
	list := quickEmoji
	if u.ctx.allEmoji {
		list = moreEmoji
	}
	const cols = 7
	var rows []layout.FlexChild
	for i := 0; i < len(list); i += cols {
		var cells []layout.FlexChild
		for _, e := range list[i:min(i+cols, len(list))] {
			cells = append(cells, layout.Rigid(func(gtx C) D { return u.emojiCell(gtx, e, e == mine) }))
		}
		if !u.ctx.allEmoji {
			cells = append(cells, layout.Rigid(func(gtx C) D { return u.iconButton(gtx, &u.ctx.emoMore, icPlus, 32, colMuted, colSel) }))
		}
		rows = append(rows, layout.Rigid(func(gtx C) D { return layout.Flex{}.Layout(gtx, cells...) }))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

// reactionChips shows the reactions under a bubble, one chip per emoji. The
// user's own is tinted; a click adds or takes back the same one.
func (u *UI) reactionChips(gtx C, s core.Snapshot, m store.Msg) D {
	type chip struct {
		emoji string
		n     int
		mine  bool
	}
	var chips []chip
	for _, r := range m.Reactions {
		i := slices.IndexFunc(chips, func(c chip) bool { return c.emoji == r.Emoji })
		if i < 0 {
			i = len(chips)
			chips = append(chips, chip{emoji: r.Emoji})
		}
		chips[i].n++
		chips[i].mine = chips[i].mine || r.Sender == s.Own
	}
	var kids []layout.FlexChild
	for i, c := range chips {
		if i == 8 {
			break
		}
		cl := u.reactBt.get(m.Key() + c.emoji)
		if cl.Clicked(gtx) {
			go u.a.React(m, c.emoji)
		}
		kids = append(kids, layout.Rigid(func(gtx C) D {
			return layout.Inset{Right: 4}.Layout(gtx, func(gtx C) D {
				return cl.Layout(gtx, func(gtx C) D {
					bg, line := colSel, rgb(0x2A2A2F)
					if c.mine {
						bg, line = mix(colSel, colAccent, .3), colAccent
					}
					bg = hoverBg(gtx, cl, bg, mix(bg, colWhite, .08), mix(bg, colWhite, .14))
					return surface(gtx, bg, line, 10, func(gtx C) D {
						return layout.Inset{Left: 6, Right: 6, Top: 2, Bottom: 2}.Layout(gtx, func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(u.label(13, c.emoji, emojiColor(c.emoji), font.Normal, 1).Layout),
								layout.Rigid(func(gtx C) D {
									if c.n < 2 {
										return D{}
									}
									return layout.Inset{Left: 4}.Layout(gtx, u.label(11, strconv.Itoa(c.n), colSoft, font.Medium, 1).Layout)
								}),
							)
						})
					})
				})
			})
		}))
	}
	return layout.Flex{}.Layout(gtx, kids...)
}

// watchHover notes which message row the pointer is over, to show its
// reaction button. It lets every event through.
func (u *UI) watchHover(gtx C, m store.Msg, size image.Point) {
	k := m.Key()
	tag := u.hoverTags[k]
	if tag == nil {
		tag = new(byte)
		u.hoverTags[k] = tag
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: tag, Kinds: pointer.Enter | pointer.Leave | pointer.Cancel})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok {
			if e.Kind == pointer.Enter {
				u.hoverMsg = k
			} else if u.hoverMsg == k {
				u.hoverMsg = ""
			}
		}
	}
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, tag)
}

// reactButton is the smiley beside the hovered message.
func (u *UI) reactButton(gtx C, m store.Msg) D {
	if u.hoverMsg != m.Key() || !canReact(m) {
		return D{}
	}
	cl := u.reactBt.get("+" + m.Key())
	if cl.Clicked(gtx) {
		u.ctx.open, u.ctx.chat, u.ctx.msg, u.ctx.pos = true, nil, m, u.ctx.last
		u.ctx.emojiOnly, u.ctx.allEmoji = true, false
	}
	return u.iconButton(gtx, cl, icSmile, 24, colMuted, colSel)
}
