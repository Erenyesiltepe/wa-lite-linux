package app

import (
	"context"
	"log"
	"runtime/debug"
	"strings"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"wa-lite/internal/platform/win32"
	"wa-lite/internal/store"
)

func (a *App) handleMessage(evt *events.Message, live bool) {
	cli := a.client()
	if pm := evt.Message.GetProtocolMessage(); pm != nil {
		chat := a.norm(cli, evt.Info.Chat).String()
		id := pm.GetKey().GetID()
		switch pm.GetType() {
		case waE2E.ProtocolMessage_REVOKE:
			a.db.SetDeleted(chat, id)
		case waE2E.ProtocolMessage_MESSAGE_EDIT:
			var tmp store.Msg
			if fillContent(pm.GetEditedMessage(), &tmp) && tmp.Kind == store.KindText {
				a.db.SetText(chat, id, tmp.Text)
			}
		default:
			return
		}
		a.refresh(chat)
		return
	}
	if evt.Message.GetReactionMessage() != nil || evt.Message.GetEncReactionMessage() != nil {
		if chat := a.handleReaction(cli, evt); chat != "" {
			a.refresh(chat)
		}
		return
	}
	m, ok := a.toMsg(cli, evt, live)
	if m.Snd > 0 {
		log.Printf("sticker with sound %s: enveloped=%v", m.ID, evt.IsAudioSticker)
	}
	if ok && live {
		m.TS = a.db.OrderTS(m.Chat, m.TS)
	}
	if !ok || !store.Insert(a.db, m) {
		return
	}
	if m.FromMe {
		a.db.MarkReadLocal(m.Chat) // answered from another device: the chat is read
	} else {
		a.db.AddUnread(m.Chat, 1)
		a.stopTyping(m.Chat, m.Sender) // a message ends "typing…"
	}
	a.refresh(m.Chat)
}

func (a *App) handleHistory(evt *events.HistorySync) {
	cli := a.client()
	data := evt.Data
	tx, err := a.db.Begin()
	if err != nil {
		log.Printf("history tx: %v", err)
		return
	}
	for _, pn := range data.GetPushnames() {
		if j, err := types.ParseJID(pn.GetID()); err == nil {
			store.PutName(tx, a.norm(cli, j).String(), pn.GetPushname())
		}
	}
	for _, conv := range data.GetConversations() {
		raw, err := types.ParseJID(conv.GetID())
		if err != nil {
			continue
		}
		chat := a.norm(cli, raw)
		if skipChat(chat) {
			continue
		}
		if chat.Server == types.GroupServer {
			store.PutName(tx, chat.String(), firstNonEmpty(conv.GetName(), conv.GetDisplayName()))
		}
		if conv.GetPinned() > 0 {
			store.SetPinnedTx(tx, chat.String(), true)
		}
		if conv.GetArchived() {
			store.SetArchivedTx(tx, chat.String(), true)
		}
		found := false
		for _, hm := range conv.GetMessages() {
			evt, err := cli.ParseWebMessage(raw, hm.GetMessage())
			if err != nil {
				continue
			}
			if m, ok := a.toMsg(cli, evt, false); ok && store.Insert(tx, m) {
				found = true
			}
			for _, r := range hm.GetMessage().GetReactions() {
				who := a.reactor(cli, r.GetKey(), raw)
				store.PutReaction(tx, chat.String(), evt.Info.ID, who, r.GetText(), r.GetSenderTimestampMS())
			}
		}
		if found {
			store.SetUnread(tx, chat.String(), int(conv.GetUnreadCount()))
		}
	}
	if err := tx.Commit(); err != nil {
		log.Printf("history commit: %v", err)
	}
	evt.Data = nil
	a.clearNames()
	a.refresh("")
	go debug.FreeOSMemory() // history blobs are large and short-lived
}

func (a *App) insertViewOnce(info types.MessageInfo) {
	cli := a.client()
	chat := a.norm(cli, info.Chat)
	if skipChat(chat) {
		return
	}
	m := store.Msg{ID: info.ID, Chat: chat.String(), ChatRaw: info.Chat.ToNonAD().String(),
		Sender: a.norm(cli, info.Sender).String(), SenderRaw: info.Sender.ToNonAD().String(),
		FromMe: info.IsFromMe, TS: info.Timestamp.Unix(), Read: info.IsFromMe, Kind: store.KindViewOnce}
	if store.Insert(a.db, m) && !m.FromMe {
		a.db.AddUnread(m.Chat, 1)
	}
	a.refresh(m.Chat)
}

func (a *App) handleReceipt(v *events.Receipt) {
	if v.Type == types.ReceiptTypeSender {
		return
	}
	chat := a.norm(a.client(), v.Chat)
	if v.Type == types.ReceiptTypeReadSelf || v.IsFromMe && v.Type == types.ReceiptTypeRead {
		a.db.ReadUpTo(chat.String(), v.MessageIDs) // read on the phone
		a.reloadChats()
		return
	}
	level := store.AckDelivered
	switch v.Type {
	case types.ReceiptTypeRead, types.ReceiptTypePlayed:
		// one reader in a group is not "read by everyone"; keep the ticks honest
		if chat.Server != types.GroupServer {
			level = store.AckRead
		}
	case types.ReceiptTypeDelivered:
	default:
		return
	}
	a.db.RaiseAck(chat.String(), v.MessageIDs, level)
	a.refresh(chat.String())
}

