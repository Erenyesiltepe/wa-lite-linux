package ui

import (
	"fmt"
	"image"
	"io"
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

	"wa-lite/internal/store"
)

// msgSel is a drag selection over whole messages: press in the list, drag
// across rows; letting go leaves them ticked (UI.picked), to copy or delete. A drag inside one row is left to
// that bubble's own text selection.
type msgSel struct {
	tag      byte
	down     bool // primary button held
	pressY   float32
	dragY0   float32 // first drag position (drag and press use different spaces)
	haveDrag bool
	curY     float32
	anchor   string // message key where the drag started
	cur      string // message key under the pointer
	active   bool   // spans more than one row, or was made one
	rowH     map[int]int
}

func (u *UI) selClear() {
	u.msel.active, u.msel.down, u.msel.anchor, u.msel.cur = false, false, "", ""
}

// rowAt finds the row under y (list coordinates).
func (u *UI) rowAt(rows []row, y float32) int {
	p := u.msgList.Position
	y0 := float32(-p.Offset)
	for i := p.First; i < len(rows); i++ {
		h := float32(u.msel.rowH[i])
		if y < y0+h {
			return i
		}
		y0 += h
	}
	return len(rows) - 1
}

// selRange returns the selected row indices (lo > hi when nothing is selected).
func (u *UI) selRange(rows []row) (lo, hi int) {
	if !u.msel.active {
		return 1, 0
	}
	a, b := -1, -1
	for i, r := range rows {
		if r.day != "" {
			continue
		}
		if r.msg.Key() == u.msel.anchor {
			a = i
		}
		if r.msg.Key() == u.msel.cur {
			b = i
		}
	}
	if a < 0 || b < 0 {
		return 1, 0
	}
	return min(a, b), max(a, b)
}

// selectionText is the selected messages, one per line.
func (u *UI) selectionText(rows []row) string {
	lo, hi := u.selRange(rows)
	var sb strings.Builder
	in := func(i int) bool {
		if rows[i].day != "" {
			return false
		}
		_, ok := u.picked[rows[i].msg.Key()]
		return ok || i >= lo && i <= hi
	}
	for i := range rows {
		m := rows[i].msg
		if !in(i) {
			continue
		}
		who := m.SenderName
		if m.FromMe {
			who = "Ben"
		}
		txt := m.Text
		if txt == "" {
			txt = store.Preview(m)
		}
		if sb.Len() > 0 {
			sb.WriteByte('\n')
		}
		fmt.Fprintf(&sb, "[%s] %s: %s", time.Unix(m.TS, 0).Format("15:04"), who, txt)
	}
	return sb.String()
}

// handleSelection runs before the list is drawn; it reads the pointer events of
// the previous frame's overlay and the copy shortcut.
func (u *UI) handleSelection(gtx C, rows []row, viewH int) {
	s := &u.msel
	if s.rowH == nil {
		s.rowH = map[int]int{}
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &s.tag,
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
			if !e.Buttons.Contain(pointer.ButtonPrimary) {
				continue
			}
			u.selClear()
			gtx.Execute(key.FocusCmd{Tag: &u.composer}) // so Ctrl+C reaches us
			s.down, s.haveDrag, s.pressY = true, false, e.Position.Y
			if i := u.rowAt(rows, e.Position.Y); i >= 0 && i < len(rows) && rows[i].day == "" {
				s.anchor = rows[i].msg.Key()
			}
		case pointer.Drag:
			if !s.down || s.anchor == "" {
				continue
			}
			if !s.haveDrag {
				s.dragY0, s.haveDrag = e.Position.Y, true
			}
			s.curY = s.pressY + (e.Position.Y - s.dragY0)
		case pointer.Release, pointer.Cancel:
			s.down, s.haveDrag = false, false
			if lo, hi := u.selRange(rows); lo <= hi { // a drag ends in selection mode, with its rows ticked
				if u.picked == nil {
					u.picked = map[string]store.Msg{}
				}
				for i := lo; i <= hi; i++ {
					if rows[i].day == "" {
						u.picked[rows[i].msg.Key()] = rows[i].msg
					}
				}
				u.selClear()
			}
		}
	}
	if s.down && s.haveDrag {
		y := min(max(s.curY, 0), float32(viewH-1))
		i := u.rowAt(rows, y)
		for i >= 0 && i < len(rows) && rows[i].day != "" { // skip date separators
			if s.curY > s.pressY {
				i--
			} else {
				i++
			}
		}
		if i >= 0 && i < len(rows) {
			if k := rows[i].msg.Key(); k != s.anchor || s.active {
				s.cur, s.active = k, true
			}
		}
		// dragging past an edge scrolls
		switch {
		case s.curY < 0:
			u.msgList.ScrollBy(-0.12)
			gtx.Execute(op.InvalidateCmd{})
		case s.curY > float32(viewH):
			u.msgList.ScrollBy(0.12)
			gtx.Execute(op.InvalidateCmd{})
		}
	}

	filters := []event.Filter{key.Filter{Focus: &u.composer, Name: "C", Required: key.ModShortcut}}
	if s.active {
		filters = append(filters, key.Filter{Focus: &u.composer, Name: key.NameEscape})
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		switch {
		case e.Name == key.NameEscape:
			u.selClear()
		case s.active:
			u.copyPicked(gtx)
		default: // no message selection: plain copy of the composer's text
			if t := u.composer.SelectedText(); t != "" {
				gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(t))})
			}
		}
	}
}

