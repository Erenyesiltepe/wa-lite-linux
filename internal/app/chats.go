package app

import (
	"strings"
	"time"

	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types"
)

// ShowArchive switches the sidebar between the normal list and the archive.
func (a *App) ShowArchive(v bool) {
	a.set(func() { a.archView, a.chatLimit = v, chatPage })
	a.reloadChats()
}

// PinChat pins or unpins a chat here and on the phone.
func (a *App) PinChat(chat string, pin bool) {
	a.db.SetPinned(chat, pin)
	a.reloadChats()
	a.syncState(chat, func(j types.JID) appstate.PatchInfo { return appstate.BuildPin(j, pin) })
}

// MovePinned moves a pinned chat up (negative) or down (positive) by n places.
func (a *App) MovePinned(chat string, n int) {
	list := a.db.PinnedJIDs()
	from := -1
	for i, j := range list {
		if j == chat {
			from = i
		}
	}
	if from < 0 || n == 0 {
		return
	}
	to := min(max(from+n, 0), len(list)-1)
	list = append(list[:from], list[from+1:]...)
	list = append(list[:to], append([]string{chat}, list[to:]...)...)
	a.db.SetPinOrder(list)
	a.reloadChats()
}

// ArchiveChat archives or restores a chat here and on the phone.
func (a *App) ArchiveChat(chat string, archive bool, lastTS int64) {
	a.db.SetArchived(chat, archive)
	a.reloadChats()
	a.syncState(chat, func(j types.JID) appstate.PatchInfo {
		return appstate.BuildArchive(j, archive, time.Unix(lastTS, 0), nil)
	})
}

func (a *App) syncState(chat string, build func(types.JID) appstate.PatchInfo) {
	j, err := types.ParseJID(chat)
	if err != nil {
		return
	}
	a.pushState(build(j))
}

// RemoveChats deletes chats here and on the phone. A group the user is still
// in cannot be deleted, so its messages are cleared and it stays in the list.
func (a *App) RemoveChats(chats []string) {
	cli := a.client()
	if cli == nil {
		return
	}
	var muts []appstate.MutationInfo
	for _, chat := range chats {
		j, err := types.ParseJID(a.db.RawJID(chat))
		if err != nil {
			continue
		}
		ts, key := time.Now(), (*waCommon.MessageKey)(nil)
		if m, ok := a.db.Last(chat); ok {
			ts = time.Unix(m.TS, 0)
			sender, _ := types.ParseJID(m.SenderRaw)
			if m.FromMe {
				sender = types.EmptyJID
			}
			key = cli.BuildMessageKey(j, sender, m.ID)
		}
		p := appstate.BuildDeleteChat(j, ts, key, true)
		if strings.HasSuffix(chat, "@"+types.GroupServer) {
			rng := p.Mutations[0].Value.GetDeleteChatAction().GetMessageRange()
			muts = append(muts, appstate.MutationInfo{
				Index:   []string{appstate.IndexClearChat, j.String(), "1", "0"}, // starred too, keep media
				Version: 6,
				Value: &waSyncAction.SyncActionValue{
					ClearChatAction: &waSyncAction.ClearChatAction{MessageRange: rng}},
			})
			a.db.ClearChatUpTo(chat, time.Now().Unix())
		} else {
			muts = append(muts, p.Mutations...)
			a.db.DeleteChatUpTo(chat, time.Now().Unix())
			a.dropOpenChat(chat)
		}
	}
	a.refresh("")
	if len(muts) > 0 {
		a.pushState(appstate.PatchInfo{Type: appstate.WAPatchRegularHigh, Mutations: muts})
	}
}

// dropOpenChat closes the conversation when it was deleted elsewhere.
func (a *App) dropOpenChat(chat string) {
	a.set(func() {
		if a.selected == chat {
			a.selected, a.msgs = "", nil
		}
	})
}
