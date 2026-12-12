package ui

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	core "wa-lite/internal/app"
	"wa-lite/internal/platform/win32"
	"wa-lite/internal/store"
)

const railWidth = 68 // dp: the folded sidebar, one avatar wide

// wide lays w out at the sidebar's full width and shows the part that fits, so
// text is cut off by the moving edge instead of re-flowing while it folds.
func wide(gtx C, full int, w layout.Widget) D {
	vis := gtx.Constraints.Max.X
	gtx.Constraints.Min.X, gtx.Constraints.Max.X = full, full
	rec := op.Record(gtx.Ops)
	d := w(gtx)
	call := rec.Stop()
	defer clip.Rect{Max: image.Pt(vis, d.Size.Y)}.Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
	return D{Size: image.Pt(vis, d.Size.Y)}
}

// folding shows w while the sidebar is open and takes its height away as it folds.
func folding(gtx C, full int, t float32, w layout.Widget) D {
	if t >= 1 {
		return D{}
	}
	rec := op.Record(gtx.Ops)
	d := wide(gtx, full, w)
	call := rec.Stop()
	if d.Size.Y == 0 {
		return d
	}
	d.Size.Y = int(float32(d.Size.Y)*(1-t) + .5)
	defer clip.Rect{Max: d.Size}.Push(gtx.Ops).Pop()
	if t > 0 {
		defer paint.PushOpacity(gtx.Ops, max(1-2*t, 0)).Pop()
	}
	call.Add(gtx.Ops)
	return d
}

// sidebar is the chat list. full is its open width; t runs from 0 (open) to 1
// (folded to a rail). Both ends are the same layout: avatars and icons keep
// their place, words fade and go under the edge.
func (u *UI) sidebar(gtx C, s core.Snapshot, full int, t float32) D {
	for {
		if _, ok := u.search.Update(gtx); !ok {
			break
		}
	}
	if u.sbToggle.Clicked(gtx) {
		u.toggleSidebar()
	}
	if u.railFind.Clicked(gtx) {
		u.findChat(gtx)
	}
	if u.collapsed {
		u.chatPick = nil
	}
	if u.archBack.Clicked(gtx) {
		u.filter = 0
		u.a.ShowArchive(false)
	}
	if u.archOpen.Clicked(gtx) {
		u.filter = 0
		u.a.ShowArchive(true)
	}
	for i := range u.filterBt {
		if u.filterBt[i].Clicked(gtx) {
			u.filter = i
		}
	}

	q := strings.ToLower(strings.TrimSpace(u.search.Text()))
	chats := u.visibleChats(s, q)
	showArchive := !s.ArchiveView && s.ArchivedCount > 0 && q == "" && u.filter == 0

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			if u.chatPick != nil {
				return wide(gtx, full, u.chatPickBar)
			}
			return wide(gtx, full, func(gtx C) D { return u.sidebarHeader(gtx, s, t) })
		}),
		layout.Rigid(func(gtx C) D { return u.searchBox(gtx, full, t) }),
		layout.Rigid(func(gtx C) D {
			if s.ArchiveView {
				return D{}
			}
			return folding(gtx, full, t, u.filterBar)
		}),
		layout.Flexed(1, func(gtx C) D {
			if len(chats) == 0 && !showArchive {
				return wide(gtx, full, func(gtx C) D {
					return layout.Inset{Top: 20, Left: 16, Right: 16}.Layout(gtx, func(gtx C) D {
						msg := "Sohbetler telefondan yükleniyor…"
						switch {
						case q != "" || u.filter != 0:
							msg = "Sonuç yok"
						case s.ArchiveView:
							msg = "Arşiv boş"
						}
						return u.label(12, msg, faded(colFaint, 1-2*t), font.Normal, 0).Layout(gtx)
					})
				})
			}
			n := len(chats)
			if showArchive {
				n++
			}
			d := layout.Inset{Top: 4, Bottom: 6}.Layout(gtx, func(gtx C) D {
				ls := material.List(u.th, &u.chatList)
				styleScroll(&ls)
				ls.AnchorStrategy = material.Overlay // takes no width from the rows
				return ls.Layout(gtx, n, func(gtx C, i int) D {
					if showArchive {
						if i == 0 {
							return u.archiveRow(gtx, s.ArchivedCount, full, t)
						}
						i--
					}
					return u.chatRow(gtx, s, chats[i], chats[i].JID == s.Selected, full, t)
				})
			})
			// paging: fetch the next page when the end comes into view
			if p := u.chatList.Position; s.ChatsMore && p.First+p.Count >= n-8 {
				u.loadMoreChats(false)
			}
			return d
		}),
		layout.Rigid(func(gtx C) D { return folding(gtx, full, t, func(gtx C) D { return u.updateBar(gtx, s) }) }),
	)
}

