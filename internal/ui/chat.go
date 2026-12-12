package ui

import (
	"strconv"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget/material"
	"gioui.org/x/richtext"

	core "wa-lite/internal/app"
	"wa-lite/internal/store"
)

func isGroup(jid string) bool { return strings.HasSuffix(jid, "@g.us") }

// chat is the right-hand pane: header, messages, composer.
func (u *UI) chat(gtx C, s core.Snapshot) D {
	if s.Selected == "" {
		gtx.Constraints.Min = gtx.Constraints.Max
		return layout.Center.Layout(gtx, u.label(12.5, "Soldan bir sohbet seç", colFaint, font.Normal, 1).Layout)
	}
	if s.Selected != u.shownChat {
		u.openChat(gtx, s.Selected)
	}
	u.gut = gutter(gtx, gtx.Constraints.Max.X)
	u.pickKeys(gtx)
	u.handleComposer(gtx, s)

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			if u.picked != nil {
				return u.pickBar(gtx)
			}
			return u.chatHeader(gtx, s)
		}),
		layout.Rigid(hline),
		layout.Flexed(1, func(gtx C) D {
			// the typing bubble takes its own row under the messages, so it
			// never covers the last one
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return u.messages(gtx, s) }),
				layout.Rigid(func(gtx C) D { return u.typing(gtx, s) }),
			)
		}),
		layout.Rigid(func(gtx C) D { return u.composerBar(gtx, s) }),
	)
}

// openChat resets per-chat widget state.
func (u *UI) openChat(gtx C, jid string) {
	u.shownChat = jid
	u.msgList.Position = layout.Position{}
	u.firstMsgID, u.anchorKey = "", ""
	u.composer.SetText("")
	u.editing, u.replying = nil, nil
	u.ctx.open, u.ctx.swLive = false, false
	u.jump, u.hlID, u.stickerOpen = "", "", false
	u.quoteBt = clickables{}
	u.selClear()
	u.picked = nil
	u.hoverMsg, u.hoverTags = "", map[string]*byte{}
	u.pickBt, u.reactBt = clickables{}, clickables{}
	u.mention = newMention()
	u.rich = map[string]*richtext.InteractiveText{}
	u.mediaBt, u.saveBt = clickables{}, clickables{}
	gtx.Execute(key.FocusCmd{Tag: &u.composer})
}

func (u *UI) chatHeader(gtx C, s core.Snapshot) D {
	var title string
	for _, c := range s.Chats {
		if c.JID == s.Selected {
			title = c.Name
		}
	}
	subtitle, subCol := "Grup", colFaint
	if !isGroup(s.Selected) {
		if i := strings.IndexByte(s.Selected, '@'); i > 0 {
			subtitle = "+" + s.Selected[:i]
		}
		switch pr := s.Presence; {
		case pr.Online:
			subtitle, subCol = "çevrimiçi", colGreen
		case !pr.LastSeen.IsZero():
			subtitle = "son görülme " + lastSeen(pr.LastSeen)
		}
	}
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return layout.Inset{Left: 20, Right: 20, Top: 10, Bottom: 10}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return u.avatar(gtx, s, s.Selected, title, 32) }),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Rigid(u.label(13.5, title, colText, font.SemiBold, 1).Layout),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Flexed(1, u.label(12, subtitle, subCol, font.Normal, 1).Layout),
		)
	})
}

// row is one line of the message list: a date separator or a message.
type row struct {
	day    string
	msg    store.Msg
	header bool // first of a run from the same sender
}

func (r row) key() string {
	if r.day != "" {
		return "day:" + r.day
	}
	return r.msg.Key()
}

func buildRows(msgs []store.Msg) []row {
	rows := make([]row, 0, len(msgs)+8)
	var prevDay time.Time
	prevSender := ""
	var prevTS int64
	for i, m := range msgs {
		t := time.Unix(m.TS, 0)
		if i == 0 || !sameDay(t, prevDay) {
			rows = append(rows, row{day: dayLabel(t)})
			prevSender = ""
		}
		k := m.Sender
		if m.FromMe {
			k = "me"
		}
		rows = append(rows, row{msg: m, header: k != prevSender || m.TS-prevTS > 600})
		prevSender, prevDay, prevTS = k, t, m.TS
	}
	return rows
}

