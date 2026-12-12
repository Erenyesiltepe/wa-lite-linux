package ui

import (
	"image"
	"image/color"
	"io"
	"math"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/widget"

	core "wa-lite/internal/app"
	"wa-lite/internal/store"
)

// editWindow is how long WhatsApp lets you edit a sent message.
const editWindow = 15 * time.Minute

// Swipe-to-reply distances, in dp.
const (
	swipeTrigger = 34
	swipeMax     = 46
)

// ctxMenu is the right-click menu on a message, plus the swipe-to-reply drag.
type ctxMenu struct {
	open       bool
	msg        store.Msg
	pos        image.Point
	rect       image.Rectangle // last drawn menu, to tell clicks inside from outside
	target     *store.Msg      // message under the pointer when the right button went down
	chat       *store.Chat     // chat the menu is open for (sidebar), else msg
	chatTarget *store.Chat     // chat row under the pointer when the right button went down
	tags       map[string]*byte
	btn        [12]widget.Clickable
	last       image.Point // last press anywhere, in window coordinates

	// reactions at the top of a message's menu
	emo       clickables
	emoMore   widget.Clickable
	allEmoji  bool // the full set is open
	emojiOnly bool // opened from the smiley: no actions below

	// reordering: a pinned chat being dragged up or down the sidebar
	pdKey   string
	pdY0    float32
	pdDy    float32
	pdStart bool
	pdLive  bool
	pdEnd   time.Time

	// swipe: a message being dragged to the right
	swKey   string
	swX0    float32
	swY0    float32
	swDx    float32
	swLive  bool
	swStart bool // swX0/swY0 hold the first drag position
}

func (u *UI) swipeDx(m store.Msg) float32 {
	if u.ctx.swLive && u.ctx.swKey == m.Key() {
		return u.ctx.swDx
	}
	return 0
}

// watch makes a message react to the right button (menu) and to a rightward
// drag (reply). It sits above the message and lets every event through, so
// text selection and links keep working.
func (u *UI) watch(gtx C, m store.Msg, size image.Point) {
	c := &u.ctx
	if c.tags == nil {
		c.tags = map[string]*byte{}
	}
	k := m.Key()
	tag := c.tags[k]
	if tag == nil {
		tag = new(byte)
		c.tags[k] = tag
	}
	canSwipe := canReply(m)
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: tag,
			Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch e.Kind {
		case pointer.Press:
			if e.Buttons.Contain(pointer.ButtonSecondary) {
				mm := m
				c.target = &mm
			} else if canSwipe && e.Buttons.Contain(pointer.ButtonPrimary) {
				c.swKey, c.swDx, c.swLive, c.swStart = k, 0, false, false
			}
		case pointer.Drag:
			if c.swKey != k || !canSwipe {
				continue
			}
			// Drag positions are not in the same space as Press/Release in
			// this Gio version, so measure from the first drag event.
			if !c.swStart {
				c.swX0, c.swY0, c.swStart = e.Position.X, e.Position.Y, true
				continue
			}
			dx, dy := e.Position.X-c.swX0, e.Position.Y-c.swY0
			if dy < 0 {
				dy = -dy
			}
			if !c.swLive && (dy > float32(gtx.Dp(14)) || dx < -float32(gtx.Dp(6))) {
				c.swKey = "" // a vertical or leftward drag: leave it to text selection
				continue
			}
			if dx > float32(gtx.Dp(10)) {
				c.swLive = true
			}
			if c.swLive {
				c.swDx = min(max(dx, 0), float32(gtx.Dp(swipeMax)))
			}
		case pointer.Release:
			if c.swKey == k && c.swLive && c.swDx >= float32(gtx.Dp(swipeTrigger)) {
				u.startReply(gtx, m)
			}
			c.swKey, c.swLive, c.swDx = "", false, 0
		case pointer.Cancel:
			c.swKey, c.swLive, c.swDx = "", false, 0
		}
	}
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, tag)
}

func canReply(m store.Msg) bool { return m.Kind != store.KindDeleted && m.Kind != store.KindViewOnce }
func canCopy(m store.Msg) bool  { return m.Text != "" && m.Kind != store.KindDeleted }
func canRevoke(m store.Msg) bool {
	return m.FromMe && m.Kind != store.KindDeleted && m.State == store.StateOK
}
func canEdit(m store.Msg) bool {
	return m.FromMe && m.Kind == store.KindText && m.State == store.StateOK &&
		time.Since(time.Unix(m.TS, 0)) < editWindow
}

// startReply quotes m in the composer.
func (u *UI) startReply(gtx C, m store.Msg) {
	u.replying, u.editing = &m, nil
	gtx.Execute(key.FocusCmd{Tag: &u.composer})
}