// searchBox narrows with the sidebar until only its magnifier is left; a click
// there opens the sidebar again.
func (u *UI) searchBox(gtx C, full int, t float32) D {
	return layout.Inset{Left: 12, Right: 12, Bottom: 8}.Layout(gtx, func(gtx C) D {
		inner := full - gtx.Dp(24)
		box := func(gtx C) D {
			return surface(gtx, colInput, colBorder, 7, func(gtx C) D {
				return wide(gtx, inner, func(gtx C) D {
					left := unit.Dp(lerp(9, (railWidth-24-15)/2.0, t))
					return layout.Inset{Left: left, Right: 10, Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx C) D { return strokeIcon(gtx, 15, colFaint, icSearch) }),
							layout.Rigid(layout.Spacer{Width: 14}.Layout),
							layout.Flexed(1, func(gtx C) D {
								if t > 0 { // keep the line's height without the text showing in the rail
									defer paint.PushOpacity(gtx.Ops, max(1-2*t, 0)).Pop()
								}
								return u.editor(gtx, &u.search, "Ara")
							}),
							layout.Rigid(func(gtx C) D {
								if u.search.Len() > 0 {
									return D{}
								}
								return u.label(10.5, "Ctrl K", faded(colFaint, 1-2*t), font.Medium, 1).Layout(gtx)
							}),
						)
					})
				})
			})
		}
		if !u.collapsed {
			return box(gtx)
		}
		d := box(gtx)
		u.railFind.Layout(gtx, func(gtx C) D { return D{Size: d.Size} })
		return d
	})
}

// updateBar offers a downloaded new release at the foot of the sidebar.
func (u *UI) updateBar(gtx C, s core.Snapshot) D {
	if s.UpdateTag == "" {
		return D{}
	}
	if u.updateBt.Clicked(gtx) && !s.Updating {
		go func() {
			if u.a.ApplyUpdate() {
				win32.Quit() // the new version is starting and waits for this one to exit
				u.a.Shutdown()
				os.Exit(0)
			}
		}()
	}
	return layout.Inset{Left: 12, Right: 12, Top: 4, Bottom: 12}.Layout(gtx, func(gtx C) D {
		return surface(gtx, colInput, colBorder, 7, func(gtx C) D {
			return layout.Inset{Left: 12, Right: 6, Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D {
						return column(gtx, 1,
							u.label(12, "Yeni sürüm hazır", colText, font.Medium, 1).Layout,
							u.label(11, s.UpdateTag, colFaint, font.Normal, 1).Layout,
						)
					}),
					layout.Rigid(func(gtx C) D {
						txt := "Güncelle"
						if s.Updating {
							txt = "Güncelleniyor…"
						}
						cl := &u.updateBt
						return cl.Layout(gtx, func(gtx C) D {
							return withBg(gtx, hoverBg(gtx, cl, colAccent, mix(colAccent, colWhite, .12), mix(colAccent, colWhite, .2)), 6, func(gtx C) D {
								return layout.Inset{Left: 12, Right: 12, Top: 6, Bottom: 6}.Layout(gtx,
									u.label(12, txt, colWhite, font.Medium, 1).Layout)
							})
						})
					}),
				)
			})
		})
	})
}

// visibleChats applies the search text and the filter tab.
func (u *UI) visibleChats(s core.Snapshot, q string) []store.Chat {
	if q == "" && u.filter == 0 {
		return s.Chats
	}
	if s.ChatsMore { // these must see every chat, not just the loaded pages
		u.loadMoreChats(true)
	}
	var f []store.Chat
	for _, c := range s.Chats {
		switch {
		case u.filter == 1 && c.Unread == 0:
			continue
		case u.filter == 2 && !isGroup(c.JID):
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(c.Name), q) && !strings.Contains(c.JID, q) {
			continue
		}
		f = append(f, c)
	}
	return f
}

