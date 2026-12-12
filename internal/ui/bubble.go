package ui

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"path/filepath"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/x/richtext"

	core "wa-lite/internal/app"
	"wa-lite/internal/imaging"
	"wa-lite/internal/platform/win32"
	"wa-lite/internal/store"
)

// msgRow places a bubble left or right, with time/ticks beside it and, in
// groups, the sender's avatar on the first message of a run.
func (u *UI) msgRow(gtx C, s core.Snapshot, r row, group bool) D {
	m := r.msg
	top := unit.Dp(2)
	if r.header {
		top = 10
	}
	left := 20 + u.gut
	if u.picked != nil {
		left += 30 // room for the tick
	}
	d := layout.Inset{Left: left, Right: 20 + u.gut, Top: top}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		withAvatar := group && !m.FromMe
		maxW := msgMaxWidth(gtx, gtx.Constraints.Max.X, withAvatar)
		bubbleAndMeta := func(gtx C) D {
			bubble := func(gtx C) D {
				gtx.Constraints.Min.X = 0
				gtx.Constraints.Max.X = maxW
				rec := op.Record(gtx.Ops)
				d := u.bubble(gtx, s, m, withAvatar && r.header)
				call := rec.Stop()
				dx := u.swipeDx(m)
				if dx > 0 {
					u.swipeHint(gtx, dx, d.Size.Y)
				}
				off := op.Offset(image.Pt(int(dx), 0)).Push(gtx.Ops)
				call.Add(gtx.Ops)
				off.Pop()
				u.watch(gtx, m, d.Size)
				if len(m.Reactions) == 0 {
					return d
				}
				// chips hang from the bubble's lower edge
				y := d.Size.Y - gtx.Dp(5)
				t := op.Offset(image.Pt(gtx.Dp(8), y)).Push(gtx.Ops)
				cd := u.reactionChips(gtx, s, m)
				t.Pop()
				return D{Size: image.Pt(max(d.Size.X, cd.Size.X+gtx.Dp(8)), y+cd.Size.Y)}
			}
			meta := func(gtx C) D { return u.msgMeta(gtx, m) }
			react := func(gtx C) D { return u.reactButton(gtx, m) }
			if m.FromMe {
				return layout.Flex{Alignment: layout.End}.Layout(gtx,
					layout.Rigid(react), layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(meta), layout.Rigid(layout.Spacer{Width: 8}.Layout), layout.Rigid(bubble))
			}
			return layout.Flex{Alignment: layout.End}.Layout(gtx,
				layout.Rigid(bubble), layout.Rigid(layout.Spacer{Width: 8}.Layout), layout.Rigid(meta),
				layout.Rigid(layout.Spacer{Width: 6}.Layout), layout.Rigid(react))
		}
		switch {
		case m.FromMe:
			return layout.E.Layout(gtx, bubbleAndMeta)
		case !withAvatar:
			return layout.W.Layout(gtx, bubbleAndMeta)
		}
		return layout.W.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Start}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					if !r.header {
						return D{Size: image.Pt(gtx.Dp(28), 0)}
					}
					return u.avatar(gtx, s, m.Sender, m.SenderName, 28)
				}),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(bubbleAndMeta),
			)
		})
	})
	if u.picked == nil {
		u.watchHover(gtx, m, d.Size)
	}
	return d
}

// msgMeta is the time, plus delivery ticks on own messages.
func (u *UI) msgMeta(gtx C, m store.Msg) D {
	switch m.State {
	case store.StateSending:
		return u.label(10.5, "gönderiliyor", colFaint, font.Normal, 1).Layout(gtx)
	case store.StateFailed:
		return u.label(10.5, "gönderilemedi", colRed, font.Medium, 1).Layout(gtx)
	}
	tm := u.label(10.5, time.Unix(m.TS, 0).Format("15:04"), colFaint, font.Normal, 1)
	if !m.FromMe {
		return layout.Inset{Bottom: 2}.Layout(gtx, tm.Layout)
	}
	ic, col := icCheck, colFaint
	switch {
	case m.Ack >= store.AckRead:
		ic, col = icCheck2, colRead
	case m.Ack == store.AckDelivered:
		ic = icCheck2
	}
	return layout.Inset{Bottom: 2}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(tm.Layout),
			layout.Rigid(layout.Spacer{Width: 3}.Layout),
			layout.Rigid(func(gtx C) D { return strokeIcon(gtx, 15, col, ic) }),
		)
	})
}

