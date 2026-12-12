package app

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"

	"wa-lite/internal/imaging"
	"wa-lite/internal/store"
)

// AddAttachments queues files to send with the next message.
func (a *App) AddAttachments(paths []string) {
	a.set(func() { a.attach = append(a.attach, paths...) })
}

// RemoveAttachment drops the i-th queued file.
func (a *App) RemoveAttachment(i int) {
	a.set(func() {
		if i >= 0 && i < len(a.attach) {
			a.attach = append(a.attach[:i:i], a.attach[i+1:]...)
		}
	})
}

// Reply names the message a new one answers.
type Reply struct {
	ID        string
	SenderRaw string // author as WhatsApp knows them
	Sender    string // author, normalized
	Text      string // preview of the quoted message
}

// Compose sends the queued files (the text becomes the first one's caption) or
// a text message. mentions are the JIDs referenced as "@<user>" in text.
func (a *App) Compose(chat, text string, mentions []string, reply *Reply) {
	a.mu.Lock()
	files := a.attach
	a.attach = nil
	a.mu.Unlock()
	a.changed()
	if len(files) == 0 {
		if text != "" {
			a.sendText(chat, text, mentions, reply)
		}
		return
	}
	for i, f := range files {
		caption := ""
		if i == 0 {
			caption = text
		}
		a.sendFile(chat, f, caption)
	}
}

func (a *App) connected() bool {
	cli := a.client()
	return cli != nil && cli.IsConnected()
}

func (a *App) sendText(chat, text string, mentions []string, reply *Reply) {
	cli := a.client()
	if !a.connected() {
		a.set(func() { a.err = "Bağlantı yok, mesaj gönderilemedi." })
		return
	}
	to, err := types.ParseJID(chat)
	if err != nil {
		return
	}
	id := cli.GenerateMessageID()
	own := ownJID(cli)
	row := store.Msg{ID: id, Chat: chat, ChatRaw: chat, Sender: own, SenderRaw: own, FromMe: true,
		TS: a.db.OrderTS(chat, time.Now().Unix()), Text: text, Read: true, State: store.StateSending}
	if reply != nil {
		row.ReplyID, row.ReplyTo, row.ReplyText = reply.ID, reply.Sender, reply.Text
	}
	store.Insert(a.db, row)
	a.db.MarkReadLocal(chat)
	a.refresh(chat)

	msg := &waE2E.Message{Conversation: proto.String(text)}
	if len(mentions) > 0 || reply != nil {
		ci := &waE2E.ContextInfo{MentionedJID: mentions}
		if reply != nil {
			ci.StanzaID = proto.String(reply.ID)
			ci.Participant = proto.String(reply.SenderRaw)
			ci.QuotedMessage = &waE2E.Message{Conversation: proto.String(reply.Text)}
		}
		msg = &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(text), ContextInfo: ci}}
	}
	_, err = cli.SendMessage(context.Background(), to, msg, whatsmeow.SendRequestExtra{ID: id})
	a.finishSend(chat, id, err)
}

// DeleteMessages removes messages of one chat. everyone revokes the user's own
// ones for all participants; otherwise they go from this device and the phone.
func (a *App) DeleteMessages(chat string, msgs []store.Msg, everyone bool) {
	cli := a.client()
	if !everyone {
		ids := make([]string, len(msgs))
		for i, m := range msgs {
			ids[i] = m.ID
		}
		a.db.Delete(chat, ids...)
		a.refresh(chat)
		a.pushState(deleteForMe(a.db.RawJID(chat), msgs))
		return
	}
	if !a.connected() {
		a.set(func() { a.err = "Bağlantı yok, mesaj silinemedi." })
		return
	}
	to, err := types.ParseJID(chat)
	if err != nil {
		return
	}
	for _, m := range msgs {
		if _, err = cli.SendMessage(context.Background(), to, cli.BuildRevoke(to, types.EmptyJID, m.ID)); err != nil {
			log.Printf("revoke: %v", err)
			a.set(func() { a.err = "Silinemedi: " + err.Error() })
			break
		}
		a.db.SetDeleted(chat, m.ID)
	}
	a.refresh(chat)
}

// deleteForMe is the synced "delete for me" of messages in one chat.
func deleteForMe(rawChat string, msgs []store.Msg) appstate.PatchInfo {
	p := appstate.PatchInfo{Type: appstate.WAPatchRegularHigh}
	group := strings.HasSuffix(rawChat, "@"+types.GroupServer)
	for _, m := range msgs {
		fromMe, sender := "0", "0"
		if m.FromMe {
			fromMe = "1"
		} else if group {
			sender = m.SenderRaw
		}
		p.Mutations = append(p.Mutations, appstate.MutationInfo{
			Index:   []string{appstate.IndexDeleteMessageForMe, rawChat, m.ID, fromMe, sender},
			Version: 3,
			Value: &waSyncAction.SyncActionValue{DeleteMessageForMeAction: &waSyncAction.DeleteMessageForMeAction{
				DeleteMedia: proto.Bool(false), MessageTimestamp: proto.Int64(m.TS)}},
		})
	}
	return p
}

// EditMessage replaces the text of one of our own messages.
func (a *App) EditMessage(chat, id, text string) {
	cli := a.client()
	if !a.connected() {
		a.set(func() { a.err = "Bağlantı yok, mesaj düzenlenemedi." })
		return
	}
	to, err := types.ParseJID(chat)
	if err != nil {
		return
	}
	_, err = cli.SendMessage(context.Background(), to,
		cli.BuildEdit(to, id, &waE2E.Message{Conversation: proto.String(text)}))
	if err != nil {
		log.Printf("edit: %v", err)
		a.set(func() { a.err = "Düzenlenemedi: " + err.Error() })
		return
	}
	a.db.SetText(chat, id, text)
	a.refresh(chat)
}