// filterBar is the row of tabs under the search box.
func (u *UI) filterBar(gtx C) D {
	names := [3]string{"Tümü", "Okunmamış", "Gruplar"}
	var kids []layout.FlexChild
	for i := range names {
		kids = append(kids, layout.Rigid(func(gtx C) D {
			cl := &u.filterBt[i]
			return layout.Inset{Right: 4}.Layout(gtx, func(gtx C) D {
				return cl.Layout(gtx, func(gtx C) D {
					bg, col := color.NRGBA{}, colMuted
					switch {
					case u.filter == i:
						bg, col = colSel, colText
					default:
						bg = hoverBg(gtx, cl, bg, colHover, colSel)
					}
					return withBg(gtx, bg, 6, func(gtx C) D {
						return layout.Inset{Left: 9, Right: 9, Top: 4, Bottom: 4}.Layout(gtx,
							u.label(11.5, names[i], col, font.Medium, 1).Layout)
					})
				})
			})
		}))
	}
	return layout.Inset{Left: 12, Right: 12, Bottom: 6}.Layout(gtx, func(gtx C) D {
		return layout.Flex{}.Layout(gtx, kids...)
	})
}

// archiveRow opens the archive from the top of the list.
func (u *UI) archiveRow(gtx C, n, full int, t float32) D {
	cl := &u.archOpen
	return layout.Inset{Left: 6, Right: 6, Top: 1, Bottom: 1}.Layout(gtx, func(gtx C) D {
		inner := full - gtx.Dp(12)
		return cl.Layout(gtx, func(gtx C) D {
			return withBg(gtx, hoverBg(gtx, cl, color.NRGBA{}, colHover, colSel), 7, func(gtx C) D {
				return wide(gtx, inner, func(gtx C) D {
					left := unit.Dp(lerp(17, 18, t)) // centred on the avatars below
					return layout.Inset{Left: left, Right: 12, Top: 9, Bottom: 9}.Layout(gtx, func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx C) D { return strokeIcon(gtx, 20, colMuted, icArchive) }),
							layout.Rigid(layout.Spacer{Width: 19}.Layout),
							layout.Flexed(1, u.label(13, "Arşivlenenler", faded(colSoft, 1-2*t), font.Medium, 1).Layout),
							layout.Rigid(u.label(11.5, strconv.Itoa(n), faded(colFaint, 1-2*t), font.Medium, 1).Layout),
						)
					})
				})
			})
		})
	})
}

func toggleFile() string { return filepath.Join(core.DataDir(), "sidebar-collapsed") }

func loadCollapsed() bool {
	_, err := os.Stat(toggleFile())
	return err == nil
}

// toggleSidebar collapses or expands the sidebar and remembers the choice.
func (u *UI) toggleSidebar() {
	u.collapsed = !u.collapsed
	if u.collapsed {
		u.filter = 0 // the rail cannot show that some chats are left out
		u.search.SetText("")
		os.WriteFile(toggleFile(), nil, 0o600)
	} else {
		os.Remove(toggleFile())
	}
}

// shortcuts handles window-wide keys: Ctrl+B folds the sidebar, Ctrl+K
// searches, Ctrl+plus/minus/0 change the size of everything.
func (u *UI) shortcuts(gtx C) {
	for _, tag := range []event.Tag{&u.composer, &u.search} {
		for {
			ev, ok := gtx.Event(
				key.Filter{Focus: tag, Name: "B", Required: key.ModShortcut},
				key.Filter{Focus: tag, Name: "K", Required: key.ModShortcut},
				key.Filter{Focus: tag, Name: "+", Required: key.ModShortcut, Optional: key.ModShift},
				key.Filter{Focus: tag, Name: "=", Required: key.ModShortcut, Optional: key.ModShift},
				key.Filter{Focus: tag, Name: "-", Required: key.ModShortcut},
				key.Filter{Focus: tag, Name: "0", Required: key.ModShortcut},
			)
			if !ok {
				break
			}
			if e, ok := ev.(key.Event); ok && e.State == key.Press {
				switch e.Name {
				case "B":
					u.toggleSidebar()
				case "+", "=":
					u.setZoom(u.zoom + .1)
				case "-":
					u.setZoom(u.zoom - .1)
				case "0":
					u.setZoom(1)
				default:
					u.findChat(gtx)
				}
			}
		}
	}
}

