package store

// Chat is one row of the sidebar.
type Chat struct {
	JID      string
	Name     string // resolved display name, filled by the app layer
	LastTS   int64
	LastText string
	LastFrom string // sender JID of the last message when someone else sent it
	Unread   int
	Pinned   bool
	Archived bool
}

// Send states of an outgoing message.
const (
	StateOK      = 0
	StateSending = 1
	StateFailed  = 2
)

// Acknowledgement levels of an outgoing message.
const (
	AckUnknown   = 0
	AckSent      = 1
	AckDelivered = 2
	AckRead      = 3
)

// Message kinds; the empty kind is plain text.
const (
	KindText     = ""
	KindImage    = "image"
	KindVideo    = "video"
	KindAudio    = "audio"
	KindVoice    = "voice"
	KindDoc      = "doc"
	KindSticker  = "sticker"
	KindDeleted  = "deleted"
	KindViewOnce = "viewonce"
)

// Msg is one stored message.
type Msg struct {
	ID         string
	Chat       string // normalized (phone-number) JID
	ChatRaw    string // JID as WhatsApp sent it (may be @lid); needed for read receipts
	Sender     string
	SenderRaw  string
	SenderName string // resolved at load time, not stored
	FromMe     bool
	TS         int64
	Text       string // body, or caption for media
	Read       bool
	State      int
	Ack        int

	Kind     string
	Raw      []byte // marshaled waE2E.Message for media, used to download later (not loaded in lists)
	Thumb    []byte // small embedded JPEG preview
	W, H     int    // pixel size; for audio W holds the duration in seconds
	FileName string
	Size     int64
	Mime     string
	Local    string // file on disk, if sent from here or downloaded

	Snd int // seconds of sound that come with a sticker, 0 for a silent one

	Reactions []Reaction // filled by Messages

	// Reply: the message this one answers (empty ReplyID when it is not a reply).
	ReplyID   string
	ReplyTo   string // author of the quoted message (normalized JID)
	ReplyText string // short preview of the quoted message
	ReplyName string // author resolved for display, not stored
}

// Reaction is one person's emoji on a message.
type Reaction struct {
	Sender string
	Emoji  string
}

// Key identifies a message across chats.
func (m Msg) Key() string { return m.Chat + "/" + m.ID }

// KindLabel is the human label for non-text kinds.
var KindLabel = map[string]string{
	KindViewOnce: "Tek gösterimlik medya",
	KindImage:    "Fotoğraf", KindVideo: "Video", KindAudio: "Ses", KindVoice: "Sesli mesaj",
	KindDoc: "Dosya", KindSticker: "Çıkartma", KindDeleted: "Bu mesaj silindi",
}

// Preview is the one-line summary shown under a chat's name.
func Preview(m Msg) string {
	t := m.Text
	if m.Kind == KindDoc && m.FileName != "" && t == "" {
		t = m.FileName
	}
	if l, ok := KindLabel[m.Kind]; ok {
		if t != "" && m.Kind != KindDeleted {
			t = l + " · " + t
		} else {
			t = l
		}
	}
	if m.FromMe {
		return "Sen: " + t
	}
	return t
}