func (u *UI) bubble(gtx C, s core.Snapshot, m store.Msg, showName bool) D {
	bg, line := colTheirs, colBorder
	if m.FromMe {
		bg, line = colMine, colMineLine
	}
	name := func(gtx C) D {
		return u.label(12, m.SenderName, hueFor(m.Sender), font.SemiBold, 1).Layout(gtx)
	}
	withName := func(gap unit.Dp, w layout.Widget) layout.Widget {
		if !showName {
			return w
		}
		return func(gtx C) D { return column(gtx, gtx.Dp(gap), name, w) }
	}

	switch m.Kind {
	case store.KindSticker:
		return withName(4, func(gtx C) D {
			return u.mediaBox(gtx, s, m, image.Pt(gtx.Dp(150), gtx.Dp(150)), false)
		})(gtx)

	case store.KindImage, store.KindVideo:
		return surface(gtx, bg, line, 10, func(gtx C) D {
			return layout.UniformInset(3).Layout(gtx, func(gtx C) D {
				box := mediaSize(gtx, m, gtx.Constraints.Max.X)
				var kids []layout.Widget
				if showName {
					kids = append(kids, func(gtx C) D { return layout.Inset{Left: 7, Top: 4}.Layout(gtx, name) })
				}
				if m.ReplyID != "" {
					kids = append(kids, func(gtx C) D {
						gtx.Constraints.Max.X = box.X
						q := u.quote(m)
						return layout.Inset{Left: 3, Right: 3, Top: 3}.Layout(gtx, func(gtx C) D { return q(gtx, box.X-gtx.Dp(6)) })
					})
				}
				kids = append(kids, func(gtx C) D { return u.mediaBox(gtx, s, m, box, true) })
				if m.Text != "" {
					kids = append(kids, func(gtx C) D {
						gtx.Constraints.Max.X = box.X
						return layout.Inset{Left: 7, Right: 7, Top: 2, Bottom: 4}.Layout(gtx, u.text(m))
					})
				}
				return column(gtx, gtx.Dp(4), kids...)
			})
		})

	case store.KindDoc, store.KindAudio, store.KindVoice:
		return surface(gtx, bg, line, 10, func(gtx C) D {
			return layout.Inset{Left: 8, Right: 6, Top: 7, Bottom: 7}.Layout(gtx, func(gtx C) D {
				var kids []layout.Widget
				if showName {
					kids = append(kids, func(gtx C) D { return layout.Inset{Left: 2}.Layout(gtx, name) })
				}
				if m.ReplyID != "" {
					kids = append(kids, u.quoteW(m))
				}
				kids = append(kids, func(gtx C) D { return u.fileCard(gtx, s, m) })
				if m.Text != "" {
					kids = append(kids, func(gtx C) D { return layout.Inset{Left: 2, Right: 4}.Layout(gtx, u.text(m)) })
				}
				return column(gtx, gtx.Dp(6), kids...)
			})
		})

	case store.KindViewOnce:
		return surface(gtx, bg, line, 10, func(gtx C) D {
			return layout.Inset{Left: 10, Right: 12, Top: 7, Bottom: 7}.Layout(gtx, withName(5, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						sz := image.Pt(gtx.Dp(26), gtx.Dp(26))
						func() {
							defer clip.Ellipse{Max: sz}.Push(gtx.Ops).Pop()
							paint.Fill(gtx.Ops, colSel)
						}()
						gtx.Constraints = layout.Exact(sz)
						return layout.Center.Layout(gtx, u.label(11, "1", colSoft, font.SemiBold, 1).Layout)
					}),
					layout.Rigid(layout.Spacer{Width: 9}.Layout),
					layout.Rigid(func(gtx C) D {
						return column(gtx, gtx.Dp(1),
							u.label(12.5, "Tek gösterimlik medya", colText, font.Medium, 1).Layout,
							u.label(11, "Sadece telefonda açılabilir", colFaint, font.Normal, 1).Layout)
					}),
				)
			}))
		})

	case store.KindDeleted:
		return surface(gtx, color.NRGBA{}, colBorder, 10, func(gtx C) D {
			return layout.Inset{Left: 11, Right: 11, Top: 7, Bottom: 7}.Layout(gtx, func(gtx C) D {
				l := u.label(12.5, "Bu mesaj silindi", colFaint, font.Normal, 1)
				l.Font.Style = font.Italic
				return l.Layout(gtx)
			})
		})
	}

	return surface(gtx, bg, line, 10, func(gtx C) D {
		return layout.Inset{Left: 11, Right: 11, Top: 7, Bottom: 8}.Layout(gtx, withName(2, u.withQuote(m, u.text(m))))
	})
}

