package store

import (
	"database/sql"
	"errors"
	"log"
)

// Insert stores a message and bumps the chat's last message. Reports whether it was new.
func Insert(x Execer, m Msg) bool {
	res, err := x.Exec(`INSERT OR IGNORE INTO messages(chat,id,chat_raw,sender,sender_raw,from_me,ts,text,read,state,
		kind,raw,thumb,w,h,file_name,size,mime,local,ack,reply_id,reply_to,reply_text,snd) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		m.Chat, m.ID, m.ChatRaw, m.Sender, m.SenderRaw, m.FromMe, m.TS, m.Text, m.Read, m.State,
		m.Kind, m.Raw, m.Thumb, m.W, m.H, m.FileName, m.Size, m.Mime, m.Local, m.Ack,
		m.ReplyID, m.ReplyTo, m.ReplyText, m.Snd)
	if err != nil {
		log.Printf("insert msg: %v", err)
		return false
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false
	}
	_, err = x.Exec(`INSERT INTO chats(jid,last_ts,last_text) VALUES(?,?,?)
		ON CONFLICT(jid) DO UPDATE SET last_ts=excluded.last_ts, last_text=excluded.last_text
		WHERE excluded.last_ts >= chats.last_ts`, m.Chat, m.TS, Preview(m))
	if err != nil {
		log.Printf("upsert chat: %v", err)
	}
	return true
}

// SetUnread sets a chat's unread counter.
func SetUnread(x Execer, chat string, n int) {
	x.Exec(`UPDATE chats SET unread=? WHERE jid=?`, n, chat)
}

// PutName remembers a display name (group subject, push name) for a JID.
func PutName(x Execer, jid, name string) {
	if name == "" {
		return
	}
	x.Exec(`INSERT INTO names(jid,name) VALUES(?,?) ON CONFLICT(jid) DO UPDATE SET name=excluded.name`, jid, name)
}

// LatestTS is the timestamp of the newest message in chat (0 if none).
func (d *DB) LatestTS(chat string) int64 {
	var ts int64
	d.QueryRow(`SELECT COALESCE(MAX(ts),0) FROM messages WHERE chat=?`, chat).Scan(&ts)
	return ts
}

// OrderTS keeps live messages in arrival order. Phones' clocks differ by a few
// seconds, so a reply can carry an earlier stamp than the message it answers;
// a stamp slightly behind the newest message is lifted to it.
func (d *DB) OrderTS(chat string, ts int64) int64 {
	if latest := d.LatestTS(chat); ts < latest && latest-ts <= 120 {
		return latest
	}
	return ts
}

// PutReaction records who reacted to a message with what; an empty emoji takes
// the reaction back. An older event never overrides a newer one.
func PutReaction(x Execer, chat, msg, sender, emoji string, ts int64) {
	if _, err := x.Exec(`INSERT INTO reactions(chat,msg,sender,emoji,ts) VALUES(?,?,?,?,?)
		ON CONFLICT(chat,msg,sender) DO UPDATE SET emoji=excluded.emoji, ts=excluded.ts WHERE excluded.ts>=reactions.ts`,
		chat, msg, sender, emoji, ts); err != nil {
		log.Printf("reaction: %v", err)
	}
}

// fillReactions adds the reactions of the newest limit messages to msgs.
func (d *DB) fillReactions(chat string, limit int, msgs []Msg) {
	rows, err := d.Query(`SELECT msg,sender,emoji FROM reactions WHERE chat=? AND emoji<>''
		AND msg IN (SELECT id FROM messages WHERE chat=? ORDER BY ts DESC, rowid DESC LIMIT ?) ORDER BY ts`, chat, chat, limit)
	if err != nil {
		return
	}
	defer rows.Close()
	by := map[string][]Reaction{}
	for rows.Next() {
		var id string
		var r Reaction
		if rows.Scan(&id, &r.Sender, &r.Emoji) == nil {
			by[id] = append(by[id], r)
		}
	}
	if len(by) == 0 {
		return
	}
	for i := range msgs {
		msgs[i].Reactions = by[msgs[i].ID]
	}
}

// Last returns the newest message of a chat (without media fields).
func (d *DB) Last(chat string) (m Msg, ok bool) {
	m.Chat = chat
	err := d.QueryRow(`SELECT id,chat_raw,sender,sender_raw,from_me,ts FROM messages WHERE chat=?
		ORDER BY ts DESC, rowid DESC LIMIT 1`, chat).Scan(&m.ID, &m.ChatRaw, &m.Sender, &m.SenderRaw, &m.FromMe, &m.TS)
	return m, err == nil
}

// RawJID is the chat's address as WhatsApp last used it (it may be an @lid
// one); synced state has to name the chat the same way.
func (d *DB) RawJID(chat string) string {
	raw := ""
	d.QueryRow(`SELECT chat_raw FROM messages WHERE chat=? AND from_me=0 AND chat_raw<>''
		ORDER BY ts DESC, rowid DESC LIMIT 1`, chat).Scan(&raw)
	if raw == "" {
		return chat
	}
	return raw
}

// OwnStickers lists the newest stickers the user sent, from any device.
func (d *DB) OwnStickers(limit int) []Msg {
	return d.stickers(`from_me=1 ORDER BY ts DESC LIMIT ?`, limit)
}

// StickersLike lists stickers whose stored message contains the given bytes
// (a file hash), newest first.
func (d *DB) StickersLike(b []byte) []Msg {
	if len(b) == 0 {
		return nil
	}
	return d.stickers(`instr(raw,?)>0 ORDER BY ts DESC LIMIT 5`, b)
}

// StickersWithSound lists copies of a sticker, named by the hash of its
// picture, that came with a sound; newest first.
func (d *DB) StickersWithSound(sum []byte) []Msg {
	if len(sum) == 0 {
		return nil
	}
	return d.stickers(`snd>0 AND instr(raw,?)>0 ORDER BY ts DESC LIMIT 5`, sum)
}

// AllStickers lists every sticker with its stored message.
func (d *DB) AllStickers() []Msg { return d.stickers(`1=1 LIMIT ?`, -1) }

// SetSound records the length of a sticker's sound.
func (d *DB) SetSound(chat, id string, sec int) {
	d.Exec(`UPDATE messages SET snd=? WHERE chat=? AND id=?`, sec, chat, id)
}

func (d *DB) stickers(where string, arg any) (out []Msg) {
	rows, err := d.Query(`SELECT chat,id,ts,mime,local,raw FROM messages WHERE kind='sticker' AND raw IS NOT NULL AND `+where, arg)
	if err != nil {
		log.Printf("stickers: %v", err)
		return nil
	}
	defer rows.Close()
	for rows.Next() {
		m := Msg{Kind: KindSticker}
		if rows.Scan(&m.Chat, &m.ID, &m.TS, &m.Mime, &m.Local, &m.Raw) == nil {
			out = append(out, m)
		}
	}
	return out
}

func (d *DB) refreshPreview(chat string) {
	var m Msg
	err := d.QueryRow(`SELECT from_me,text,kind,file_name FROM messages WHERE chat=? ORDER BY ts DESC, rowid DESC LIMIT 1`, chat).
		Scan(&m.FromMe, &m.Text, &m.Kind, &m.FileName)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return
	}
	last := "" // nothing left: an empty chat shows no preview
	if err == nil {
		last = Preview(m)
	}
	d.Exec(`UPDATE chats SET last_text=? WHERE jid=?`, last, chat)
}

// SetText replaces a message body (edits).
func (d *DB) SetText(chat, id, text string) {
	d.Exec(`UPDATE messages SET text=? WHERE chat=? AND id=?`, text, chat, id)
	d.refreshPreview(chat)
}

// Delete removes messages from this device's cache.
func (d *DB) Delete(chat string, ids ...string) {
	for _, id := range ids {
		d.Exec(`DELETE FROM messages WHERE chat=? AND id=?`, chat, id)
		d.Exec(`DELETE FROM reactions WHERE chat=? AND msg=?`, chat, id)
	}
	d.refreshPreview(chat)
}

// ClearChatUpTo empties a chat up to ts but keeps it in the list.
func (d *DB) ClearChatUpTo(chat string, ts int64) {
	d.Exec(`DELETE FROM messages WHERE chat=? AND ts<=?`, chat, ts)
	d.Exec(`UPDATE chats SET unread=0 WHERE jid=?`, chat)
	d.refreshPreview(chat)
}

// DeleteChatUpTo removes a chat's messages up to ts (a chat deleted on the
// phone); the row goes too when nothing newer is left.
func (d *DB) DeleteChatUpTo(chat string, ts int64) {
	d.Exec(`DELETE FROM messages WHERE chat=? AND ts<=?`, chat, ts)
	var n int
	d.QueryRow(`SELECT count(*) FROM messages WHERE chat=?`, chat).Scan(&n)
	if n == 0 {
		d.Exec(`DELETE FROM chats WHERE jid=?`, chat)
		d.Exec(`DELETE FROM reactions WHERE chat=?`, chat)
	} else {
		d.refreshPreview(chat)
	}
}

// SetDeleted turns a message into a "deleted" tombstone.
func (d *DB) SetDeleted(chat, id string) {
	d.Exec(`UPDATE messages SET text='', kind=?, raw=NULL, thumb=NULL WHERE chat=? AND id=?`, KindDeleted, chat, id)
	d.refreshPreview(chat)
}

func (d *DB) SetState(chat, id string, state int) {
	d.Exec(`UPDATE messages SET state=? WHERE chat=? AND id=?`, state, chat, id)
}

func (d *DB) SetLocal(chat, id, path string) {
	d.Exec(`UPDATE messages SET local=? WHERE chat=? AND id=?`, path, chat, id)
}

func (d *DB) SetRaw(chat, id string, raw []byte) {
	d.Exec(`UPDATE messages SET raw=? WHERE chat=? AND id=?`, raw, chat, id)
}

// Raw returns the stored protobuf of a media message.
func (d *DB) Raw(chat, id string) []byte {
	var b []byte
	d.QueryRow(`SELECT raw FROM messages WHERE chat=? AND id=?`, chat, id).Scan(&b)
	return b
}

// RaiseAck moves own messages forward to at least level (never back).
func (d *DB) RaiseAck(chat string, ids []string, level int) {
	for _, id := range ids {
		d.Exec(`UPDATE messages SET ack=? WHERE chat=? AND id=? AND from_me=1 AND ack<?`, level, chat, id, level)
	}
}

func (d *DB) AddUnread(chat string, n int) {
	d.Exec(`UPDATE chats SET unread=unread+? WHERE jid=?`, n, chat)
}

func (d *DB) Name(jid string) string {
	var n string
	d.QueryRow(`SELECT name FROM names WHERE jid=?`, jid).Scan(&n)
	return n
}

// Chats returns the most recent chats, newest first. more reports that older ones exist.
func (d *DB) Chats(limit int, archived bool) (out []Chat, more bool) {
	rows, err := d.Query(`SELECT jid,last_ts,last_text,unread,pinned,archived,
		COALESCE((SELECT CASE WHEN from_me THEN '' ELSE sender END FROM messages
			WHERE chat=chats.jid ORDER BY ts DESC, rowid DESC LIMIT 1),'')
		FROM chats WHERE archived=? AND (archived=1 OR last_ts>0)
		ORDER BY pinned DESC, pin_order ASC, last_ts DESC LIMIT ?`, archived, limit+1)
	if err != nil {
		log.Printf("chats: %v", err)
		return nil, false
	}
	defer rows.Close()
	for rows.Next() {
		var c Chat
		if rows.Scan(&c.JID, &c.LastTS, &c.LastText, &c.Unread, &c.Pinned, &c.Archived, &c.LastFrom) == nil {
			out = append(out, c)
		}
	}
	if len(out) > limit {
		return out[:limit], true
	}
	return out, false
}

// Messages returns the newest limit messages of a chat, oldest first. more reports that older ones exist.
func (d *DB) Messages(chat string, limit int) (out []Msg, more bool) {
	rows, err := d.Query(`SELECT id,chat_raw,sender,sender_raw,from_me,ts,text,read,state,
		kind,thumb,w,h,file_name,size,mime,local,ack,reply_id,reply_to,reply_text,snd FROM messages
		WHERE chat=? ORDER BY ts DESC, rowid DESC LIMIT ?`, chat, limit+1)
	if err != nil {
		log.Printf("messages: %v", err)
		return nil, false
	}
	defer rows.Close()
	for rows.Next() {
		m := Msg{Chat: chat}
		if rows.Scan(&m.ID, &m.ChatRaw, &m.Sender, &m.SenderRaw, &m.FromMe, &m.TS, &m.Text, &m.Read, &m.State,
			&m.Kind, &m.Thumb, &m.W, &m.H, &m.FileName, &m.Size, &m.Mime, &m.Local, &m.Ack,
			&m.ReplyID, &m.ReplyTo, &m.ReplyText, &m.Snd) == nil {
			out = append(out, m)
		}
	}
	rows.Close() // one connection: free it before the next query
	if len(out) > limit {
		out, more = out[:limit], true
	}
	d.fillReactions(chat, limit, out)
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, more
}

// UnreadIncoming lists incoming messages not yet read, for read receipts.
func (d *DB) UnreadIncoming(chat string) []Msg {
	rows, err := d.Query(`SELECT id,chat_raw,sender_raw FROM messages
		WHERE chat=? AND from_me=0 AND read=0 ORDER BY ts DESC LIMIT 200`, chat)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Msg
	for rows.Next() {
		m := Msg{Chat: chat}
		if rows.Scan(&m.ID, &m.ChatRaw, &m.SenderRaw) == nil {
			out = append(out, m)
		}
	}
	return out
}

// SetPinnedTx and SetArchivedTx mark chats from history sync inside a transaction.
func SetPinnedTx(x Execer, chat string, v bool) {
	if !v { // never create a row just to say "not pinned"
		x.Exec(`UPDATE chats SET pinned=0 WHERE jid=?`, chat)
		return
	}
	x.Exec(`INSERT INTO chats(jid,pinned) VALUES(?,1) ON CONFLICT(jid) DO UPDATE SET pinned=1
		WHERE pinned=0`, chat)
	// a newly pinned chat goes first
	x.Exec(`UPDATE chats SET pin_order=(SELECT COALESCE(MIN(pin_order),0)-1 FROM chats WHERE pinned=1 AND jid<>?)
		WHERE jid=? AND pin_order=0`, chat, chat)
}

// PinnedJIDs lists pinned chats in their display order.
func (d *DB) PinnedJIDs() (out []string) {
	rows, err := d.Query(`SELECT jid FROM chats WHERE pinned=1 AND archived=0 ORDER BY pin_order ASC, last_ts DESC`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	for rows.Next() {
		var j string
		if rows.Scan(&j) == nil {
			out = append(out, j)
		}
	}
	return out
}

// SetPinOrder stores the display order of the pinned chats.
func (d *DB) SetPinOrder(jids []string) {
	for i, j := range jids {
		d.Exec(`UPDATE chats SET pin_order=? WHERE jid=?`, i+1, j)
	}
}

func SetArchivedTx(x Execer, chat string, v bool) {
	if !v {
		x.Exec(`UPDATE chats SET archived=0 WHERE jid=?`, chat)
		return
	}
	x.Exec(`INSERT INTO chats(jid,archived) VALUES(?,1) ON CONFLICT(jid) DO UPDATE SET archived=1`, chat)
}

// SetPinned pins or unpins a chat (pinned chats sort first).
func (d *DB) SetPinned(chat string, v bool) { SetPinnedTx(d, chat, v) }

// SetArchived archives or restores a chat; archiving also unpins it.
func (d *DB) SetArchived(chat string, v bool) {
	SetArchivedTx(d, chat, v)
	if v {
		d.Exec(`UPDATE chats SET pinned=0 WHERE jid=?`, chat)
	}
}

// ArchivedCount is the number of archived chats.
func (d *DB) ArchivedCount() (n int) {
	d.QueryRow(`SELECT count(*) FROM chats WHERE archived=1`).Scan(&n)
	return
}

// ReadUpTo marks a chat read up to the newest of the given messages (read on
// another device); later ones stay unread.
func (d *DB) ReadUpTo(chat string, ids []string) {
	var ts int64
	for _, id := range ids {
		var t int64
		d.QueryRow(`SELECT ts FROM messages WHERE chat=? AND id=?`, chat, id).Scan(&t)
		ts = max(ts, t)
	}
	if ts == 0 {
		return
	}
	d.Exec(`UPDATE messages SET read=1 WHERE chat=? AND read=0 AND ts<=?`, chat, ts)
	d.Exec(`UPDATE chats SET unread=(SELECT count(*) FROM messages WHERE chat=? AND from_me=0 AND read=0) WHERE jid=?`, chat, chat)
}

// UnreadChats counts the chats with unread messages, as the phone's badge does.
func (d *DB) UnreadChats() (n int) {
	d.QueryRow(`SELECT count(*) FROM chats WHERE archived=0 AND unread>0`).Scan(&n)
	return
}

func (d *DB) MarkReadLocal(chat string) {
	d.Exec(`UPDATE messages SET read=1 WHERE chat=? AND read=0`, chat)
	d.Exec(`UPDATE chats SET unread=0 WHERE jid=?`, chat)
}

func (d *DB) AvatarInfo(jid string) (picID string, fetched int64) {
	d.QueryRow(`SELECT pic_id,fetched FROM avatars WHERE jid=?`, jid).Scan(&picID, &fetched)
	return
}

func (d *DB) SetAvatar(jid, picID string, fetched int64) {
	d.Exec(`INSERT INTO avatars(jid,pic_id,fetched) VALUES(?,?,?)
		ON CONFLICT(jid) DO UPDATE SET pic_id=excluded.pic_id, fetched=excluded.fetched`, jid, picID, fetched)
}