func (a *App) finishSend(chat, id string, err error) {
	if err != nil {
		log.Printf("send: %v", err)
		a.db.SetState(chat, id, store.StateFailed)
		a.set(func() { a.err = "Gönderilemedi: " + err.Error() })
	} else {
		a.db.SetState(chat, id, store.StateOK)
		a.db.RaiseAck(chat, []string{id}, store.AckSent)
	}
	a.refresh(chat)
}

var (
	videoExts = map[string]string{".mp4": "video/mp4", ".m4v": "video/mp4", ".3gp": "video/3gpp"}
	imageExts = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".webp": true}
)

func (a *App) sendFile(chat, path, caption string) {
	cli := a.client()
	if !a.connected() {
		a.set(func() { a.err = "Bağlantı yok, dosya gönderilemedi." })
		return
	}
	to, err := types.ParseJID(chat)
	if err != nil {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		a.set(func() { a.err = "Dosya okunamadı: " + err.Error() })
		return
	}
	ext := strings.ToLower(filepath.Ext(path))
	id := cli.GenerateMessageID()
	own := ownJID(cli)
	m := store.Msg{ID: id, Chat: chat, ChatRaw: chat, Sender: own, SenderRaw: own, FromMe: true, TS: a.db.OrderTS(chat, time.Now().Unix()),
		Text: caption, Read: true, State: store.StateSending, Local: path, Size: int64(len(data))}

	var img image.Image
	switch {
	case imageExts[ext]:
		img, _, err = image.Decode(bytes.NewReader(data))
		if err != nil {
			m.Kind = store.KindDoc
			break
		}
		m.Kind, m.Mime = store.KindImage, "image/jpeg"
		if ext != ".jpg" && ext != ".jpeg" { // WhatsApp images are JPEG
			var buf bytes.Buffer
			jpeg.Encode(&buf, img, &jpeg.Options{Quality: 92})
			data = buf.Bytes()
			m.Size = int64(len(data))
		}
		m.W, m.H = img.Bounds().Dx(), img.Bounds().Dy()
	case videoExts[ext] != "":
		m.Kind, m.Mime = store.KindVideo, videoExts[ext]
		if thumb := videoFrame(path); thumb != nil {
			img, _, _ = image.Decode(bytes.NewReader(thumb))
		}
		if img != nil {
			m.W, m.H = img.Bounds().Dx(), img.Bounds().Dy()
		}
	default:
		m.Kind = store.KindDoc
	}
	if m.Kind == store.KindDoc {
		m.FileName = filepath.Base(path)
		m.Mime = mimeFor(ext)
	}
	if img != nil {
		var buf bytes.Buffer
		jpeg.Encode(&buf, imaging.Fit(img, image.Pt(96, 96)), &jpeg.Options{Quality: 70})
		m.Thumb = buf.Bytes()
	}

	store.Insert(a.db, m) // show it right away in a "sending" state
	a.db.MarkReadLocal(chat)
	a.refresh(chat)

	mt := map[string]whatsmeow.MediaType{store.KindImage: whatsmeow.MediaImage, store.KindVideo: whatsmeow.MediaVideo,
		store.KindDoc: whatsmeow.MediaDocument}[m.Kind]
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	up, err := cli.Upload(ctx, data, mt)
	if err != nil {
		a.finishSend(chat, id, fmt.Errorf("yükleme: %w", err))
		return
	}
	msg := &waE2E.Message{}
	switch m.Kind {
	case store.KindImage:
		msg.ImageMessage = &waE2E.ImageMessage{Caption: optional(caption), Mimetype: proto.String(m.Mime),
			URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256,
			FileSHA256: up.FileSHA256, FileLength: &up.FileLength, JPEGThumbnail: m.Thumb,
			Width: proto.Uint32(uint32(m.W)), Height: proto.Uint32(uint32(m.H))}
	case store.KindVideo:
		msg.VideoMessage = &waE2E.VideoMessage{Caption: optional(caption), Mimetype: proto.String(m.Mime),
			URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256,
			FileSHA256: up.FileSHA256, FileLength: &up.FileLength, JPEGThumbnail: m.Thumb}
		if m.W > 0 {
			msg.VideoMessage.Width, msg.VideoMessage.Height = proto.Uint32(uint32(m.W)), proto.Uint32(uint32(m.H))
		}
	default:
		msg.DocumentMessage = &waE2E.DocumentMessage{Caption: optional(caption), Mimetype: proto.String(m.Mime),
			FileName: proto.String(m.FileName), Title: proto.String(m.FileName),
			URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256,
			FileSHA256: up.FileSHA256, FileLength: &up.FileLength}
	}
	a.db.SetRaw(chat, id, rawMedia(msg))
	_, err = cli.SendMessage(context.Background(), to, msg, whatsmeow.SendRequestExtra{ID: id})
	a.finishSend(chat, id, err)
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func mimeFor(ext string) string {
	switch ext {
	case ".pdf":
		return "application/pdf"
	case ".zip":
		return "application/zip"
	case ".txt":
		return "text/plain"
	case ".mov":
		return "video/quicktime"
	case ".mp3":
		return "audio/mpeg"
	case ".docx":
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case ".xlsx":
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	}
	return "application/octet-stream"
}

// videoFrame grabs a JPEG frame with ffmpeg when it is installed; nil otherwise.
func videoFrame(path string) []byte {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil
	}
	cmd := exec.Command(ff, "-v", "quiet", "-ss", "0.5", "-i", path, "-frames:v", "1",
		"-vf", "scale=320:-2", "-f", "image2pipe", "-vcodec", "mjpeg", "-")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	out, err := cmd.Output()
	if err != nil || len(out) == 0 {
		return nil
	}
	return out
}