// text is the message body: selectable (copyable) text, or rich text with
// clickable links when it contains any.
func (u *UI) text(m store.Msg) layout.Widget {
	return func(gtx C) D {
		k := m.Key()
		if parts := splitLinks(m.Text); parts != nil {
			st := u.rich[k]
			if st == nil {
				st = new(richtext.InteractiveText)
				u.rich[k] = st
			}
			for {
				span, ev, ok := st.Update(gtx)
				if !ok {
					break
				}
				if ev.Type == richtext.Click {
					if url, _ := span.Get("url").(string); url != "" {
						go win32.ShellOpen(url)
					}
				}
			}
			spans := make([]richtext.SpanStyle, 0, len(parts))
			for _, p := range parts {
				sp := richtext.SpanStyle{Content: p.text, Size: 13, Color: colText, Font: font.Font{Typeface: "Inter"}}
				if p.url != "" {
					sp.Color = colAccent
					sp.Interactive = true
					sp.Set("url", p.url)
				}
				spans = append(spans, sp)
			}
			ts := richtext.Text(st, u.th.Shaper, spans...)
			ts.LineHeightScale = 1.3
			return ts.Layout(gtx)
		}
		// Not selectable on purpose: a text selection would grab the drag that
		// swipe-to-reply needs. Copy is in the right-click menu.
		l := u.label(13, m.Text, colText, font.Normal, 0)
		l.LineHeightScale = 1.3
		return l.Layout(gtx)
	}
}

// mediaSize picks a display box from the image's aspect ratio, capped both ways.
func mediaSize(gtx C, m store.Msg, maxW int) image.Point {
	w, h := m.W, m.H
	if (w <= 0 || h <= 0) && len(m.Thumb) > 0 {
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(m.Thumb)); err == nil {
			w, h = cfg.Width, cfg.Height
		}
	}
	if w <= 0 || h <= 0 {
		w, h = 4, 3
	}
	step := gtx.Dp(24) // in steps: pictures are scaled to this size, and the pane's width may be moving
	bw := min(gtx.Dp(330), max(maxW/step*step, step))
	bh := bw * h / w
	if lim := gtx.Dp(380); bh > lim {
		bh = lim
		bw = max(bh*w/h, gtx.Dp(120))
	}
	return image.Pt(bw, max(bh, gtx.Dp(60)))
}

