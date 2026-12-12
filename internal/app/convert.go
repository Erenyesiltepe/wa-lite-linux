package app

import (
	"strings"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"wa-lite/internal/store"
)

// rawMedia keeps the message for later download, minus its embedded thumbnail
// (stored in its own column).
func rawMedia(m *waE2E.Message) []byte {
	c := proto.Clone(m).(*waE2E.Message)
	if x := c.GetImageMessage(); x != nil {
		x.JPEGThumbnail = nil
	}
	if x := c.GetVideoMessage(); x != nil {
		x.JPEGThumbnail = nil
	}
	if x := c.GetDocumentMessage(); x != nil {
		x.JPEGThumbnail = nil
	}
	b, _ := proto.Marshal(c)
	return b
}

// fillContent copies the text or media fields of m into out. It reports false
// for message types the client does not show (reactions, polls, ...).
func fillContent(m *waE2E.Message, out *store.Msg) bool {
	if m == nil {
		return false
	}
	if t := m.GetConversation(); t != "" {
		out.Text = t
		return true
	}
	if x := m.GetExtendedTextMessage(); x != nil {
		out.Text = x.GetText()
		return out.Text != ""
	}
	if x := m.GetImageMessage(); x != nil {
		out.Kind, out.Text, out.Thumb = store.KindImage, x.GetCaption(), x.GetJPEGThumbnail()
		out.W, out.H, out.Mime, out.Size = int(x.GetWidth()), int(x.GetHeight()), x.GetMimetype(), int64(x.GetFileLength())
		out.Raw = rawMedia(m)
		return true
	}
	if x := m.GetVideoMessage(); x != nil {
		out.Kind, out.Text, out.Thumb = store.KindVideo, x.GetCaption(), x.GetJPEGThumbnail()
		out.W, out.H, out.Mime, out.Size = int(x.GetWidth()), int(x.GetHeight()), x.GetMimetype(), int64(x.GetFileLength())
		out.Raw = rawMedia(m)
		return true
	}
	if x := m.GetAudioMessage(); x != nil {
		out.Kind = store.KindAudio
		if x.GetPTT() {
			out.Kind = store.KindVoice
		}
		out.Mime, out.Size = x.GetMimetype(), int64(x.GetFileLength())
		out.W = int(x.GetSeconds())
		out.Raw = rawMedia(m)
		return true
	}
	if x := m.GetDocumentMessage(); x != nil {
		out.Kind, out.Text = store.KindDoc, x.GetCaption()
		out.FileName = firstNonEmpty(x.GetFileName(), x.GetTitle(), "Dosya")
		out.Mime, out.Size = x.GetMimetype(), int64(x.GetFileLength())
		out.Raw = rawMedia(m)
		return true
	}
	if x := m.GetStickerMessage(); x != nil {
		out.Kind = store.KindSticker
		out.W, out.H, out.Mime = int(x.GetWidth()), int(x.GetHeight()), x.GetMimetype()
		out.Snd = stickerSeconds(x)
		out.Raw = rawMedia(m)
		return true
	}
	if x := m.GetContactMessage(); x != nil {
		out.Text = "Kişi: " + x.GetDisplayName()
		return true
	}
	if m.GetLocationMessage() != nil || m.GetLiveLocationMessage() != nil {
		out.Text = "Konum paylaşıldı"
		return true
	}
	return false
}

// stickerSeconds is the length of the sound attached to a sticker, 0 if none.
func stickerSeconds(x *waE2E.StickerMessage) int {
	au := x.GetAudioMessage()
	if au.GetDirectPath() == "" {
		return 0
	}
	return max(int(au.GetSeconds()), 1)
}

// toMsg converts a whatsmeow message event into a cache row.
// live is false for history-sync messages (already read on the phone).
func (a *App) toMsg(cli *whatsmeow.Client, evt *events.Message, live bool) (store.Msg, bool) {
	info := evt.Info
	chat := a.norm(cli, info.Chat)
	if skipChat(chat) {
		return store.Msg{}, false
	}
	m := store.Msg{
		ID:        info.ID,
		Chat:      chat.String(),
		ChatRaw:   info.Chat.ToNonAD().String(),
		Sender:    a.norm(cli, info.Sender).String(),
		SenderRaw: info.Sender.ToNonAD().String(),
		FromMe:    info.IsFromMe,
		TS:        info.Timestamp.Unix(),
		Read:      info.IsFromMe || !live,
	}
	if evt.IsViewOnce {
		// WhatsApp only lets the phone open these; we just note that one arrived.
		m.Kind = store.KindViewOnce
		return m, true
	}
	if !fillContent(evt.Message, &m) {
		return store.Msg{}, false
	}
	a.fillReply(cli, evt.Message, &m)
	if m.FromMe && evt.SourceWebMsg != nil {
		m.Ack = ackFromStatus(evt.SourceWebMsg.GetStatus())
	}
	if m.Kind == store.KindText && strings.TrimSpace(m.Text) == "" {
		return store.Msg{}, false
	}
	return m, true
}

// contextInfo is the quote/mention block of whichever message type carries it.
func contextInfo(m *waE2E.Message) *waE2E.ContextInfo {
	switch {
	case m.GetExtendedTextMessage() != nil:
		return m.GetExtendedTextMessage().GetContextInfo()
	case m.GetImageMessage() != nil:
		return m.GetImageMessage().GetContextInfo()
	case m.GetVideoMessage() != nil:
		return m.GetVideoMessage().GetContextInfo()
	case m.GetDocumentMessage() != nil:
		return m.GetDocumentMessage().GetContextInfo()
	case m.GetAudioMessage() != nil:
		return m.GetAudioMessage().GetContextInfo()
	case m.GetStickerMessage() != nil:
		return m.GetStickerMessage().GetContextInfo()
	}
	return nil
}

// quotePreview is the short line shown for a quoted message.
func quotePreview(q *waE2E.Message) string {
	var t store.Msg
	if !fillContent(q, &t) {
		return "Mesaj"
	}
	s := t.Text
	if s == "" {
		s = firstNonEmpty(t.FileName, store.KindLabel[t.Kind], "Mesaj")
	}
	if r := []rune(s); len(r) > 160 {
		s = string(r[:160])
	}
	return s
}

// fillReply copies the quoted message, if any, into m.
func (a *App) fillReply(cli *whatsmeow.Client, msg *waE2E.Message, m *store.Msg) {
	ci := contextInfo(msg)
	if ci == nil || ci.GetStanzaID() == "" {
		return
	}
	m.ReplyID = ci.GetStanzaID()
	m.ReplyText = quotePreview(ci.GetQuotedMessage())
	if p, err := types.ParseJID(ci.GetParticipant()); err == nil && !p.IsEmpty() {
		m.ReplyTo = a.norm(cli, p).String()
	} else {
		m.ReplyTo = m.Chat // one-to-one: the quoted message is from the other side
	}
}

func ackFromStatus(st waWeb.WebMessageInfo_Status) int {
	switch {
	case st >= waWeb.WebMessageInfo_READ:
		return store.AckRead
	case st == waWeb.WebMessageInfo_DELIVERY_ACK:
		return store.AckDelivered
	case st == waWeb.WebMessageInfo_SERVER_ACK:
		return store.AckSent
	}
	return store.AckUnknown
}