// findChat opens the sidebar and puts the cursor in the search box.
func (u *UI) findChat(gtx C) {
	if u.collapsed {
		u.toggleSidebar()
	}
	gtx.Execute(key.FocusCmd{Tag: &u.search})
}

func (u *UI) loadMoreChats(all bool) {
	if u.loadingChats.Swap(true) {
		return
	}
	go func() {
		defer u.loadingChats.Store(false)
		u.a.LoadMoreChats(all)
	}()
}

func (u *UI) sidebarHeader(gtx C, s core.Snapshot, t float32) D {
	return layout.Inset{Left: unit.Dp(lerp(10, (railWidth-30)/2.0, t)), Right: 14, Top: 10, Bottom: 8}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				if s.ArchiveView {
					return u.iconButton(gtx, &u.archBack, icBack, 30, colSoft, colHover)
				}
				return u.iconButton(gtx, &u.sbToggle, icSidebar, 30, colMuted, colHover)
			}),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Flexed(1, func(gtx C) D {
				name := "Sohbetler"
				if s.ArchiveView {
					name = "Arşiv"
				}
				return u.label(13.5, name, faded(colText, 1-2*t), font.SemiBold, 1).Layout(gtx)
			}),
			layout.Rigid(func(gtx C) D {
				// nothing while connected; only a problem is worth showing
				if s.Status == core.StatusOnline {
					return D{}
				}
				return u.label(11, s.Status, faded(colFaint, 1-2*t), font.Medium, 1).Layout(gtx)
			}),
		)
	})
}

func (u *UI) chatRow(gtx C, s core.Snapshot, c store.Chat, selected bool, full int, t float32) D {
	words := 1 - 2*t // how visible the text is
	cl := u.rowClicks.get(c.JID)
	dragging := u.ctx.pdLive && u.ctx.pdKey == c.JID
	_, ticked := u.chatPick[c.JID]
	if cl.Clicked(gtx) && !dragging && gtx.Now.Sub(u.ctx.pdEnd) > 400*time.Millisecond {
		if u.chatPick != nil {
			u.toggleChatPick(c)
			ticked = !ticked
			gtx.Execute(op.InvalidateCmd{}) // the count above is drawn already
		} else if !selected {
			u.a.SelectChat(c.JID)
		}
	}
	return layout.Inset{Left: 6, Right: 6, Top: 1, Bottom: 1}.Layout(gtx, func(gtx C) D {
		inner := full - gtx.Dp(12)
		d := cl.Layout(gtx, func(gtx C) D {
			bg := color.NRGBA{}
			switch {
			case dragging:
				bg = colSel
			case ticked, selected && u.chatPick == nil:
				bg = colSel
			default:
				bg = hoverBg(gtx, cl, bg, colHover, colSel)
			}
			row := func(gtx C) D {
				return layout.Inset{Left: unit.Dp(lerp(8, 9, t)), Right: 10, Top: 8, Bottom: 8}.Layout(gtx, func(gtx C) D {
					nameW, prevCol := font.Medium, colMuted
					if c.Unread > 0 {
						nameW, prevCol = font.SemiBold, colSoft
					}
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							if u.chatPick == nil {
								return D{}
							}
							return layout.Inset{Right: 8}.Layout(gtx, func(gtx C) D { return tickBox(gtx, ticked) })
						}),
						layout.Rigid(func(gtx C) D { return u.rowAvatar(gtx, s, c, t) }),
						layout.Rigid(layout.Spacer{Width: 10}.Layout),
						layout.Flexed(1, func(gtx C) D {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx C) D {
									return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
										layout.Flexed(1, u.label(13, c.Name, faded(colText, words), nameW, 1).Layout),
										layout.Rigid(layout.Spacer{Width: 8}.Layout),
										layout.Rigid(func(gtx C) D {
											if !c.Pinned {
												return D{}
											}
											return layout.Inset{Right: 5}.Layout(gtx, func(gtx C) D { return strokeIcon(gtx, 12, faded(colMuted, words), icPin) })
										}),
										layout.Rigid(u.label(11, listTime(c.LastTS), faded(colFaint, words), font.Normal, 1).Layout),
									)
								}),
								layout.Rigid(layout.Spacer{Height: 3}.Layout),
								layout.Rigid(func(gtx C) D {
									return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
										layout.Flexed(1, u.label(12, oneLine(c.LastText), faded(prevCol, words), font.Normal, 1).Layout),
										layout.Rigid(func(gtx C) D { return u.unreadBadge(gtx, c.Unread, words) }),
									)
								}),
							)
						}),
					)
				})
			}
			return withBg(gtx, bg, unit.Dp(lerp(6, 9, t)), func(gtx C) D { return wide(gtx, inner, row) })
		})
		u.watchChat(gtx, c, d.Size)
		if dragging {
			u.dropLine(gtx, d.Size.Y+gtx.Dp(2))
		}
		return d
	})
}