// ---------- loading & paging ----------

// refresh reloads the sidebar and, if chat is open (or chat is ""), its messages.
func (a *App) refresh(chat string) {
	a.reloadChats()
	a.mu.Lock()
	sel := a.selected
	a.mu.Unlock()
	if sel != "" && (chat == "" || chat == sel) {
		a.loadMessages(sel)
	}
}

func (a *App) reloadChats() {
	if a.db == nil {
		return
	}
	a.mu.Lock()
	limit, arch := a.chatLimit, a.archView
	a.mu.Unlock()
	chats, more := a.db.Chats(limit, arch)
	for i := range chats {
		c := &chats[i]
		c.Name = a.resolveName(c.JID)
		// In groups, say who wrote the last message, as WhatsApp does.
		if c.LastFrom != "" && c.LastText != "" && strings.HasSuffix(c.JID, "@"+types.GroupServer) {
			c.LastText = a.resolveName(c.LastFrom) + ": " + c.LastText
		}
	}
	unread, nArch := a.db.UnreadChats(), a.db.ArchivedCount()
	a.set(func() { a.chats, a.chatsMore, a.archCount = chats, more, nArch })
	// Set from here, not while drawing: a minimized or hidden window draws nothing.
	win32.SetBadge(unread)
}

// LoadMoreChats extends the sidebar by one page; call when the list nears its end.
// all loads every chat (used while searching).
func (a *App) LoadMoreChats(all bool) {
	a.mu.Lock()
	if !a.chatsMore {
		a.mu.Unlock()
		return
	}
	if all {
		a.chatLimit = 1 << 20
	} else {
		a.chatLimit += chatPage
	}
	a.mu.Unlock()
	a.reloadChats()
}

func (a *App) loadMessages(chat string) {
	a.mu.Lock()
	limit := a.msgLimit
	a.mu.Unlock()
	msgs, more := a.db.Messages(chat, limit)
	isGroup := strings.HasSuffix(chat, "@"+types.GroupServer)
	own := ""
	if cli := a.client(); cli != nil {
		own = ownJID(cli)
	}
	for i := range msgs {
		if msgs[i].ReplyID != "" {
			if msgs[i].ReplyTo == own {
				msgs[i].ReplyName = "Sen"
			} else {
				msgs[i].ReplyName = a.resolveName(msgs[i].ReplyTo)
			}
			if strings.Contains(msgs[i].ReplyText, "@") {
				msgs[i].ReplyText = a.nameMentions(msgs[i].ReplyText)
			}
		}
		if isGroup && !msgs[i].FromMe {
			msgs[i].SenderName = a.resolveName(msgs[i].Sender)
		}
		if strings.Contains(msgs[i].Text, "@") {
			msgs[i].Text = a.nameMentions(msgs[i].Text)
		}
	}
	a.set(func() {
		if a.selected == chat {
			a.msgs, a.msgsMore = msgs, more
		}
	})
}

// LoadOlderMessages extends the open chat by one page; call when scrolled near the top.
func (a *App) LoadOlderMessages() {
	a.mu.Lock()
	if !a.msgsMore || a.selected == "" {
		a.mu.Unlock()
		return
	}
	a.msgLimit += msgPage
	chat := a.selected
	a.mu.Unlock()
	a.loadMessages(chat)
}

// SelectChat opens a chat.
func (a *App) SelectChat(chat string) {
	a.StopSound() // its switch goes out of sight
	a.set(func() {
		a.selected, a.msgs, a.msgsMore, a.msgLimit = chat, nil, false, msgPage
		a.err, a.attach = "", nil
	})
	a.loadMessages(chat)
	go a.subscribePresence(chat)
	if strings.HasSuffix(chat, "@"+types.GroupServer) {
		go a.loadMembers(chat)
	}
}

// MarkRead sends read receipts for the open chat; the UI calls it while the window is focused.
func (a *App) MarkRead(chat string) {
	a.mu.Lock()
	if a.marking[chat] {
		a.mu.Unlock()
		return
	}
	a.marking[chat] = true
	cli := a.cli
	a.mu.Unlock()
	defer func() { a.mu.Lock(); delete(a.marking, chat); a.mu.Unlock() }()

	pending := a.db.UnreadIncoming(chat)
	a.db.MarkReadLocal(chat)
	a.reloadChats()
	if cli == nil || !cli.IsConnected() || len(pending) == 0 {
		return
	}
	type key struct{ chat, sender string }
	groups := map[key][]types.MessageID{}
	for _, m := range pending {
		k := key{m.ChatRaw, ""}
		if strings.HasSuffix(m.ChatRaw, "@"+types.GroupServer) {
			k.sender = m.SenderRaw
		}
		groups[k] = append(groups[k], m.ID)
	}
	for k, ids := range groups {
		cj, err := types.ParseJID(k.chat)
		if err != nil {
			continue
		}
		var sj types.JID
		if k.sender != "" {
			sj, _ = types.ParseJID(k.sender)
		}
		if err := cli.MarkRead(context.Background(), ids, time.Now(), cj, sj); err != nil {
			log.Printf("mark read: %v", err)
		}
	}
}
