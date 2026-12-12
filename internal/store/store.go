// Package store keeps wa-lite's own view of chats and messages in SQLite.
//
// It is separate from whatsmeow's session store (keys, contacts): this one is
// the cache the UI reads from, shaped for fast paging.
package store

import (
	"database/sql"
	"fmt"
	"path/filepath"

	_ "modernc.org/sqlite" // pure-Go SQLite driver
)

// DB is the message cache.
type DB struct {
	*sql.DB
	From int // schema version found on disk, so the app can backfill after a migration
}

// Execer is satisfied by *DB and *sql.Tx, so writes can run inside a transaction.
type Execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

const schemaVersion = 7

const schema = `
CREATE TABLE IF NOT EXISTS chats(
	jid TEXT PRIMARY KEY,
	last_ts INTEGER NOT NULL DEFAULT 0,
	last_text TEXT NOT NULL DEFAULT '',
	unread INTEGER NOT NULL DEFAULT 0,
	pinned INTEGER NOT NULL DEFAULT 0,
	pin_order INTEGER NOT NULL DEFAULT 0,
	archived INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS chats_last_ts ON chats(last_ts DESC);
CREATE TABLE IF NOT EXISTS messages(
	chat TEXT NOT NULL,
	id TEXT NOT NULL,
	chat_raw TEXT NOT NULL DEFAULT '',
	sender TEXT NOT NULL DEFAULT '',
	sender_raw TEXT NOT NULL DEFAULT '',
	from_me INTEGER NOT NULL DEFAULT 0,
	ts INTEGER NOT NULL,
	text TEXT NOT NULL DEFAULT '',
	read INTEGER NOT NULL DEFAULT 0,
	state INTEGER NOT NULL DEFAULT 0,
	kind TEXT NOT NULL DEFAULT '',
	raw BLOB,
	thumb BLOB,
	w INTEGER NOT NULL DEFAULT 0,
	h INTEGER NOT NULL DEFAULT 0,
	file_name TEXT NOT NULL DEFAULT '',
	size INTEGER NOT NULL DEFAULT 0,
	mime TEXT NOT NULL DEFAULT '',
	local TEXT NOT NULL DEFAULT '',
	ack INTEGER NOT NULL DEFAULT 0,
	reply_id TEXT NOT NULL DEFAULT '',
	reply_to TEXT NOT NULL DEFAULT '',
	reply_text TEXT NOT NULL DEFAULT '',
	snd INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY(chat, id)
);
CREATE INDEX IF NOT EXISTS messages_chat_ts ON messages(chat, ts);
CREATE TABLE IF NOT EXISTS reactions(
	chat TEXT NOT NULL,
	msg TEXT NOT NULL,
	sender TEXT NOT NULL,
	emoji TEXT NOT NULL,
	ts INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY(chat, msg, sender)
);
CREATE TABLE IF NOT EXISTS names(
	jid TEXT PRIMARY KEY,
	name TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS avatars(
	jid TEXT PRIMARY KEY,
	pic_id TEXT NOT NULL DEFAULT '',
	fetched INTEGER NOT NULL DEFAULT 0
);
`

// Open opens (and migrates) the cache at path. reset reports that a layout too
// old to migrate was wiped; the WhatsApp session must then be re-linked so the
// phone sends the history again.
func Open(path string) (d *DB, reset bool, err error) {
	dsn := "file:" + filepath.ToSlash(path) +
		"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, false, err
	}
	db.SetMaxOpenConns(1)

	var ver int
	db.QueryRow(`PRAGMA user_version`).Scan(&ver)
	from := ver
	if ver == 2 { // v3 only adds delivery/read state
		db.Exec(`ALTER TABLE messages ADD COLUMN ack INTEGER NOT NULL DEFAULT 0`)
		ver = 3
	}
	if ver == 3 { // v4 adds the quoted message of a reply
		db.Exec(`ALTER TABLE messages ADD COLUMN reply_id TEXT NOT NULL DEFAULT ''`)
		db.Exec(`ALTER TABLE messages ADD COLUMN reply_to TEXT NOT NULL DEFAULT ''`)
		db.Exec(`ALTER TABLE messages ADD COLUMN reply_text TEXT NOT NULL DEFAULT ''`)
		ver = 4
	}
	if ver == 4 { // v5 adds pinned/archived chats
		db.Exec(`ALTER TABLE chats ADD COLUMN pinned INTEGER NOT NULL DEFAULT 0`)
		db.Exec(`ALTER TABLE chats ADD COLUMN archived INTEGER NOT NULL DEFAULT 0`)
		ver = 5
	}
	if ver == 5 { // v6 adds the order of pinned chats
		db.Exec(`ALTER TABLE chats ADD COLUMN pin_order INTEGER NOT NULL DEFAULT 0`)
		ver = 6
	}
	if ver == 6 { // v7 adds reactions (a new table) and the sound of a sticker
		db.Exec(`ALTER TABLE messages ADD COLUMN snd INTEGER NOT NULL DEFAULT 0`)
		ver = schemaVersion
	}
	if ver != schemaVersion {
		var n int
		db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name='messages'`).Scan(&n)
		reset = n > 0
		db.Exec(`DROP TABLE IF EXISTS messages; DROP TABLE IF EXISTS chats; DROP TABLE IF EXISTS avatars;`)
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, false, err
	}
	db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, schemaVersion))
	return &DB{DB: db, From: from}, reset, nil
}
