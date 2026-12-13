package ui

import (
	"fmt"
	"image/color"
	"path/filepath"
	"strings"
	"unicode"

	"gioui.org/font"
	"gioui.org/io/clipboard"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"

	core "wa-lite/internal/app"
	"wa-lite/internal/platform/win32"
	"wa-lite/internal/store"
)

// mentionState tracks an "@name" being typed in a group and the people
// already picked, so they can be sent as real mentions.
type mentionState struct {
	start     int               // rune index of the '@' being completed, -1 if none
	query     string            // text typed after '@'
	sel       int               // highlighted suggestion
	dismissed int               // '@' position the user closed with Esc
	picked    map[string]string // "@Name" in the text -> JID to mention
}

func newMention() mentionState { return mentionState{start: -1, dismissed: -1} }

const maxSuggestions = 6

// handleComposer processes keyboard input for the composer before it is laid
// out: mention navigation, Ctrl+V, Enter to send, the attach button.
func (u *UI) handleComposer(gtx C, s core.Snapshot) {
	matches := u.updateMention(s)

	// Keys for the suggestion list are taken before the editor sees them.
	if len(matches) > 0 {
		for {
			ev, ok := gtx.Event(
				key.Filter{Focus: &u.composer, Name: key.NameUpArrow},
				key.Filter{Focus: &u.composer, Name: key.NameDownArrow},
				key.Filter{Focus: &u.composer, Name: key.NameReturn},
				key.Filter{Focus: &u.composer, Name: key.NameTab},
				key.Filter{Focus: &u.composer, Name: key.NameEscape},
			)
			if !ok {
				break
			}
			e, ok := ev.(key.Event)
			if !ok || e.State != key.Press {
				continue
			}
			switch e.Name {
			case key.NameUpArrow:
				u.mention.sel = (u.mention.sel + len(matches) - 1) % len(matches)
			case key.NameDownArrow:
				u.mention.sel = (u.mention.sel + 1) % len(matches)
			case key.NameReturn, key.NameTab:
				u.pickMention(matches[u.mention.sel])
			case key.NameEscape:
				u.mention.dismissed = u.mention.start
			}
		}
	}
	for _, m := range matches {
		if u.memberBt.get(m.JID).Clicked(gtx) {
			u.pickMention(m)
		}
	}

	if (u.editing != nil || u.replying != nil) && len(matches) == 0 && !u.ctx.open {
		for {
			ev, ok := gtx.Event(key.Filter{Focus: &u.composer, Name: key.NameEscape})
			if !ok {
				break
			}
			if e, ok := ev.(key.Event); ok && e.State == key.Press {
				if u.editing != nil {
					u.composer.SetText("")
				}
				u.editing, u.replying = nil, nil
			}
		}
	}

	// Ctrl+V: images and files become attachments; text is inserted as usual.
	for {
		ev, ok := gtx.Event(key.Filter{Focus: &u.composer, Name: "V", Required: key.ModShortcut})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			if win32.ClipboardReady() {
				go u.paste()
			} else {
				gtx.Execute(clipboard.ReadCmd{Tag: &u.composer}) // text only
			}
		}
	}
	select {
	case t := <-u.pasted:
		u.composer.Insert(t)
	default:
	}

	for {
		ev, ok := u.composer.Update(gtx)
		if !ok {
			break
		}
		if sub, ok := ev.(widget.SubmitEvent); ok {
			u.submit(s, sub.Text)
		}
	}
	if u.sendBt.Clicked(gtx) {
		u.submit(s, u.composer.Text())
		gtx.Execute(key.FocusCmd{Tag: &u.composer})
	}

	if u.stickToggle.Clicked(gtx) {
		u.stickerOpen = !u.stickerOpen
		if u.stickerOpen {
			u.stickers = core.Stickers()
		}
	}
	if u.stickerOpen {
		for {
			ev, ok := gtx.Event(key.Filter{Focus: &u.composer, Name: key.NameEscape})
			if !ok {
				break
			}
			if e, ok := ev.(key.Event); ok && e.State == key.Press {
				u.stickerOpen = false
			}
		}
	}
	if u.attachBt.Clicked(gtx) && !u.picking.Swap(true) {
		go func() {
			defer u.picking.Store(false)
			if files := win32.PickFiles(u.a.Window()); len(files) > 0 {
				u.a.AddAttachments(files)
			}
		}()
	}
	if len(u.chipX) < len(s.Attach) {
		u.chipX = make([]widget.Clickable, len(s.Attach))
	}
	for i := range s.Attach {
		if u.chipX[i].Clicked(gtx) {
			u.a.RemoveAttachment(i)
		}
	}
}

