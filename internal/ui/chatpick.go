package ui

import (
	"fmt"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"

	"wa-lite/internal/store"
)

// Selecting several chats in the sidebar: rows toggle instead of opening, and
// the sidebar header turns into a bar of actions.

func (u *UI) toggleChatPick(c store.Chat) {
	if _, ok := u.chatPick[c.JID]; ok {
		delete(u.chatPick, c.JID)
	} else {
		u.chatPick[c.JID] = c
	}
}

func (u *UI) chatPickBar(gtx C) D {
	for {
		ev, ok := gtx.Event(key.Filter{Focus: &u.composer, Name: key.NameEscape}, key.Filter{Focus: &u.search, Name: key.NameEscape})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			u.chatPick = nil
		}
	}
	var chats []store.Chat
	for _, c := range u.chatPick {
		chats = append(chats, c)
	}
	if u.cpX.Clicked(gtx) {
		u.chatPick = nil
	}
	if len(chats) > 0 {
		if u.cpDel.Clicked(gtx) {
			u.askRemoveChats(chats)
		}
		if u.cpArch.Clicked(gtx) {
			u.chatPick = nil
			go func() {
				for _, c := range chats {
					u.a.ArchiveChat(c.JID, !c.Archived, c.LastTS)
				}
			}()
		}
		if u.cpRead.Clicked(gtx) {
			u.chatPick = nil
			go func() {
				for _, c := range chats {
					u.a.MarkRead(c.JID)
				}
			}()
		}
	}
	col, red := colSoft, colRed
	if len(chats) == 0 {
		col, red = colFaint, colFaint
	}
	return layout.Inset{Left: 10, Right: 10, Top: 10, Bottom: 8}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return u.iconButton(gtx, &u.cpX, icClose, 30, colSoft, colHover) }),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Flexed(1, u.label(13.5, fmt.Sprintf("%d seçildi", len(chats)), colText, font.SemiBold, 1).Layout),
			layout.Rigid(func(gtx C) D { return u.iconButton(gtx, &u.cpRead, icCheck2, 30, col, colHover) }),
			layout.Rigid(func(gtx C) D { return u.iconButton(gtx, &u.cpArch, icArchive, 30, col, colHover) }),
			layout.Rigid(func(gtx C) D { return u.iconButton(gtx, &u.cpDel, icTrash, 30, red, colHover) }),
		)
	})
}

// askRemoveChats confirms deleting chats (groups are emptied, not left).
func (u *UI) askRemoveChats(chats []store.Chat) {
	var jids []string
	groups := 0
	for _, c := range chats {
		jids = append(jids, c.JID)
		if isGroup(c.JID) {
			groups++
		}
	}
	title, label := chats[0].Name+" silinsin mi?", "Sohbeti sil"
	body := "Sohbet ve mesajları buradan ve telefonundan silinir."
	switch {
	case len(chats) > 1:
		title, label = fmt.Sprintf("%d sohbet silinsin mi?", len(chats)), "Sohbetleri sil"
		body = "Sohbetler ve mesajları buradan ve telefonundan silinir."
		if groups > 0 {
			body += " Grupların yalnızca mesajları temizlenir, gruplardan çıkılmaz."
		}
	case groups == 1:
		title, label = chats[0].Name+" temizlensin mi?", "Sohbeti temizle"
		body = "Grubun mesajları buradan ve telefonundan silinir. Gruptan çıkılmaz."
	}
	u.ask(title, body, menuAction{label: label, danger: true, run: func(C) {
		u.chatPick = nil
		go u.a.RemoveChats(jids)
	}})
}