func (u *UI) messages(gtx C, s core.Snapshot) D {
	// the snapshot's message slice is immutable: rebuild rows only when it changes
	if len(s.Msgs) == 0 {
		u.rowsFor, u.rows = nil, nil
	} else if &s.Msgs[0] != u.rowsFor || len(s.Msgs) != u.rowsLen {
		u.rowsFor, u.rowsLen, u.rows = &s.Msgs[0], len(s.Msgs), buildRows(s.Msgs)
	}
	rows := u.rows
	if len(rows) == 0 {
		gtx.Constraints.Min = gtx.Constraints.Max
		return layout.Center.Layout(gtx, u.label(12, "Henüz mesaj yok", colFaint, font.Normal, 1).Layout)
	}

	// Older messages were prepended: put the row that was on top back on top,
	// so the view does not jump.
	if first := s.Msgs[0].ID; u.firstMsgID != "" && first != u.firstMsgID && u.anchorKey != "" && u.msgList.Position.BeforeEnd {
		for i, r := range rows {
			if r.key() == u.anchorKey {
				u.msgList.Position.First = i
				break
			}
		}
	}
	u.firstMsgID = s.Msgs[0].ID

	u.resolveJump(gtx, s, rows)

	ls := material.List(u.th, &u.msgList)
	styleScroll(&ls)
	group := isGroup(s.Selected)
	d := layout.Inset{Bottom: 10}.Layout(gtx, func(gtx C) D {
		u.handleSelection(gtx, rows, gtx.Constraints.Max.Y)
		lo, hi := u.selRange(rows)
		dims := ls.Layout(gtx, len(rows), func(gtx C, i int) D {
			r := rows[i]
			if r.day != "" {
				d := u.daySep(gtx, r.day)
				u.msel.rowH[i] = d.Size.Y
				return d
			}
			body := func(gtx C) D {
				return u.highlighted(gtx, r.msg.ID, func(gtx C) D { return u.msgRow(gtx, s, r, group) })
			}
			var d D
			_, ticked := u.picked[r.msg.Key()]
			if u.picked != nil {
				inner := body
				body = func(gtx C) D { return u.pickable(gtx, r.msg, ticked, inner) }
			}
			if ticked || i >= lo && i <= hi {
				d = u.selected(gtx, body)
			} else {
				d = body(gtx)
			}
			u.msel.rowH[i] = d.Size.Y
			return d
		})
		u.selOverlay(gtx)
		return dims
	})

	p := u.msgList.Position
	if p.First < len(rows) {
		u.anchorKey = rows[p.First].key()
	}
	// paging: near the top, fetch the previous page
	if s.MsgsMore && p.First <= 3 && !u.loadingMsgs.Swap(true) {
		go func() {
			defer u.loadingMsgs.Store(false)
			u.a.LoadOlderMessages()
		}()
	}
	return d
}

// resolveJump scrolls to the message a quote points at, loading older pages
// until it turns up, then starts the highlight.
func (u *UI) resolveJump(gtx C, s core.Snapshot, rows []row) {
	if u.jump == "" {
		return
	}
	for i, r := range rows {
		if r.day == "" && r.msg.ID == u.jump {
			u.msgList.Position.First, u.msgList.Position.Offset, u.msgList.Position.BeforeEnd = max(i-1, 0), 0, true
			u.hlID, u.hlAt = u.jump, gtx.Now
			u.jump = ""
			return
		}
	}
	u.jumpTries++
	if !s.MsgsMore || u.jumpTries > 60 {
		u.jump = ""
		u.a.ShowToast("Alıntılanan mesaj bulunamadı")
		return
	}
	if !u.loadingMsgs.Swap(true) {
		go func() {
			defer u.loadingMsgs.Store(false)
			u.a.LoadOlderMessages()
		}()
	}
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(80 * time.Millisecond)})
}

// highlighted washes the message the user jumped to in the accent colour; the
// wash holds for a moment, then fades out.
func (u *UI) highlighted(gtx C, id string, w layout.Widget) D {
	if id != u.hlID {
		return w(gtx)
	}
	const hold, fade = 600 * time.Millisecond, 900 * time.Millisecond
	el := gtx.Now.Sub(u.hlAt)
	if el >= hold+fade {
		u.hlID = ""
		return w(gtx)
	}
	a := float32(1)
	if el > hold {
		a = 1 - float32(el-hold)/float32(fade)
	}
	gtx.Execute(op.InvalidateCmd{})
	return layout.Background{}.Layout(gtx, func(gtx C) D {
		c := colAccent
		c.A = uint8(0x1E * a)
		fillRR(gtx, gtx.Constraints.Min, c, 8)
		return D{Size: gtx.Constraints.Min}
	}, w)
}

func (u *UI) daySep(gtx C, day string) D {
	return layout.Inset{Top: 18, Bottom: 8, Left: 20 + u.gut, Right: 20 + u.gut}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		line := func(gtx C) D {
			return layout.Center.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Max.Y = gtx.Dp(1)
				return hline(gtx)
			})
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, line),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: 12, Right: 12}.Layout(gtx, u.label(11, day, colFaint, font.Medium, 1).Layout)
			}),
			layout.Flexed(1, line),
		)
	})
}

// typing shows "X yazıyor…" at the bottom left of the conversation, where the
// next message will appear.
func (u *UI) typing(gtx C, s core.Snapshot) D {
	names := s.Presence.Typing
	if len(names) == 0 {
		return D{}
	}
	text := "yazıyor"
	if isGroup(s.Selected) {
		switch len(names) {
		case 1:
			text = names[0] + " yazıyor"
		case 2:
			text = names[0] + " ve " + names[1] + " yazıyor"
		default:
			text = names[0] + " ve " + strconv.Itoa(len(names)-1) + " kişi daha yazıyor"
		}
	}
	// three dots that light up in turn; redraw only while someone types
	const step = 350 * time.Millisecond
	phase := int(gtx.Now.UnixMilli()/step.Milliseconds()) % 3
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(step)})

	gtx.Constraints.Min.X = 0
	return layout.Inset{Left: 20 + u.gut, Top: 2, Bottom: 10}.Layout(gtx, func(gtx C) D {
		return surface(gtx, colTheirs, colBorder, 10, func(gtx C) D {
			return layout.Inset{Left: 11, Right: 12, Top: 6, Bottom: 7}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						var kids []layout.FlexChild
						for i := 0; i < 3; i++ {
							col := colFaint
							if i == phase {
								col = colSoft
							}
							kids = append(kids, layout.Rigid(func(gtx C) D {
								return layout.Inset{Right: 3}.Layout(gtx, func(gtx C) D { return dot(gtx, col, 5) })
							}))
						}
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...)
					}),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(u.label(12, text, colMuted, font.Normal, 1).Layout),
				)
			})
		})
	})
}

func msgMaxWidth(gtx C, full int, withAvatar bool) int {
	w := full * 70 / 100
	if withAvatar {
		w -= gtx.Dp(36)
	}
	return max(w, gtx.Dp(160))
}