// submit sends the composer's text (with any attachments), or saves the edit
// in progress. Enter and the send button both end up here.
func (u *UI) submit(s core.Snapshot, raw string) {
	if u.editing != nil {
		if text := strings.TrimSpace(raw); text != "" && text != u.editing.Text {
			go u.a.EditMessage(u.editing.Chat, u.editing.ID, text)
		}
		u.editing = nil
		u.composer.SetText("")
		return
	}
	text, mentions := u.resolveMentions(strings.TrimSpace(raw))
	if text == "" && len(s.Attach) == 0 {
		return
	}
	go u.a.Compose(s.Selected, text, mentions, u.replyTo())
	u.composer.SetText("")
	u.mention = newMention()
	u.replying = nil
	u.msgList.Position = layout.Position{}
}

// updateMention finds an "@query" right before the caret and returns the
// matching group members.
func (u *UI) updateMention(s core.Snapshot) []core.Member {
	u.mention.start = -1
	if !isGroup(s.Selected) || len(s.Members) == 0 {
		return nil
	}
	runes := []rune(u.composer.Text())
	caret, end := u.composer.Selection()
	if caret != end || caret > len(runes) {
		return nil
	}
	i := caret - 1
	for ; i >= 0 && caret-i <= 32; i-- {
		r := runes[i]
		if r == '@' {
			break
		}
		if unicode.IsSpace(r) {
			return nil
		}
	}
	if i < 0 || runes[i] != '@' || (i > 0 && !unicode.IsSpace(runes[i-1])) {
		return nil
	}
	if i == u.mention.dismissed {
		return nil
	}
	q := strings.ToLower(string(runes[i+1 : caret]))
	if q != u.mention.query {
		u.mention.sel = 0
	}
	u.mention.start, u.mention.query = i, q

	var out []core.Member
	for _, m := range s.Members {
		if q == "" || strings.Contains(strings.ToLower(m.Name), q) {
			out = append(out, m)
			if len(out) == maxSuggestions {
				break
			}
		}
	}
	if u.mention.sel >= len(out) {
		u.mention.sel = 0
	}
	return out
}

// pickMention replaces "@query" with "@Name " and remembers who it refers to.
func (u *UI) pickMention(m core.Member) {
	runes := []rune(u.composer.Text())
	caret, _ := u.composer.Selection()
	start := u.mention.start
	if start < 0 || caret > len(runes) {
		return
	}
	tag := "@" + m.Name
	ins := []rune(tag + " ")
	out := append(append(append([]rune{}, runes[:start]...), ins...), runes[caret:]...)
	u.composer.SetText(string(out))
	pos := start + len(ins)
	u.composer.SetCaret(pos, pos)
	if u.mention.picked == nil {
		u.mention.picked = map[string]string{}
	}
	u.mention.picked[tag] = m.JID
	u.mention.start, u.mention.dismissed = -1, -1
}

// resolveMentions rewrites "@Name" to WhatsApp's "@<number>" form and lists the
// mentioned JIDs; names the user has since deleted are ignored.
func (u *UI) resolveMentions(text string) (string, []string) {
	var jids []string
	for tag, jid := range u.mention.picked {
		if !strings.Contains(text, tag) {
			continue
		}
		user, _, _ := strings.Cut(jid, "@")
		text = strings.ReplaceAll(text, tag, "@"+user)
		jids = append(jids, jid)
	}
	return text, jids
}

