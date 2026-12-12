package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"

	"wa-lite/internal/audio"
	"wa-lite/internal/imaging"
	"wa-lite/internal/store"
)

func stickerDir() string { return subDir(filepath.Join("media", "stickers")) }

// Stickers lists the stickers known to this device (received, sent or added),
// most recently used first.
func Stickers() []string {
	ents, err := os.ReadDir(stickerDir())
	if err != nil {
		return nil
	}
	type f struct {
		p string
		t time.Time
	}
	var fs []f
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".webp") {
			continue
		}
		if i, err := e.Info(); err == nil && i.Size() > 0 {
			fs = append(fs, f{filepath.Join(stickerDir(), e.Name()), i.ModTime()})
		}
	}
	sort.Slice(fs, func(i, j int) bool { return fs[i].t.After(fs[j].t) })
	out := make([]string, len(fs))
	for i, x := range fs {
		out[i] = x.p
	}
	return out
}

// AddStickers copies .webp files into the sticker collection.
func (a *App) AddStickers(paths []string) int {
	n := 0
	for _, p := range paths {
		if strings.ToLower(filepath.Ext(p)) != ".webp" {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil || len(b) == 0 {
			continue
		}
		sum := sha256.Sum256(b)
		dst := filepath.Join(stickerDir(), hex.EncodeToString(sum[:])+".webp")
		if os.WriteFile(dst, b, 0o600) == nil {
			n++
		}
	}
	if n == 0 {
		a.ShowToast("Yalnızca .webp dosyaları çıkartma olarak eklenebilir")
	} else {
		a.ShowToast(fmt.Sprintf("%d çıkartma eklendi", n))
	}
	return n
}

// SendSticker sends a sticker file to chat.
func (a *App) SendSticker(chat, path string, reply *Reply) {
	cli := a.client()
	if !a.connected() {
		a.set(func() { a.err = "Bağlantı yok, çıkartma gönderilemedi." })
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
	now := time.Now()
	os.Chtimes(path, now, now) // recently used floats to the top
	w, h := 512, 512
	if img, err := imaging.DecodeWebP(data); err == nil {
		w, h = img.Bounds().Dx(), img.Bounds().Dy()
	}
	id := cli.GenerateMessageID()
	own := ownJID(cli)
	m := store.Msg{ID: id, Chat: chat, ChatRaw: chat, Sender: own, SenderRaw: own, FromMe: true, TS: a.db.OrderTS(chat, now.Unix()),
		Read: true, State: store.StateSending, Kind: store.KindSticker, Mime: "image/webp",
		Local: path, Size: int64(len(data)), W: w, H: h}
	store.Insert(a.db, m)
	a.db.MarkReadLocal(chat)
	a.refresh(chat)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	st, err := a.stickerMessage(ctx, cli, path, data, w, h)
	if err != nil {
		a.finishSend(chat, id, fmt.Errorf("yükleme: %w", err))
		return
	}
	if reply != nil {
		st.ContextInfo = &waE2E.ContextInfo{StanzaID: &reply.ID, Participant: &reply.SenderRaw}
	}
	msg := &waE2E.Message{StickerMessage: st}
	a.db.SetRaw(chat, id, rawMedia(msg))
	if n := stickerSeconds(st); n > 0 {
		msg = &waE2E.Message{AudioStickerMessage: &waE2E.FutureProofMessage{Message: msg}} // WhatsApp's envelope for these
		a.db.SetSound(chat, id, n)
		a.refresh(chat)
	}
	_, err = cli.SendMessage(context.Background(), to, msg, whatsmeow.SendRequestExtra{ID: id})
	a.finishSend(chat, id, err)
	if err == nil {
		a.loadSentStickers()
	}
}

// forwardDays is how old a copy of a sticker may be to send its files again
// without uploading them; WhatsApp deletes media after about a month.
const forwardDays = 7

// stickerMessage builds the message for a sticker file. A sticker that was seen
// with a sound is sent with it: a recent copy is passed on as it is, otherwise
// picture and sound are uploaded.
func (a *App) stickerMessage(ctx context.Context, cli *whatsmeow.Client, path string, data []byte, w, h int) (*waE2E.StickerMessage, error) {
	sum := sha256.Sum256(data)
	voiced := a.db.StickersWithSound(sum[:])
	if len(voiced) > 0 && time.Since(time.Unix(voiced[0].TS, 0)) < forwardDays*24*time.Hour {
		var m waE2E.Message
		if proto.Unmarshal(voiced[0].Raw, &m) == nil && stickerSeconds(m.GetStickerMessage()) > 0 {
			st := m.GetStickerMessage()
			st.ContextInfo = nil // whoever it answered is not our business
			st.GetAudioMessage().ContextInfo = nil
			st.StickerSentTS = proto.Int64(time.Now().UnixMilli())
			return st, nil
		}
	}
	for _, m := range voiced {
		if _, err := a.stickerSound(m); err == nil { // now in the cache, read below
			break
		}
	}
	up, err := cli.Upload(ctx, data, whatsmeow.MediaImage)
	if err != nil {
		return nil, err
	}
	st := &waE2E.StickerMessage{Mimetype: proto.String("image/webp"),
		URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256,
		FileSHA256: up.FileSHA256, FileLength: &up.FileLength,
		Width: proto.Uint32(uint32(w)), Height: proto.Uint32(uint32(h)),
		IsAnimated: proto.Bool(bytes.Contains(data[:min(len(data), 4096)], []byte("ANIM")))}
	snd, err := os.ReadFile(soundPath(up.FileSHA256))
	if err != nil {
		return st, nil // silent
	}
	au, err := cli.Upload(ctx, snd, whatsmeow.MediaAudio)
	if err != nil {
		return nil, err
	}
	st.Audio = &waE2E.StickerMessage_AudioMessage{AudioMessage: &waE2E.AudioMessage{Mimetype: proto.String("audio/ogg; codecs=opus"),
		URL: &au.URL, DirectPath: &au.DirectPath, MediaKey: au.MediaKey, FileEncSHA256: au.FileEncSHA256,
		FileSHA256: au.FileSHA256, FileLength: &au.FileLength, Seconds: proto.Uint32(uint32(audio.Seconds(snd)))}}
	return st, nil
}

// soundPath is where the sound of a sticker is cached, named by the hash of
// the sticker's picture.
func soundPath(sum []byte) string {
	return filepath.Join(subDir(filepath.Join("media", "stickercache")), hex.EncodeToString(sum)+".ogg")
}

// stickerSound returns the cached sound of a sticker message, downloading it once.
func (a *App) stickerSound(m store.Msg) (string, error) {
	var msg waE2E.Message
	if err := proto.Unmarshal(a.db.Raw(m.Chat, m.ID), &msg); err != nil {
		return "", err
	}
	st := msg.GetStickerMessage()
	if stickerSeconds(st) == 0 || len(st.GetFileSHA256()) == 0 {
		return "", errors.New("ses yok")
	}
	p := soundPath(st.GetFileSHA256())
	if fileExists(p) {
		return p, nil
	}
	cli := a.client()
	if cli == nil {
		return "", errors.New("bağlı değil")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b, err := cli.Download(ctx, st.GetAudioMessage())
	if err != nil {
		return "", err
	}
	return p, os.WriteFile(p, b, 0o600)
}

// PlaySticker plays the sound of a sticker from the start.
func (a *App) PlaySticker(m store.Msg) {
	if m.Snd == 0 {
		return
	}
	var turn int
	a.set(func() {
		a.soundTurn++
		turn, a.sounding = a.soundTurn, m.Key()
	})
	over := func() { // a later clip or a stop may have taken over meanwhile
		a.set(func() {
			if a.soundTurn == turn {
				a.sounding = ""
			}
		})
	}
	p, err := a.stickerSound(m) // may download
	a.mu.Lock()
	wanted := a.soundTurn == turn
	a.mu.Unlock()
	if !wanted {
		return
	}
	if err == nil {
		err = audio.PlayOpus(p, over)
	}
	if err != nil {
		over()
		log.Printf("sticker sound %s: %v", m.ID, err)
		a.ShowToast("Çıkartmanın sesi açılamadı")
	}
}

// StopSound silences the sticker that is playing.
func (a *App) StopSound() {
	a.set(func() { a.soundTurn++; a.sounding = "" })
	audio.Stop()
}

// ToggleSound turns the sound of a sticker on or off.
func (a *App) ToggleSound(m store.Msg) {
	a.mu.Lock()
	on := a.sounding == m.Key()
	a.mu.Unlock()
	if on {
		a.StopSound()
	} else {
		a.PlaySticker(m)
	}
}

// sentStickers bounds the "recently sent" part of the tray.
const sentStickers = 60

// recentSent lists the user's newest distinct stickers: one message per file.
func (a *App) recentSent() (msgs []store.Msg, paths []string) {
	seen := map[string]bool{}
	for _, m := range a.db.OwnStickers(600) {
		p := stickerPath(m.Raw)
		if p == "" || seen[p] || m.Mime != "image/webp" {
			continue
		}
		seen[p] = true
		msgs, paths = append(msgs, m), append(paths, p)
		if len(msgs) == sentStickers {
			break
		}
	}
	return msgs, paths
}

// loadSentStickers publishes the sent stickers that are on disk.
func (a *App) loadSentStickers() {
	_, paths := a.recentSent()
	var have []string
	for _, p := range paths {
		if fileExists(p) {
			have = append(have, p)
		}
	}
	a.set(func() { a.sent = have })
}

// cacheSentStickers downloads the stickers the user sent lately from any
// device, so the tray offers the ones they really use. WhatsApp keeps files
// for about a month; older ones are gone and skipped.
func (a *App) cacheSentStickers() {
	if !a.sentSync.CompareAndSwap(false, true) {
		return
	}
	a.loadSentStickers()
	msgs, paths := a.recentSent()
	got, gone := 0, 0
	for i, m := range msgs {
		var raw waE2E.Message
		if proto.Unmarshal(m.Raw, &raw) == nil && stickerSeconds(raw.GetStickerMessage()) > 0 {
			a.stickerSound(m) // best effort, while it is still there
		}
		if fileExists(paths[i]) {
			continue
		}
		if _, err := a.download(m, paths[i]); err != nil {
			gone++
			continue
		}
		got++
	}
	if got > 0 {
		a.loadSentStickers()
	}
	log.Printf("sent stickers: %d fetched, %d no longer available", got, gone)
}

// backfillStickerSound marks the stickers stored before sounds were known.
func (a *App) backfillStickerSound() {
	for _, m := range a.db.AllStickers() {
		var msg waE2E.Message
		if proto.Unmarshal(m.Raw, &msg) != nil {
			continue
		}
		if n := stickerSeconds(msg.GetStickerMessage()); n > 0 {
			a.db.SetSound(m.Chat, m.ID, n)
		}
	}
}

// SaveSticker adds a received sticker to the tray, like "add to favourites".
func (a *App) SaveSticker(m store.Msg) {
	p, err := a.EnsureLocal(m)
	if err != nil {
		a.ShowToast("İndirilemedi: " + err.Error())
		return
	}
	if m.Snd > 0 { // keep the sound while WhatsApp still has it
		if _, err := a.stickerSound(m); err != nil {
			log.Printf("sticker sound %s: %v", m.ID, err)
		}
	}
	if a.AddStickers([]string{p}) > 0 {
		a.changed()
	}
}

// stickerSlots bounds parallel favourite-sticker downloads.
var stickerSlots = make(chan struct{}, 4)

// syncFavoriteSticker mirrors the phone's starred stickers into the tray (and
// removes the ones un-starred there). Only favourites are saved automatically.
func (a *App) syncFavoriteSticker(act *waSyncAction.StickerAction) {
	cli := a.client()
	if act == nil || cli == nil || act.GetDirectPath() == "" {
		return
	}
	dst := filepath.Join(stickerDir(), "fav-"+hex.EncodeToString(act.GetFileEncSHA256())+".webp")
	if !act.GetIsFavorite() {
		os.Remove(dst)
		a.changed()
		return
	}
	if fileExists(dst) || act.GetIsLottie() { // Lottie stickers are not WebP; we cannot draw them
		return
	}
	stickerSlots <- struct{}{} // a full sync delivers every favourite at once
	defer func() { <-stickerSlots }()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	data, err := cli.DownloadMediaWithPath(ctx, act.GetDirectPath(), act.GetFileEncSHA256(), nil, act.GetMediaKey(), whatsmeow.MediaImage, "image", true)
	if err != nil || len(data) == 0 {
		data = a.stickerFromChats(act.GetFileEncSHA256()) // its link expired: maybe it was also sent in a chat
	}
	if len(data) == 0 {
		log.Printf("favourite sticker %x: %v", act.GetFileEncSHA256()[:min(6, len(act.GetFileEncSHA256()))], err)
		return
	}
	if os.WriteFile(dst, data, 0o600) == nil {
		a.changed()
	}
}

// stickerFromChats finds a sticker file by its hash among the messages.
func (a *App) stickerFromChats(encSum []byte) []byte {
	for _, m := range a.db.StickersLike(encSum) {
		if p, err := a.EnsureLocal(m); err == nil {
			if b, err := os.ReadFile(p); err == nil {
				return b
			}
		}
	}
	return nil
}
