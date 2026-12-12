package store

import (
	"fmt"
	"path/filepath"
	"testing"
)

func TestPaging(t *testing.T) {
	db, reset, err := Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil || reset {
		t.Fatalf("open: %v reset=%v", err, reset)
	}
	t.Cleanup(func() { db.Close() })
	for i := 0; i < 25; i++ {
		Insert(db, Msg{Chat: "a@s.whatsapp.net", ID: fmt.Sprint(i), TS: int64(i), Text: fmt.Sprint("m", i)})
	}
	msgs, more := db.Messages("a@s.whatsapp.net", 10)
	if len(msgs) != 10 || !more {
		t.Fatalf("got %d more=%v", len(msgs), more)
	}
	if msgs[0].ID != "15" || msgs[9].ID != "24" {
		t.Errorf("want newest 10 oldest-first, got %s..%s", msgs[0].ID, msgs[9].ID)
	}
	if _, more := db.Messages("a@s.whatsapp.net", 25); more {
		t.Error("more reported past the end")
	}
	if !Insert(db, Msg{Chat: "b@s.whatsapp.net", ID: "x", TS: 100, Text: "hi", FromMe: true}) {
		t.Fatal("insert b")
	}
	if Insert(db, Msg{Chat: "b@s.whatsapp.net", ID: "x", TS: 100, Text: "hi"}) {
		t.Error("duplicate insert reported as new")
	}
	chats, more := db.Chats(1, false)
	if len(chats) != 1 || !more || chats[0].JID != "b@s.whatsapp.net" || chats[0].LastText != "Sen: hi" {
		t.Errorf("chats = %+v more=%v", chats, more)
	}
}

func TestChatsLastFrom(t *testing.T) {
	db, _, err := Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	g := "1@g.us"
	Insert(db, Msg{Chat: g, ID: "1", TS: 1, Text: "a", Sender: "x@s.whatsapp.net"})
	Insert(db, Msg{Chat: g, ID: "2", TS: 2, Text: "b", Sender: "y@s.whatsapp.net"})
	if c, _ := db.Chats(10, false); len(c) != 1 || c[0].LastFrom != "y@s.whatsapp.net" || c[0].LastText != "b" {
		t.Fatalf("chats = %+v", c)
	}
	Insert(db, Msg{Chat: g, ID: "3", TS: 3, Text: "c", Sender: "me@s.whatsapp.net", FromMe: true})
	if c, _ := db.Chats(10, false); c[0].LastFrom != "" || c[0].LastText != "Sen: c" {
		t.Fatalf("own last message: %+v", c[0])
	}
}

func TestRaiseAckNeverLowers(t *testing.T) {
	db, _, _ := Open(filepath.Join(t.TempDir(), "app.db"))
	t.Cleanup(func() { db.Close() })
	Insert(db, Msg{Chat: "c", ID: "1", TS: 1, Text: "x", FromMe: true})
	db.RaiseAck("c", []string{"1"}, AckRead)
	db.RaiseAck("c", []string{"1"}, AckDelivered)
	msgs, _ := db.Messages("c", 1)
	if msgs[0].Ack != AckRead {
		t.Errorf("ack = %d", msgs[0].Ack)
	}
}

func TestReactions(t *testing.T) {
	db, _, err := Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	Insert(db, Msg{Chat: "c", ID: "1", TS: 1, Text: "x"})
	PutReaction(db, "c", "1", "a", "👍", 10)
	PutReaction(db, "c", "1", "b", "❤️", 11)
	PutReaction(db, "c", "1", "a", "😂", 5) // older than what is stored: ignored
	msgs, _ := db.Messages("c", 10)
	if r := msgs[0].Reactions; len(r) != 2 || r[0] != (Reaction{"a", "👍"}) || r[1] != (Reaction{"b", "❤️"}) {
		t.Fatalf("reactions = %+v", r)
	}
	PutReaction(db, "c", "1", "a", "", 12) // taken back
	msgs, _ = db.Messages("c", 10)
	if r := msgs[0].Reactions; len(r) != 1 || r[0].Sender != "b" {
		t.Fatalf("after removal: %+v", r)
	}
}

func TestClearKeepsChatDeleteDropsIt(t *testing.T) {
	db, _, _ := Open(filepath.Join(t.TempDir(), "app.db"))
	t.Cleanup(func() { db.Close() })
	for _, c := range []string{"a", "b"} {
		Insert(db, Msg{Chat: c, ID: "1", TS: 1, Text: "old"})
		Insert(db, Msg{Chat: c, ID: "2", TS: 5, Text: "mid"})
	}
	Insert(db, Msg{Chat: "b", ID: "3", TS: 9, Text: "new"})
	db.ClearChatUpTo("a", 5)
	db.DeleteChatUpTo("b", 5)
	chats, _ := db.Chats(10, false)
	if len(chats) != 2 {
		t.Fatalf("chats = %+v", chats)
	}
	for _, c := range chats {
		if want := map[string]string{"a": "", "b": "new"}[c.JID]; c.LastText != want {
			t.Errorf("%s: preview %q, want %q", c.JID, c.LastText, want)
		}
	}
	db.DeleteChatUpTo("b", 9)
	if chats, _ = db.Chats(10, false); len(chats) != 1 || chats[0].JID != "a" {
		t.Errorf("after delete: %+v", chats)
	}
}

// A cache written by the previous version keeps its messages.
func TestMigrateV6(t *testing.T) {
	p := filepath.Join(t.TempDir(), "app.db")
	db, _, _ := Open(p)
	Insert(db, Msg{Chat: "c", ID: "1", TS: 1, Text: "x"})
	db.Exec(`ALTER TABLE messages DROP COLUMN snd`)
	db.Exec(`DROP TABLE reactions`)
	db.Exec(`PRAGMA user_version = 6`)
	db.Close()
	db, reset, err := Open(p)
	if err != nil || reset || db.From != 6 {
		t.Fatalf("open: %v reset=%v from=%d", err, reset, db.From)
	}
	t.Cleanup(func() { db.Close() })
	db.SetSound("c", "1", 4)
	if msgs, _ := db.Messages("c", 5); len(msgs) != 1 || msgs[0].Snd != 4 {
		t.Fatalf("msgs = %+v", msgs)
	}
}

func TestReadUpTo(t *testing.T) {
	db, _, _ := Open(filepath.Join(t.TempDir(), "app.db"))
	t.Cleanup(func() { db.Close() })
	for i := 1; i <= 3; i++ {
		Insert(db, Msg{Chat: "g", ID: fmt.Sprint(i), TS: int64(i), Text: "x"})
		db.AddUnread("g", 1)
	}
	if n := db.UnreadChats(); n != 1 {
		t.Errorf("three messages in one chat count as %d chats", n)
	}
	db.ReadUpTo("g", []string{"2"})
	if c, _ := db.Chats(5, false); c[0].Unread != 1 {
		t.Errorf("unread = %d, want 1", c[0].Unread)
	}
	db.ReadUpTo("g", []string{"3"})
	if n := db.UnreadChats(); n != 0 {
		t.Errorf("still %d unread", n)
	}
}