func (u *UI) paste() {
	c := win32.ReadClipboard(u.a.Window())
	switch {
	case len(c.Files) > 0:
		u.a.AddAttachments(c.Files)
	case len(c.PNG) > 0:
		u.a.SavePasted(c.PNG)
	case c.Text != "":
		u.pasted <- strings.ReplaceAll(c.Text, "\r\n", "\n")
		u.imgs.inv()
	}
}

// ---------- layout ----------

func (u *UI) composerBar(gtx C, s core.Snapshot) D {
	matches := u.updateMention(s)
	return layout.Inset{Left: 16 + u.gut, Right: 16 + u.gut, Top: 4, Bottom: 14}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return u.suggestions(gtx, s, matches) }),
			layout.Rigid(func(gtx C) D { return u.stickerPanel(gtx, s) }),
			layout.Rigid(func(gtx C) D { return u.replyBar(gtx, s) }),
			layout.Rigid(func(gtx C) D {
				if u.editing == nil {
					return D{}
				}
				return layout.Inset{Bottom: 6, Left: 2}.Layout(gtx,
					u.label(11.5, "Mesaj düzenleniyor — Enter kaydeder, Esc iptal eder", colAccent, font.Medium, 1).Layout)
			}),
			layout.Rigid(func(gtx C) D {
				if s.Err == "" {
					return D{}
				}
				return layout.Inset{Bottom: 6}.Layout(gtx, u.label(12, s.Err, colRed, font.Normal, 2).Layout)
			}),
			layout.Rigid(func(gtx C) D {
				return surface(gtx, colInput, colBorder, 8, func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							if len(s.Attach) == 0 {
								return D{}
							}
							return layout.Inset{Left: 8, Right: 8, Top: 8}.Layout(gtx, func(gtx C) D { return u.chips(gtx, s.Attach) })
						}),
						layout.Rigid(func(gtx C) D {
							return layout.Inset{Left: 4, Right: 4, Top: 4, Bottom: 4}.Layout(gtx, func(gtx C) D {
								return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx C) D { return u.iconButton(gtx, &u.attachBt, icPlus, 30, colMuted, colHover) }),
									layout.Rigid(func(gtx C) D {
										col := colMuted
										if u.stickerOpen {
											col = colAccent
										}
										return u.iconButton(gtx, &u.stickToggle, icSticker, 30, col, colHover)
									}),
									layout.Rigid(layout.Spacer{Width: 6}.Layout),
									layout.Flexed(1, func(gtx C) D {
										return layout.Inset{Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
											gtx.Constraints.Max.Y = gtx.Dp(140)
											hint := "Mesaj yaz"
											if len(s.Attach) > 0 {
												hint = "Açıklama ekle (isteğe bağlı) — Enter ile gönder"
											}
											return u.editor(gtx, &u.composer, hint)
										})
									}),
									layout.Rigid(layout.Spacer{Width: 6}.Layout),
									layout.Rigid(func(gtx C) D {
										col := colFaint // nothing to send yet
										if strings.TrimSpace(u.composer.Text()) != "" || len(s.Attach) > 0 {
											col = colAccent
										}
										return u.iconButton(gtx, &u.sendBt, icSend, 30, col, colHover)
									}),
								)
							})
						}),
					)
				})
			}),
		)
	})
}

// replyTo describes the message being answered, for sending.
func (u *UI) replyTo() *core.Reply {
	r := u.replying
	if r == nil {
		return nil
	}
	txt := firstOr(r.Text, firstOr(r.FileName, store.KindLabel[r.Kind]))
	if rs := []rune(txt); len(rs) > 160 {
		txt = string(rs[:160])
	}
	return &core.Reply{ID: r.ID, SenderRaw: r.SenderRaw, Sender: r.Sender, Text: txt}
}