// mediaBox draws a photo, video or sticker: thumbnail first, the decoded
// full image when ready, and a download button on hover.
func (u *UI) mediaBox(gtx C, s core.Snapshot, m store.Msg, box image.Point, rounded bool) D {
	k := m.Key()
	open, save := u.mediaBt.get(k), u.saveBt.get(k)
	play, loud := false, m.Snd > 0 && s.Sounding == k
	snd := u.mediaBt.get("snd:" + k)
	if m.Snd > 0 && snd.Clicked(gtx) {
		play = !loud // turning the sound on also starts the picture
		go u.a.ToggleSound(m)
	}
	if open.Clicked(gtx) {
		switch m.Kind {
		case store.KindSticker:
			play = true
			go u.a.PlaySticker(m)
		case store.KindImage:
			mm := m
			u.lb = &mm
		case store.KindVideo:
			go u.a.OpenMedia(m)
		}
	}
	if save.Clicked(gtx) {
		go u.a.SaveMedia(m)
	}

	var full imgEntry
	if m.Kind != store.KindVideo { // videos only have their thumbnail
		full = u.imgs.get(fmt.Sprintf("m:%s:%d", k, box.X), func() (image.Image, error) {
			p, err := u.a.EnsureLocal(m)
			if err != nil {
				return nil, err
			}
			img, err := imaging.DecodeFile(p)
			if err != nil {
				return nil, err
			}
			return imaging.Fit(img, box), nil
		})
	}
	if m.Kind == store.KindSticker && full.ok {
		if f, ok := u.anim.get(k, box.X, true, play, loud, func() (string, error) { return u.a.EnsureLocal(m) }); ok {
			full.op = f
		}
	}
	var thumb imgEntry
	if !full.ok && len(m.Thumb) > 0 {
		thumb = u.imgs.get("t:"+k, func() (image.Image, error) {
			img, _, err := image.Decode(bytes.NewReader(m.Thumb))
			return img, err
		})
	}

	return layout.Stack{Alignment: layout.NE}.Layout(gtx,
		layout.Stacked(func(gtx C) D {
			return open.Layout(gtx, func(gtx C) D {
				gtx.Constraints = layout.Exact(box)
				r := 0
				if rounded {
					r = gtx.Dp(8)
				}
				defer clip.UniformRRect(image.Rectangle{Max: box}, r).Push(gtx.Ops).Pop()
				switch {
				case full.ok:
					widget.Image{Src: full.op, Fit: widget.Contain, Position: layout.Center}.Layout(gtx)
				case thumb.ok:
					widget.Image{Src: thumb.op, Fit: widget.Cover, Position: layout.Center}.Layout(gtx)
				case m.Kind != store.KindSticker:
					paint.Fill(gtx.Ops, colInput)
				default:
					layout.Center.Layout(gtx, u.label(11.5, "Çıkartma", colFaint, font.Normal, 1).Layout)
				}
				if m.Kind == store.KindVideo {
					layout.Center.Layout(gtx, playBadge)
				}
				if s.Busy[k] || (full.loading && m.Kind == store.KindImage) {
					layout.S.Layout(gtx, func(gtx C) D { return u.pill(gtx, "İndiriliyor…") })
				}
				return D{Size: box}
			})
		}),
		layout.Expanded(func(gtx C) D { // beside the picture's click area, not inside it: the switch must not also count as a click on the sticker
			if m.Snd == 0 {
				return D{}
			}
			return layout.SW.Layout(gtx, func(gtx C) D { return u.soundSwitch(gtx, snd, loud) })
		}),
		layout.Stacked(func(gtx C) D {
			if !open.Hovered() && !save.Hovered() {
				return D{}
			}
			return layout.UniformInset(6).Layout(gtx, func(gtx C) D {
				return save.Layout(gtx, func(gtx C) D {
					sz := image.Pt(gtx.Dp(28), gtx.Dp(28))
					fillRR(gtx, sz, rgba(0x000000, 0xA6), 6)
					gtx.Constraints = layout.Exact(sz)
					return layout.Center.Layout(gtx, func(gtx C) D { return strokeIcon(gtx, 17, colWhite, icDownload) })
				})
			})
		}),
	)
}

