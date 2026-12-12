package ui

import (
	"image"
	"sync/atomic"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"gioui.org/x/richtext"

	core "wa-lite/internal/app"
	"wa-lite/internal/store"
)

// UI holds widget state that must persist between frames.
type UI struct {
	a    *core.App
	th   *material.Theme
	imgs *imgCache
	anim *anims // animated stickers
	zoom float32
	dlg  *dialog

	// sidebar
	chatList     widget.List
	search       widget.Editor
	rowClicks    clickables
	loadingChats atomic.Bool

	// open chat
	shownChat   string
	msgList     widget.List
	firstMsgID  string // to keep the view still when older messages are prepended
	anchorKey   string
	loadingMsgs atomic.Bool
	mediaBt     clickables
	saveBt      clickables
	rich        map[string]*richtext.InteractiveText
	msel        msgSel
	rows        []row      // message rows built from rowsFor
	rowsFor     *store.Msg // first element of the snapshot slice rows came from
	rowsLen     int

	// composer
	picked     map[string]store.Msg // messages ticked in selection mode; nil when it is off
	pickBt     clickables
	pkX        widget.Clickable
	pkCopy     widget.Clickable
	pkDel      widget.Clickable
	gut        unit.Dp // space beside the conversation column
	hoverMsg   string  // message row under the pointer
	hoverTags  map[string]*byte
	reactBt    clickables
	chatPick   map[string]store.Chat // chats ticked in the sidebar; nil when off
	cpX, cpDel widget.Clickable
	cpArch     widget.Clickable
	cpRead     widget.Clickable

	composer widget.Editor
	attachBt widget.Clickable
	chipX    []widget.Clickable
	picking  atomic.Bool
	pasted   chan string // clipboard text, inserted on the UI goroutine
	mention  mentionState
	memberBt clickables
	editing  *store.Msg // own message being edited in the composer
	replying *store.Msg // message being answered in the composer
	replyX   widget.Clickable
	ctx      ctxMenu

	// jumping to a quoted message
	jump      string // id of the message to scroll to
	jumpTries int
	hlID      string // message being highlighted
	hlAt      time.Time
	quoteBt   clickables

	// sidebar
	collapsed bool
	fold      spring // 0 open, 1 folded to the rail
	railFind  widget.Clickable
	filter    int // 0 all, 1 unread, 2 groups
	sbToggle  widget.Clickable
	archBack  widget.Clickable
	archOpen  widget.Clickable
	filterBt  [3]widget.Clickable

	// stickers
	stickerOpen bool
	stickers    []string // saved here or starred on the phone
	stickBt     clickables
	stickAdd    widget.Clickable
	stickToggle widget.Clickable
	sendBt      widget.Clickable
	updateBt    widget.Clickable
	stickList   widget.List

	// image viewer
	lb                          *store.Msg
	lbBack, lbSave, lbOpen, lbX widget.Clickable

	// login
	qrCode string
	qrOp   paint.ImageOp
}

// New creates the UI for a; invalidate requests a redraw.
func New(a *core.App, invalidate func()) *UI {
	u := &UI{
		a:         a,
		th:        newTheme(),
		imgs:      newImgCache(invalidate),
		rowClicks: clickables{},
		mediaBt:   clickables{},
		saveBt:    clickables{},
		memberBt:  clickables{},
		rich:      map[string]*richtext.InteractiveText{},
		pasted:    make(chan string, 4),
		mention:   newMention(),
		quoteBt:   clickables{},
		stickBt:   clickables{},
		collapsed: loadCollapsed(),
		pickBt:    clickables{},
		reactBt:   clickables{},
		hoverTags: map[string]*byte{},
		anim:      newAnims(invalidate, a.Focused),
		zoom:      loadZoom(),
	}
	u.ctx.emo = clickables{}
	u.stickList.Axis = layout.Vertical
	u.chatList.Axis = layout.Vertical
	u.msgList.Axis = layout.Vertical
	u.msgList.ScrollToEnd = true
	u.search.SingleLine = true
	u.composer.Submit = true
	return u
}

// Layout draws one frame.
func (u *UI) Layout(gtx C) D {
	gtx = u.scaled(gtx)
	u.imgs.nextFrame()
	u.anim.nextFrame()
	pruneFades(gtx.Now)
	paint.Fill(gtx.Ops, colBg)
	s := u.a.Snapshot()

	if !s.Ready || !s.LoggedIn {
		return u.login(gtx, s)
	}
	if s.Selected != "" && u.a.Focused() {
		for _, c := range s.Chats {
			if c.JID == s.Selected && c.Unread > 0 {
				go u.a.MarkRead(c.JID)
			}
		}
	}

	u.dialogKeys(gtx)
	u.shortcuts(gtx)
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx C) D { return u.panes(gtx, s) }),
		layout.Expanded(func(gtx C) D { return u.ctxLayer(gtx, s) }),
		layout.Expanded(func(gtx C) D {
			if u.lb == nil {
				return D{}
			}
			return u.lightbox(gtx)
		}),
		layout.Expanded(u.dialogLayer),
		layout.Expanded(func(gtx C) D { return u.toast(gtx, s.Toast) }),
	)
}

// card is the chat panel: a rounded, hairline-bordered surface floating on the
// window background, like Linear's main pane.
func (u *UI) card(gtx C, s core.Snapshot) D {
	sz := gtx.Constraints.Max
	rect := image.Rectangle{Max: sz}
	r := gtx.Dp(10)
	ringRR(gtx, sz, colCard, colBorder, r)
	func() {
		defer clip.UniformRRect(rect, r).Push(gtx.Ops).Pop()
		gtx.Constraints = layout.Exact(sz)
		u.chat(gtx, s)
	}()
	return D{Size: sz}
}

func (u *UI) toast(gtx C, msg string) D {
	if msg == "" {
		return D{}
	}
	return layout.S.Layout(gtx, func(gtx C) D {
		return layout.Inset{Bottom: 78}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(360))
			return surface(gtx, rgb(0x0B0B0D), rgb(0x2A2A2F), 7, func(gtx C) D {
				return layout.Inset{Left: 10, Right: 11, Top: 5, Bottom: 5}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return strokeIcon(gtx, 13, colAccent, icCheck) }),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Rigid(func(gtx C) D {
							l := u.label(11.5, msg, colSoft, font.Medium, 1)
							l.Truncator = "…"
							return l.Layout(gtx)
						}),
					)
				})
			})
		})
	})
}

// panes lays out the sidebar and the chat card. Folding the sidebar moves one
// edge: the sidebar narrows to a rail of avatars and the card takes the room.
func (u *UI) panes(gtx C, s core.Snapshot) D {
	full, rail := sidebarWidth(gtx, gtx.Constraints.Max), gtx.Dp(railWidth)
	t := u.fold.value(gtx, u.collapsed)
	w := int(lerp(float32(full), float32(rail), t) + 0.5)
	h := gtx.Constraints.Max.Y

	func() {
		defer clip.Rect{Max: image.Pt(w, h)}.Push(gtx.Ops).Pop()
		g := gtx
		g.Constraints = layout.Exact(image.Pt(w, h))
		u.sidebar(g, s, full, t)
	}()

	defer op.Offset(image.Pt(w, 0)).Push(gtx.Ops).Pop()
	g := gtx
	g.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X-w, h))
	layout.Inset{Right: 8, Bottom: 8}.Layout(g, func(gtx C) D { return u.card(gtx, s) })
	return D{Size: gtx.Constraints.Max}
}