// replyBar shows the message being answered above the input.
func (u *UI) replyBar(gtx C, s core.Snapshot) D {
	r := u.replying
	if r == nil {
		return D{}
	}
	if u.replyX.Clicked(gtx) {
		u.replying = nil
		return D{}
	}
	txt := firstOr(r.Text, firstOr(r.FileName, store.KindLabel[r.Kind]))
	col := hueFor(r.Sender)
	return layout.Inset{Bottom: 6}.Layout(gtx, func(gtx C) D {
		return surface(gtx, colInput, colBorder, 8, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D {
					return layout.Inset{Left: 12, Top: 6, Bottom: 7}.Layout(gtx, func(gtx C) D {
						return column(gtx, gtx.Dp(1),
							u.label(11.5, "Yanıtlanıyor · "+replyAuthor(s, *r), col, font.SemiBold, 1).Layout,
							u.label(12, oneLine(txt), colMuted, font.Normal, 1).Layout)
					})
				}),
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Right: 4}.Layout(gtx, func(gtx C) D {
						return u.iconButton(gtx, &u.replyX, icClose, 26, colMuted, colHover)
					})
				}),
			)
		})
	})
}

func firstOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// suggestions lists group members matching the "@query" being typed.
func (u *UI) suggestions(gtx C, s core.Snapshot, matches []core.Member) D {
	if len(matches) == 0 {
		return D{}
	}
	return layout.Inset{Bottom: 6}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(320))
		return surface(gtx, rgb(0x0B0B0D), rgb(0x232327), 8, func(gtx C) D {
			return layout.UniformInset(4).Layout(gtx, func(gtx C) D {
				var rows []layout.FlexChild
				for i, m := range matches {
					rows = append(rows, layout.Rigid(func(gtx C) D {
						cl := u.memberBt.get(m.JID)
						return cl.Layout(gtx, func(gtx C) D {
							bg := color.NRGBA{}
							if i == u.mention.sel || cl.Hovered() {
								bg = colSel
							}
							gtx.Constraints.Min.X = gtx.Constraints.Max.X
							return withBg(gtx, bg, 6, func(gtx C) D {
								return layout.Inset{Left: 8, Right: 10, Top: 5, Bottom: 5}.Layout(gtx, func(gtx C) D {
									return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
										layout.Rigid(func(gtx C) D { return u.avatar(gtx, s, memberKey(m), m.Name, 22) }),
										layout.Rigid(layout.Spacer{Width: 8}.Layout),
										layout.Flexed(1, u.label(12.5, m.Name, colText, font.Medium, 1).Layout),
									)
								})
							})
						})
					}))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
			})
		})
	})
}

// memberKey is the JID used for the member's avatar.
func memberKey(m core.Member) string { return m.JID }

func (u *UI) chips(gtx C, files []string) D {
	var kids []layout.FlexChild
	for i, f := range files {
		if i >= 6 {
			kids = append(kids, layout.Rigid(u.label(11.5, fmt.Sprintf("+%d", len(files)-6), colMuted, font.Medium, 1).Layout))
			break
		}
		kids = append(kids, layout.Rigid(func(gtx C) D {
			return layout.Inset{Right: 6}.Layout(gtx, func(gtx C) D {
				return surface(gtx, colSel, colBorder, 6, func(gtx C) D {
					return layout.Inset{Left: 8, Right: 2, Top: 2, Bottom: 2}.Layout(gtx, func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx C) D { return strokeIcon(gtx, 13, colMuted, icFile) }),
							layout.Rigid(layout.Spacer{Width: 5}.Layout),
							layout.Rigid(func(gtx C) D {
								gtx.Constraints.Max.X = gtx.Dp(150)
								return u.label(11.5, filepath.Base(f), colSoft, font.Medium, 1).Layout(gtx)
							}),
							layout.Rigid(func(gtx C) D { return u.iconButton(gtx, &u.chipX[i], icClose, 22, colMuted, colHover) }),
						)
					})
				})
			})
		}))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...)
}
