package app

import (
	"context"
	"crypto/sha256"
	"path/filepath"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"wa-lite/internal/store"
)

// A sticker picked from the tray goes out with the sound it was seen with,
// even when a silent copy of it was sent later.
func TestStickerKeepsSound(t *testing.T) {
	db, _, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	a := New(nil)
	a.db = db
	data := []byte("picture")
	sum := sha256.Sum256(data)
	sticker := func(snd bool) *waE2E.Message {
		st := &waE2E.StickerMessage{FileSHA256: sum[:], DirectPath: proto.String("/p"), Mimetype: proto.String("image/webp"),
			ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String("private")}}
		if snd {
			st.Audio = &waE2E.StickerMessage_AudioMessage{AudioMessage: &waE2E.AudioMessage{DirectPath: proto.String("/a"), Seconds: proto.Uint32(9)}}
		}
		return &waE2E.Message{StickerMessage: st}
	}
	for i, snd := range []bool{true, false} {
		m := store.Msg{Chat: "c", ID: string(rune('a' + i)), TS: time.Now().Unix() + int64(i)}
		fillContent(sticker(snd), &m)
		store.Insert(db, m)
	}
	st, err := a.stickerMessage(context.Background(), nil, "x.webp", data, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if stickerSeconds(st) != 9 || st.GetAudioMessage().GetDirectPath() != "/a" {
		t.Errorf("sound lost: %v", st)
	}
	if st.ContextInfo != nil {
		t.Error("the original's reply context leaked")
	}
	env := &waE2E.Message{AudioStickerMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{StickerMessage: st}}}
	if events.UnwrapMessage(env).GetStickerMessage() == nil {
		t.Error("envelope does not open")
	}
}
