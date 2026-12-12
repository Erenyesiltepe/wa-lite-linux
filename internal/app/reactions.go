package app

import (
	"context"
	"log"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"wa-lite/internal/store"
)

// handleReaction stores an incoming reaction and returns its chat.
func (a *App) handleReaction(cli *whatsmeow.Client, evt *events.Message) string {
	r, key := evt.Message.GetReactionMessage(), evt.Message.GetReactionMessage().GetKey()
	if enc := evt.Message.GetEncReactionMessage(); r == nil && enc != nil {
		var err error
		if r, err = cli.DecryptReaction(context.Background(), evt); err != nil {
			log.Printf("reaction: %v", err)
			return ""
		}
		key = enc.GetTargetMessageKey()
	}
	if key.GetID() == "" {
		return ""
	}
	who := ownJID(cli)
	if !evt.Info.IsFromMe {
		who = a.norm(cli, evt.Info.Sender).String()
	}
	ts := r.GetSenderTimestampMS()
	if ts == 0 {
		ts = evt.Info.Timestamp.UnixMilli()
	}
	chat := a.norm(cli, evt.Info.Chat).String()
	store.PutReaction(a.db, chat, key.GetID(), who, r.GetText(), ts)
	return chat
}

// reactor is who a reaction from history came from, given the key of the
// reaction itself.
func (a *App) reactor(cli *whatsmeow.Client, key *waCommon.MessageKey, chat types.JID) string {
	if key.GetFromMe() {
		return ownJID(cli)
	}
	if p, err := types.ParseJID(key.GetParticipant()); err == nil && !p.IsEmpty() {
		return a.norm(cli, p).String()
	}
	return a.norm(cli, chat).String()
}

// React puts an emoji on a message; the one already there is taken back.
func (a *App) React(m store.Msg, emoji string) {
	cli := a.client()
	if !a.connected() {
		a.ShowToast("Bağlantı yok, tepki gönderilemedi")
		return
	}
	to, err := types.ParseJID(m.Chat)
	if err != nil {
		return
	}
	own, prev := ownJID(cli), ""
	for _, r := range m.Reactions {
		if r.Sender == own {
			prev = r.Emoji
		}
	}
	if prev == emoji {
		emoji = ""
	}
	sender := types.EmptyJID
	if !m.FromMe {
		sender, _ = types.ParseJID(m.SenderRaw)
	}
	now := time.Now()
	store.PutReaction(a.db, m.Chat, m.ID, own, emoji, now.UnixMilli())
	a.refresh(m.Chat)
	if _, err := cli.SendMessage(context.Background(), to, cli.BuildReaction(to, sender, m.ID, emoji)); err != nil {
		log.Printf("react: %v", err)
		store.PutReaction(a.db, m.Chat, m.ID, own, prev, now.UnixMilli())
		a.refresh(m.Chat)
		a.ShowToast("Tepki gönderilemedi")
	}
}