// dropLine marks where a dragged pinned chat will land.
func (u *UI) dropLine(gtx C, rowH int) {
	steps := int(math.Round(float64(u.ctx.pdDy) / float64(rowH)))
	if steps == 0 {
		return
	}
	y := steps * rowH
	if steps > 0 {
		y += rowH - gtx.Dp(2)
	}
	t := offset(gtx, image.Pt(gtx.Dp(8), y))
	fillRR(gtx, image.Pt(gtx.Constraints.Max.X-gtx.Dp(16), gtx.Dp(2)), colAccent, 1)
	t()
}

// rowAvatar is the avatar of a chat row. In the rail, where the count has gone
// under the edge, a dot on it says there is something unread.
func (u *UI) rowAvatar(gtx C, s core.Snapshot, c store.Chat, t float32) D {
	d := u.avatar(gtx, s, c.JID, c.Name, 38)
	if c.Unread > 0 && t > .3 {
		k := (t - .3) / .7
		r, ring := float32(gtx.Dp(5))*k, float32(gtx.Dp(2))*k
		at := image.Pt(d.Size.X-gtx.Dp(5), gtx.Dp(5))
		disc := func(r float32, col color.NRGBA) {
			p := int(r + .5)
			b := image.Rect(at.X-p, at.Y-p, at.X+p, at.Y+p)
			paint.FillShape(gtx.Ops, col, clip.Ellipse(b).Op(gtx.Ops))
		}
		disc(r+ring, colSurface)
		disc(r, colAccent)
	}
	return d
}

func (u *UI) unreadBadge(gtx C, n int, alpha float32) D {
	if n == 0 {
		return D{}
	}
	return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D {
		return withBg(gtx, faded(colAccent, alpha), 8, func(gtx C) D {
			return layout.Inset{Left: 6, Right: 6, Top: 1, Bottom: 1}.Layout(gtx,
				u.label(10.5, strconv.Itoa(n), faded(colWhite, alpha), font.SemiBold, 1).Layout)
		})
	})
}

// avatar draws a round profile picture, or coloured initials while there is none.
func (u *UI) avatar(gtx C, s core.Snapshot, jid, name string, size unit.Dp) D {
	px := gtx.Dp(size)
	sz := image.Pt(px, px)
	online := 0
	if s.Status == core.StatusOnline {
		online = 1 // refetch once connected
	}
	k := fmt.Sprintf("a:%s:%d:%d:%d", jid, px, core.AvatarVersion(jid), online)
	e := u.imgs.get(k, func() (image.Image, error) { return u.a.Avatar(jid, px) })
	defer clip.Ellipse{Max: sz}.Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(sz)
	if e.ok {
		widget.Image{Src: e.op, Fit: widget.Fill}.Layout(gtx)
		return D{Size: sz}
	}
	paint.Fill(gtx.Ops, hueFor(jid))
	layout.Center.Layout(gtx, u.label(unit.Sp(float32(size)*0.38), initials(name), colWhite, font.SemiBold, 1).Layout)
	return D{Size: sz}
}