// soundSwitch is the speaker on a sticker that has a sound: crossed out while
// silent, lit while it plays.
func (u *UI) soundSwitch(gtx C, cl *widget.Clickable, on bool) D {
	return layout.UniformInset(4).Layout(gtx, func(gtx C) D {
		return cl.Layout(gtx, func(gtx C) D {
			sz := image.Pt(gtx.Dp(26), gtx.Dp(26))
			ic, bg := icMute, rgba(0x000000, 0xA6)
			if on {
				ic, bg = icSound, colAccent
			}
			fillRR(gtx, sz, hoverBg(gtx, cl, bg, mix(bg, colWhite, .15), mix(bg, colWhite, .25)), 13)
			gtx.Constraints = layout.Exact(sz)
			return layout.Center.Layout(gtx, func(gtx C) D { return strokeIcon(gtx, 17, colWhite, ic) })
		})
	})
}

func playBadge(gtx C) D {
	sz := image.Pt(gtx.Dp(44), gtx.Dp(44))
	func() {
		defer clip.Ellipse{Max: sz}.Push(gtx.Ops).Pop()
		paint.Fill(gtx.Ops, rgba(0x000000, 0x99))
	}()
	gtx.Constraints = layout.Exact(sz)
	return layout.Center.Layout(gtx, func(gtx C) D { return fillIcon(gtx, 22, colWhite, icPlay) })
}

func (u *UI) pill(gtx C, text string) D {
	return layout.UniformInset(6).Layout(gtx, func(gtx C) D {
		return withBg(gtx, rgba(0x000000, 0xB0), 5, func(gtx C) D {
			return layout.Inset{Left: 6, Right: 7, Top: 2, Bottom: 2}.Layout(gtx,
				u.label(10.5, text, colSoft, font.Medium, 1).Layout)
		})
	})
}

// fileCard is a document or audio row: icon, name, size, download button.
func (u *UI) fileCard(gtx C, s core.Snapshot, m store.Msg) D {
	k := m.Key()
	open, save := u.mediaBt.get(k), u.saveBt.get(k)
	if open.Clicked(gtx) {
		go u.a.OpenMedia(m)
	}
	if save.Clicked(gtx) {
		go u.a.SaveMedia(m)
	}
	title, ic := m.FileName, icFile
	var sub []string
	switch m.Kind {
	case store.KindVoice, store.KindAudio:
		title, ic = store.KindLabel[m.Kind], icPlay
		if m.W > 0 {
			sub = append(sub, fmt.Sprintf("%d:%02d", m.W/60, m.W%60))
		}
	default:
		if e := strings.TrimPrefix(strings.ToUpper(filepath.Ext(m.FileName)), "."); e != "" {
			sub = append(sub, e)
		}
	}
	if hs := humanSize(m.Size); hs != "" {
		sub = append(sub, hs)
	}
	if s.Busy[k] {
		sub = append(sub, "indiriliyor…")
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return open.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						sz := image.Pt(gtx.Dp(34), gtx.Dp(34))
						bg := colSel
						if open.Hovered() {
							bg = rgb(0x1E1E26)
						}
						fillRR(gtx, sz, bg, 7)
						gtx.Constraints = layout.Exact(sz)
						return layout.Center.Layout(gtx, func(gtx C) D {
							if m.Kind == store.KindDoc {
								return strokeIcon(gtx, 18, colSoft, ic)
							}
							return fillIcon(gtx, 18, colSoft, ic)
						})
					}),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Rigid(func(gtx C) D {
						gtx.Constraints.Max.X = gtx.Dp(210)
						return column(gtx, gtx.Dp(2),
							u.label(12.5, title, colText, font.Medium, 1).Layout,
							u.label(11, strings.Join(sub, " · "), colFaint, font.Normal, 1).Layout)
					}),
				)
			})
		}),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(func(gtx C) D { return u.iconButton(gtx, save, icDownload, 28, colMuted, colSel) }),
	)
}