// replyAuthor is the name shown for the author of m.
func replyAuthor(s core.Snapshot, m store.Msg) string {
	switch {
	case m.FromMe:
		return "Sen"
	case m.SenderName != "":
		return m.SenderName
	}
	for _, c := range s.Chats {
		if c.JID == m.Chat {
			return c.Name
		}
	}
	return ""
}

type menuAction struct {
	label  string
	danger bool
	run    func(gtx C)
}

func (u *UI) menuActions(m store.Msg) []menuAction {
	var out []menuAction
	if canReply(m) {
		out = append(out, menuAction{label: "Yanıtla", run: func(gtx C) { u.startReply(gtx, m) }})
	}
	if m.Kind == store.KindImage || m.Kind == store.KindSticker {
		out = append(out, menuAction{label: "Resmi kopyala", run: func(gtx C) { go u.a.CopyImage(m) }})
	}
	if m.Kind == store.KindSticker {
		out = append(out, menuAction{label: "Çıkartmalarıma ekle", run: func(gtx C) { go u.a.SaveSticker(m) }})
	}
	if m.Kind == store.KindImage || m.Kind == store.KindVideo || m.Kind == store.KindDoc {
		out = append(out, menuAction{label: "Kaydet", run: func(gtx C) { go u.a.SaveMedia(m) }})
	}
	if canCopy(m) {
		lbl := "Kopyala"
		if m.Kind != store.KindText {
			lbl = "Metni kopyala"
		}
		out = append(out, menuAction{label: lbl, run: func(gtx C) {
			gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(m.Text))})
		}})
	}
	if canEdit(m) {
		out = append(out, menuAction{label: "Düzenle", run: func(gtx C) {
			u.editing, u.replying = &m, nil
			u.composer.SetText(m.Text)
			n := len([]rune(m.Text))
			u.composer.SetCaret(n, n)
			gtx.Execute(key.FocusCmd{Tag: &u.composer})
		}})
	}
	out = append(out, menuAction{label: "Seç", run: func(gtx C) {
		u.picked = map[string]store.Msg{m.Key(): m}
		gtx.Execute(key.FocusCmd{Tag: &u.composer}) // so Esc, Ctrl+C and Delete reach us
	}})
	out = append(out, menuAction{label: "Sil", danger: true, run: func(gtx C) { u.askDelete([]store.Msg{m}) }})
	return out
}

// watchChat makes a sidebar row open the chat menu on right click.
func (u *UI) watchChat(gtx C, ch store.Chat, size image.Point) {
	c := &u.ctx
	if c.tags == nil {
		c.tags = map[string]*byte{}
	}
	k := "chat:" + ch.JID
	tag := c.tags[k]
	if tag == nil {
		tag = new(byte)
		c.tags[k] = tag
	}
	rowH := float32(size.Y + gtx.Dp(2))
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: tag,
			Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch e.Kind {
		case pointer.Press:
			if e.Buttons.Contain(pointer.ButtonSecondary) {
				cc := ch
				c.chatTarget = &cc
			} else if ch.Pinned && e.Buttons.Contain(pointer.ButtonPrimary) {
				c.pdKey, c.pdDy, c.pdStart, c.pdLive = ch.JID, 0, false, false
			}
		case pointer.Drag:
			if c.pdKey != ch.JID {
				continue
			}
			if !c.pdStart { // drag positions need a reference of their own
				c.pdY0, c.pdStart = e.Position.Y, true
				continue
			}
			c.pdDy = e.Position.Y - c.pdY0
			if c.pdDy > float32(gtx.Dp(6)) || c.pdDy < -float32(gtx.Dp(6)) {
				c.pdLive = true
			}
		case pointer.Release:
			if c.pdKey == ch.JID && c.pdLive {
				if steps := int(math.Round(float64(c.pdDy / rowH))); steps != 0 {
					go u.a.MovePinned(ch.JID, steps)
				}
				c.pdEnd = gtx.Now
			}
			c.pdKey, c.pdLive, c.pdDy = "", false, 0
		case pointer.Cancel:
			c.pdKey, c.pdLive, c.pdDy = "", false, 0
		}
	}
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, tag)
}

