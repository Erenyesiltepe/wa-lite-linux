// Package app is wa-lite's core: it owns the WhatsApp connection, keeps the
// message cache up to date, and exposes an immutable Snapshot for the UI plus
// a small set of actions (select, send, download, ...).
//
// The UI never touches whatsmeow or SQLite directly; it reads Snapshot once
// per frame and calls methods here, which do their work off the UI goroutine.
package app

import (
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/store/sqlstore"

	"wa-lite/internal/store"
)

// Connection states shown in the sidebar.
const (
	StatusConnecting = "Bağlanıyor"
	StatusOnline     = "Bağlı"
	StatusOffline    = "Bağlantı yok"
)

// Page sizes for lazy loading.
const (
	chatPage = 60
	msgPage  = 80
)

// App is the application core. Create it with New and start it with Start.
type App struct {
	db        *store.DB
	container *sqlstore.Container
	onChange  func() // asks the UI to redraw

	mu        sync.Mutex
	cli       *whatsmeow.Client
	loggedIn  bool
	ready     bool
	status    string
	qr        string
	err       string
	toast     string
	chats     []store.Chat
	chatLimit int
	chatsMore bool
	archView  bool // sidebar shows the archive
	archCount int
	selected  string
	msgs      []store.Msg
	msgLimit  int
	msgsMore  bool
	focused   bool
	marking   map[string]bool
	attach    []string // files picked for the open chat, sent with the next Enter
	busy      map[string]bool
	presence  map[string]*presence
	members   map[string][]Member // group participants, for @mentions
	hwnd      uintptr
	updateTag string // a newer release, downloaded and ready to install
	updating  bool
	sounding  string   // key of the sticker whose sound is on
	soundTurn int      // counts plays and stops, so a finished clip does not end a newer one
	sent      []string // sticker files the user sent lately, for the tray

	sentSync atomic.Bool // sent stickers were fetched this session
	syncMu   sync.Mutex  // one app state patch at a time
	pendMu   sync.Mutex
	pending  map[appstate.WAPatchName][]stateChange // changes waiting for a broken collection to recover
	asked    map[appstate.WAPatchName]time.Time     // last recovery request

	nameMu    sync.Mutex
	nameCache map[string]string
}

// Presence is what the UI shows about the open chat's other side.
type Presence struct {
	Online   bool
	LastSeen time.Time
	Typing   []string // names of people typing; in a DM, the contact's name
}

type presence struct {
	online   bool
	lastSeen time.Time
	typers   map[string]typer // by sender JID
}

type typer struct {
	name string
	at   time.Time
}

// Member is a group participant that can be @mentioned.
type Member struct {
	JID  string // the JID WhatsApp expects in mentions (phone number or LID)
	Name string
}

// Snapshot is everything the UI draws, copied under the lock once per frame.
type Snapshot struct {
	Ready, LoggedIn bool
	Status, QR, Err string
	Toast           string
	Chats           []store.Chat
	ChatsMore       bool
	ArchiveView     bool
	ArchivedCount   int
	Selected        string
	Msgs            []store.Msg
	MsgsMore        bool
	Attach          []string
	Busy            map[string]bool
	Presence        Presence
	Members         []Member
	UpdateTag       string // set when a newer release is ready to install
	Updating        bool
	Sounding        string   // key of the sticker whose sound is on
	SentStickers    []string // sticker files the user sent lately, newest first
	Own             string   // the user's own JID
}

// New creates the core. onChange is called (from any goroutine) when the UI should redraw.
func New(onChange func()) *App {
	return &App{
		onChange:  onChange,
		status:    StatusConnecting,
		chatLimit: chatPage,
		msgLimit:  msgPage,
		focused:   true,
		nameCache: map[string]string{},
		marking:   map[string]bool{},
		busy:      map[string]bool{},
		presence:  map[string]*presence{},
		members:   map[string][]Member{},
		pending:   map[appstate.WAPatchName][]stateChange{},
		asked:     map[appstate.WAPatchName]time.Time{},
	}
}

// Snapshot returns a consistent copy of the state for one frame.
func (a *App) Snapshot() Snapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	busy := make(map[string]bool, len(a.busy))
	for k, v := range a.busy {
		busy[k] = v
	}
	own := ""
	if a.cli != nil {
		own = ownJID(a.cli)
	}
	var pr Presence
	if p := a.presence[a.selected]; p != nil {
		pr.Online, pr.LastSeen = p.online, p.lastSeen
		for _, t := range p.typers {
			if time.Since(t.at) < 20*time.Second { // a missed "paused" must not stick
				pr.Typing = append(pr.Typing, t.name)
			}
		}
	}
	return Snapshot{
		Ready: a.ready, LoggedIn: a.loggedIn,
		Status: a.status, QR: a.qr, Err: a.err, Toast: a.toast,
		Chats: a.chats, ChatsMore: a.chatsMore,
		ArchiveView: a.archView, ArchivedCount: a.archCount,
		Selected: a.selected, Msgs: a.msgs, MsgsMore: a.msgsMore,
		Attach: append([]string(nil), a.attach...), Busy: busy,
		Presence: pr, Members: a.members[a.selected],
		UpdateTag: a.updateTag, Updating: a.updating,
		Sounding: a.sounding, SentStickers: a.sent, Own: own,
	}
}

func (a *App) changed() {
	if a.onChange != nil {
		a.onChange()
	}
}

// set mutates state under the lock and requests a redraw.
func (a *App) set(f func()) {
	a.mu.Lock()
	f()
	a.mu.Unlock()
	a.changed()
}

func (a *App) client() *whatsmeow.Client {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cli
}

// ShowToast shows a short message at the bottom of the window for 3 seconds.
func (a *App) ShowToast(s string) {
	a.set(func() { a.toast = s })
	time.AfterFunc(3*time.Second, func() {
		a.set(func() {
			if a.toast == s {
				a.toast = ""
			}
		})
	})
}

// SetWindow records the native window handle (used as dialog owner and for the clipboard).
func (a *App) SetWindow(hwnd uintptr) { a.set(func() { a.hwnd = hwnd }) }

// Window returns the native window handle.
func (a *App) Window() uintptr {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.hwnd
}

// SetFocused tells the core whether the window has focus; it drives "online"
// presence and read receipts, like WhatsApp Web.
func (a *App) SetFocused(f bool) {
	a.mu.Lock()
	changed := a.focused != f
	a.focused = f
	a.mu.Unlock()
	if changed {
		go a.updateAvailability()
		a.changed()
	}
}

// Focused reports whether the window has focus.
func (a *App) Focused() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.focused
}

// DataDir is where the session, cache and media live (%APPDATA%\wa-lite).
func DataDir() string {
	base, err := os.UserConfigDir()
	if err != nil {
		base = "."
	}
	dir := filepath.Join(base, "wa-lite")
	os.MkdirAll(dir, 0o700)
	return dir
}

func subDir(name string) string {
	d := filepath.Join(DataDir(), name)
	os.MkdirAll(d, 0o700)
	return d
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}
