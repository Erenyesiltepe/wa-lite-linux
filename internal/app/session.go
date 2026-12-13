package app

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waCompanionReg"
	wastore "go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"wa-lite/internal/diag"
	"wa-lite/internal/store"
)

// Start opens the stores and connects. It blocks until the first connection
// attempt is under way; run it on its own goroutine.
func (a *App) Start() {
	go a.updateLoop()
	ctx := context.Background()
	dir := DataDir()
	db, reset, err := store.Open(filepath.Join(dir, "app.db"))
	if err != nil {
		a.set(func() { a.err = "Veritabanı açılamadı: " + err.Error() })
		return
	}
	a.db = db
	if reset {
		for _, f := range []string{"wa.db", "wa.db-wal", "wa.db-shm"} {
			os.Remove(filepath.Join(dir, f))
		}
	}

	wastore.SetOSInfo("wa-lite", [3]uint32{1, 0, 0})
	wastore.DeviceProps.PlatformType = waCompanionReg.DeviceProps_DESKTOP.Enum()

	dsn := "file:" + filepath.ToSlash(filepath.Join(dir, "wa.db")) + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)"
	a.container, err = sqlstore.New(ctx, "sqlite", dsn, diag.WALogger{})
	if err != nil {
		a.set(func() { a.err = "Oturum deposu açılamadı: " + err.Error() })
		return
	}
	if db.From > 0 && db.From < 7 {
		a.backfillStickerSound()
	}
	a.reloadChats()
	a.connect()
}

// Shutdown closes the connection.
func (a *App) Shutdown() {
	if c := a.client(); c != nil {
		c.Disconnect()
	}
}

// connect logs in with the stored device, or runs the QR pairing flow.
func (a *App) connect() {
	ctx := context.Background()
	dev, err := a.container.GetFirstDevice(ctx)
	if err != nil {
		a.set(func() { a.err = "Cihaz yüklenemedi: " + err.Error() })
		return
	}
	cli := whatsmeow.NewClient(dev, diag.WALogger{})
	cli.EmitAppStateEventsOnFullSync = true // pins and archive arrive with the first full sync
	cli.AddEventHandler(a.onEvent)
	loggedIn := dev.ID != nil
	a.set(func() {
		a.cli = cli
		a.loggedIn = loggedIn
		a.ready = true
		a.status = StatusConnecting
		a.qr = ""
	})

	if loggedIn {
		cli.InitialAutoReconnect = true // started at sign-in, often before the network is up
		if err := cli.Connect(); err != nil {
			log.Printf("connect: %v", err)
			a.set(func() { a.status = StatusOffline })
		}
		return
	}

	qrChan, err := cli.GetQRChannel(ctx)
	if err != nil {
		log.Printf("qr channel: %v", err)
		return
	}
	if err := cli.Connect(); err != nil {
		log.Printf("connect: %v", err)
		a.set(func() { a.status = StatusOffline })
		return
	}
	for item := range qrChan {
		switch item.Event {
		case "code":
			code := item.Code
			a.set(func() { a.qr = code })
		case "success":
			a.set(func() { a.qr = ""; a.loggedIn = true })
			return
		default: // timeout or pairing error: start over with a fresh code
			log.Printf("qr: %s %v", item.Event, item.Error)
			cli.Disconnect()
			time.Sleep(time.Second)
			go a.connect()
			return
		}
	}
}