func (u *UI) chatActions(ch store.Chat) []menuAction {
	var out []menuAction
	if ch.Unread > 0 {
		out = append(out, menuAction{label: "Okundu işaretle", run: func(gtx C) { go u.a.MarkRead(ch.JID) }})
	}
	if !ch.Archived {
		l := "Sabitle"
		if ch.Pinned {
			l = "Sabitlemeyi kaldır"
		}
		out = append(out, menuAction{label: l, run: func(gtx C) { go u.a.PinChat(ch.JID, !ch.Pinned) }})
	}
	l := "Arşivle"
	if ch.Archived {
		l = "Arşivden çıkar"
	}
	out = append(out, menuAction{label: l, run: func(gtx C) { go u.a.ArchiveChat(ch.JID, !ch.Archived, ch.LastTS) }})
	out = append(out, menuAction{label: "Seç", run: func(gtx C) {
		u.chatPick = map[string]store.Chat{ch.JID: ch}
		if u.collapsed { // the rail has no room for ticks
			u.toggleSidebar()
		}
		gtx.Execute(key.FocusCmd{Tag: &u.composer})
	}})
	l = "Sohbeti sil"
	if isGroup(ch.JID) {
		l = "Sohbeti temizle"
	}
	out = append(out, menuAction{label: l, danger: true, run: func(gtx C) { u.askRemoveChats([]store.Chat{ch}) }})
	return out
}

// ctxLayer opens and closes the menu and draws it above everything else.
func (u *UI) ctxLayer(gtx C, s core.Snapshot) D {
	size := gtx.Constraints.Max
	c := &u.ctx
	// Whole-window watcher: gives window coordinates for the click.
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: c, Kinds: pointer.Press})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		pt := e.Position.Round()
		c.last = pt
		if c.open && pt.In(c.rect) {
			continue
		}
		c.open, c.allEmoji, c.emojiOnly = false, false, false
		if e.Buttons.Contain(pointer.ButtonSecondary) {
			switch {
			case c.chatTarget != nil:
				c.open, c.chat, c.pos = true, c.chatTarget, pt
			case c.target != nil:
				c.open, c.chat, c.msg, c.pos = true, nil, *c.target, pt
			}
		}
		c.target, c.chatTarget = nil, nil
	}
	c.target, c.chatTarget = nil, nil
	func() {
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
		defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, c)
	}()
	if !c.open {
		return D{Size: size}
	}
	for {
		ev, ok := gtx.Event(key.Filter{Focus: &u.composer, Name: key.NameEscape})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			c.open = false
		}
	}

	var acts []menuAction
	if c.chat != nil {
		acts = u.chatActions(*c.chat)
	} else if !c.emojiOnly && !c.allEmoji {
		acts = u.menuActions(c.msg)
	}
	for i := range acts {
		if c.btn[i].Clicked(gtx) {
			acts[i].run(gtx)
			c.open = false
		}
	}
	react := c.chat == nil && canReact(c.msg)
	if react {
		for _, e := range moreEmoji { // holds the quick ones too
			if c.emo.get(e).Clicked(gtx) {
				m := c.msg
				go u.a.React(m, e)
				c.open = false
			}
		}
		if c.emoMore.Clicked(gtx) {
			c.allEmoji = true
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	if !c.open {
		return D{Size: size}
	}

	var items []layout.FlexChild
	if react {
		items = append(items, layout.Rigid(func(gtx C) D { return u.emojiPicker(gtx, c.msg, s.Own) }))
		if len(acts) > 0 {
			items = append(items, layout.Rigid(func(gtx C) D { return layout.Inset{Top: 4, Bottom: 4}.Layout(gtx, hline) }))
		}
	}
	for i, a := range acts {
		items = append(items, layout.Rigid(func(gtx C) D { return u.menuItem(gtx, &c.btn[i], a.label, a.danger) }))
	}
	w := gtx.Dp(180)
	if react {
		w = 7*gtx.Dp(32) + 2*gtx.Dp(4)
	}
	mg := gtx
	mg.Constraints = layout.Constraints{Max: image.Pt(w, size.Y)}
	rec := op.Record(gtx.Ops)
	d := surface(mg, rgb(0x0B0B0D), rgb(0x2A2A2F), 8, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.UniformInset(4).Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, items...)
		})
	})
	call := rec.Stop()
	x := max(min(c.pos.X, size.X-w-gtx.Dp(8)), 0)
	y := max(min(c.pos.Y, size.Y-d.Size.Y-gtx.Dp(8)), 0)
	c.rect = image.Rectangle{Max: d.Size}.Add(image.Pt(x, y))
	defer offset(gtx, image.Pt(x, y))()
	call.Add(gtx.Ops)
	return D{Size: size}
}

func (u *UI) menuItem(gtx C, cl *widget.Clickable, text string, danger bool) D {
	return cl.Layout(gtx, func(gtx C) D {
		bg := hoverBg(gtx, cl, color.NRGBA{}, colSel, colBorder)
		col := colText
		if danger {
			col = colRed
		}
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return withBg(gtx, bg, 6, func(gtx C) D {
			return layout.Inset{Left: 10, Right: 10, Top: 6, Bottom: 6}.Layout(gtx,
				u.label(12.5, text, col, font.Medium, 1).Layout)
		})
	})
}

func offset(gtx C, p image.Point) func() {
	t := op.Offset(p).Push(gtx.Ops)
	return t.Pop
}