// copyPicked copies the selected messages as text and leaves selection mode.
func (u *UI) copyPicked(gtx C) {
	gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(u.selectionText(u.rows)))})
	u.a.ShowToast("Mesajlar kopyalandı")
	u.selClear()
	u.picked = nil
}

func (u *UI) pickedMsgs() []store.Msg {
	out := make([]store.Msg, 0, len(u.picked))
	for _, m := range u.picked {
		out = append(out, m)
	}
	return out
}

// pickKeys are the keys of selection mode. It runs before the composer, which
// has the focus and would take them.
func (u *UI) pickKeys(gtx C) {
	for u.picked != nil {
		ev, ok := gtx.Event(key.Filter{Focus: &u.composer, Name: key.NameEscape},
			key.Filter{Focus: &u.composer, Name: key.NameDeleteForward},
			key.Filter{Focus: &u.composer, Name: "C", Required: key.ModShortcut})
		if !ok {
			return
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		switch {
		case e.Name == key.NameEscape:
			u.picked = nil
		case len(u.picked) == 0:
		case e.Name == key.NameDeleteForward:
			u.askDelete(u.pickedMsgs())
		default:
			u.copyPicked(gtx)
		}
	}
}

// pickable is a message row in selection mode: a tick at the left, and the
// whole row toggles it.
func (u *UI) pickable(gtx C, m store.Msg, on bool, w layout.Widget) D {
	cl := u.pickBt.get(m.Key())
	if cl.Clicked(gtx) {
		if on {
			delete(u.picked, m.Key())
		} else {
			u.picked[m.Key()] = m
		}
		gtx.Execute(op.InvalidateCmd{})
	}
	d := w(gtx)
	t := offset(gtx, image.Pt(gtx.Dp(18+u.gut), (d.Size.Y-gtx.Dp(18))/2))
	tickBox(gtx, on)
	t()
	cl.Layout(gtx, func(gtx C) D { return D{Size: d.Size} }) // above the row: links and media do not open
	return d
}

// tickBox is a round check mark, filled when on.
func tickBox(gtx C, on bool) D {
	sz := image.Pt(gtx.Dp(18), gtx.Dp(18))
	if !on {
		ringRR(gtx, sz, colSurface, colFaint, sz.X/2)
		return D{Size: sz}
	}
	ringRR(gtx, sz, colAccent, colAccent, sz.X/2)
	gtx.Constraints = layout.Exact(sz)
	return layout.Center.Layout(gtx, func(gtx C) D { return strokeIcon(gtx, 14, colWhite, icCheck) })
}

// pickBar replaces the chat header in selection mode.
func (u *UI) pickBar(gtx C) D {
	if u.pkX.Clicked(gtx) {
		u.picked = nil
		gtx.Execute(op.InvalidateCmd{})
	}
	n := len(u.picked)
	if n > 0 {
		if u.pkDel.Clicked(gtx) {
			u.askDelete(u.pickedMsgs())
		}
		if u.pkCopy.Clicked(gtx) {
			u.copyPicked(gtx)
		}
	}
	col, red := colSoft, colRed
	if n == 0 {
		col, red = colFaint, colFaint
	}
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return layout.Inset{Left: 14, Right: 14, Top: 10, Bottom: 10}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return u.iconButton(gtx, &u.pkX, icClose, 32, colSoft, colHover) }),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Flexed(1, u.label(13.5, fmt.Sprintf("%d mesaj seçildi", n), colText, font.SemiBold, 1).Layout),
			layout.Rigid(func(gtx C) D { return u.textButton(gtx, &u.pkCopy, icCopy, "Kopyala", col) }),
			layout.Rigid(layout.Spacer{Width: 4}.Layout),
			layout.Rigid(func(gtx C) D { return u.textButton(gtx, &u.pkDel, icTrash, "Sil", red) }),
		)
	})
}

// askDelete confirms deleting messages of the open chat.
func (u *UI) askDelete(msgs []store.Msg) {
	if len(msgs) == 0 {
		return
	}
	run := func(everyone bool) func(C) {
		return func(C) {
			for _, m := range msgs {
				if u.replying != nil && u.replying.Key() == m.Key() {
					u.replying = nil
				}
				if u.editing != nil && u.editing.Key() == m.Key() {
					u.editing = nil
					u.composer.SetText("")
				}
			}
			u.picked = nil
			go u.a.DeleteMessages(msgs[0].Chat, msgs, everyone)
		}
	}
	title, all := "Mesaj silinsin mi?", true
	if len(msgs) > 1 {
		title = fmt.Sprintf("%d mesaj silinsin mi?", len(msgs))
	}
	for _, m := range msgs {
		all = all && canRevoke(m)
	}
	acts := []menuAction{{label: "Benden sil", danger: true, run: run(false)}}
	if all {
		acts = append(acts, menuAction{label: "Herkesten sil", danger: true, run: run(true)})
	}
	u.ask(title, "“Benden sil” buradan ve telefonundan siler, karşı taraf görmeye devam eder.", acts...)
}

// selOverlay sits above the list, sees every pointer event and lets it through.
func (u *UI) selOverlay(gtx C) {
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &u.msel.tag)
}

// selected washes a row that is part of the selection.
func (u *UI) selected(gtx C, w layout.Widget) D {
	return layout.Background{}.Layout(gtx, func(gtx C) D {
		c := colAccent
		c.A = 0x0E
		fillRR(gtx, gtx.Constraints.Min, c, 8)
		return D{Size: gtx.Constraints.Min}
	}, w)
}