func (a *App) onEvent(evt any) {
	switch v := evt.(type) {
	case *events.Connected:
		a.set(func() { a.status = StatusOnline })
		go a.syncGroupNames()
		go a.syncAppState()
		go a.cacheSentStickers()
		go a.updateAvailability()
	case *events.Disconnected, *events.StreamReplaced, *events.KeepAliveTimeout:
		a.set(func() { a.status = StatusOffline })
	case *events.KeepAliveRestored:
		a.set(func() { a.status = StatusOnline })
	case *events.LoggedOut:
		cli := a.client()
		go func() {
			cli.Disconnect()
			if cli.Store.ID != nil {
				cli.Store.Delete(context.Background())
			}
			a.connect()
		}()

	case *events.AppState:
		if len(v.Index) > 0 && v.Index[0] == appstate.IndexFavoriteSticker {
			go a.syncFavoriteSticker(v.SyncActionValue.GetStickerAction())
		}
	case *events.AppStateSyncError:
		go a.recoverAppState(v)
	case *events.AppStateSyncComplete:
		a.refresh("") // deletions and flags that came with the sync
		go a.appStateSynced(v.Name)
	case *events.Message:
		a.handleMessage(v, true)
	case *events.HistorySync:
		a.handleHistory(v)
	case *events.UndecryptableMessage:
		if v.IsUnavailable && v.UnavailableType == events.UnavailableTypeViewOnce {
			a.insertViewOnce(v.Info)
		}
	case *events.Receipt:
		a.handleReceipt(v)
	case *events.Pin:
		a.db.SetPinned(a.norm(a.client(), v.JID).String(), v.Action.GetPinned())
		a.reloadChats()
	case *events.DeleteChat:
		a.db.DeleteChatUpTo(a.norm(a.client(), v.JID).String(), v.Timestamp.Unix())
		a.dropOpenChat(a.norm(a.client(), v.JID).String())
		if !v.FromFullSync { // a full sync refreshes once, at its end
			a.refresh("")
		}
	case *events.ClearChat:
		a.db.ClearChatUpTo(a.norm(a.client(), v.JID).String(), v.Timestamp.Unix())
		if !v.FromFullSync {
			a.refresh("")
		}
	case *events.DeleteForMe:
		chat := a.norm(a.client(), v.ChatJID).String()
		a.db.Delete(chat, v.MessageID)
		if !v.FromFullSync {
			a.refresh(chat)
		}
	case *events.MarkChatAsRead:
		chat := a.norm(a.client(), v.JID).String()
		if v.Action.GetRead() && a.db.LatestTS(chat) <= max(v.Action.GetMessageRange().GetLastMessageTimestamp(), v.Timestamp.Unix()) {
			a.db.MarkReadLocal(chat)
			if !v.FromFullSync {
				a.reloadChats()
			}
		}
	case *events.Archive:
		a.db.SetArchived(a.norm(a.client(), v.JID).String(), v.Action.GetArchived())
		a.reloadChats()

	case *events.Presence:
		a.handlePresence(v)
	case *events.ChatPresence:
		a.handleChatPresence(v)

	case *events.PushName, *events.Contact, *events.BusinessName:
		a.clearNames()
		a.reloadChats()
	case *events.Picture:
		jid := a.norm(a.client(), v.JID).String()
		a.db.SetAvatar(jid, "", 0) // force a refetch
		avatarChanged(jid)
		a.changed()
	case *events.GroupInfo:
		if v.Name != nil {
			store.PutName(a.db, v.JID.String(), v.Name.Name)
			a.clearNames()
			a.reloadChats()
		}
		if len(v.Join) > 0 || len(v.Leave) > 0 {
			a.mu.Lock()
			delete(a.members, v.JID.String())
			a.mu.Unlock()
		}
	}
}

// norm maps hidden (@lid) user ids to phone-number JIDs so one person is one chat.
func (a *App) norm(cli *whatsmeow.Client, j types.JID) types.JID {
	j = j.ToNonAD()
	if j.Server == types.HiddenUserServer && cli != nil {
		if pn, err := cli.Store.LIDs.GetPNForLID(context.Background(), j); err == nil && !pn.IsEmpty() {
			return pn.ToNonAD()
		}
	}
	return j
}

func skipChat(j types.JID) bool {
	return j.IsEmpty() || j.Server == types.BroadcastServer || j.Server == types.NewsletterServer
}

func ownJID(cli *whatsmeow.Client) string {
	if cli.Store.ID != nil {
		return cli.Store.ID.ToNonAD().String()
	}
	return ""
}
