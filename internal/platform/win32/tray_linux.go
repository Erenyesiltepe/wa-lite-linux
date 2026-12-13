package win32

import (
	"bytes"
	"image"
	"image/png"
	"log"
	"sync"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"
)

const (
	busName     = "io.github.erberkk.walite" // owned by the running copy
	appPath     = dbus.ObjectPath("/wa_lite")
	itemPath    = dbus.ObjectPath("/StatusNotifierItem")
	itemIface   = "org.kde.StatusNotifierItem"
	menuPath    = dbus.ObjectPath("/MenuBar")
	menuIface   = "com.canonical.dbusmenu"
	watcherName = "org.kde.StatusNotifierWatcher"
)

// pixmap is an icon as StatusNotifierItem wants it: ARGB, big endian.
type pixmap struct {
	W, H int32
	Data []byte
}

type toolTip struct {
	Icon        string
	Pix         []pixmap
	Title, Text string
}

var (
	show = make(chan struct{}, 1) // somebody asked for the window

	trayMu        sync.Mutex
	bus           *dbus.Conn
	trayProps     *prop.Properties
	trayOn        bool // the desktop shows our icon
	plain, dotted []pixmap
	unread        int
	menuRev       uint32 = 1
	quit          func()
)

// ShowRequests delivers a value when the tray icon, its menu or a second
// launch asks for the window.
func ShowRequests() <-chan struct{} { return show }

func askShow() {
	select {
	case show <- struct{}{}:
	default:
	}
}

type appObject struct{}

func (appObject) Show() *dbus.Error { askShow(); return nil }

// SingleInstance returns false if another copy is already running, after asking
// it to show its window when bringForward is set.
func SingleInstance(bringForward bool) bool {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		log.Printf("no session bus, so no tray and no single-instance check: %v", err)
		return true
	}
	conn.Export(appObject{}, appPath, busName)
	r, err := conn.RequestName(busName, dbus.NameFlagDoNotQueue)
	if err == nil && r != dbus.RequestNameReplyPrimaryOwner {
		if bringForward {
			conn.Object(busName, appPath).Call(busName+".Show", 0)
		}
		conn.Close()
		return false
	}
	bus = conn
	return true
}

// EnableTray puts wa-lite in the system tray. onQuit does the clean shutdown.
func EnableTray(src IconSource, tip string, onQuit func()) {
	quit = onQuit
	if bus == nil {
		return
	}
	b, _ := src(32)
	if img, err := png.Decode(bytes.NewReader(b)); err == nil {
		plain = toPixmap(img)
	}
	if img := dotImage(src); img != nil {
		dotted = toPixmap(img)
	}
	ro := func(v any) *prop.Prop { return &prop.Prop{Value: v, Emit: prop.EmitFalse} }
	props, err := prop.Export(bus, itemPath, prop.Map{itemIface: {
		"Category":   ro("Communications"),
		"Id":         ro("wa-lite"),
		"Title":      ro(tip),
		"Status":     ro("Active"),
		"IconName":   ro(""),
		"IconPixmap": ro(plain),
		"ToolTip":    ro(toolTip{Pix: []pixmap{}, Title: tip}),
		"ItemIsMenu": ro(false),
		"Menu":       ro(menuPath),
	}})
	if err != nil {
		log.Printf("tray: %v", err)
		return
	}
	prop.Export(bus, menuPath, prop.Map{menuIface: {
		"Version":       ro(uint32(3)),
		"Status":        ro("normal"),
		"TextDirection": ro("ltr"),
		"IconThemePath": ro([]string{}),
	}})
	bus.Export(trayItem{}, itemPath, itemIface)
	bus.Export(trayMenu{}, menuPath, menuIface)
	trayMu.Lock()
	trayProps = props
	trayMu.Unlock()

	// The desktop's tray may start after us, or restart and forget our icon.
	sigs := make(chan *dbus.Signal, 8)
	bus.Signal(sigs)
	bus.AddMatchSignal(dbus.WithMatchInterface("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, watcherName))
	register()
	go func() {
		for s := range sigs {
			if s.Name == "org.freedesktop.DBus.NameOwnerChanged" && len(s.Body) == 3 && s.Body[0] == watcherName {
				register()
			}
		}
	}()
}

func register() {
	err := bus.Object(watcherName, "/StatusNotifierWatcher").
		Call(watcherName+".RegisterStatusNotifierItem", dbus.FlagNoAutoStart, bus.Names()[0]).Err
	if err != nil {
		log.Printf("tray: %v", err)
	}
	trayMu.Lock()
	trayOn = err == nil
	trayMu.Unlock()
	applyBadge()
}

// TrayReady reports whether the tray icon is there to bring a closed window back.
func TrayReady() bool {
	trayMu.Lock()
	defer trayMu.Unlock()
	return trayOn
}

// SetBadge shows n on the taskbar button and a red dot on the tray icon;
// n <= 0 clears both. Safe to call from any goroutine.
func SetBadge(n int) {
	trayMu.Lock()
	same := unread == n
	unread = n
	trayMu.Unlock()
	if !same {
		applyBadge()
	}
}

func applyBadge() {
	trayMu.Lock()
	defer trayMu.Unlock()
	if trayProps == nil {
		return
	}
	icon := plain
	if unread > 0 && dotted != nil {
		icon = dotted
	}
	trayProps.SetMust(itemIface, "IconPixmap", icon)
	bus.Emit(itemPath, itemIface+".NewIcon")
	// Needs wa-lite.desktop to be installed: that is how the taskbar finds the button.
	bus.Emit(appPath, "com.canonical.Unity.LauncherEntry.Update", "application://wa-lite.desktop", map[string]dbus.Variant{
		"count":         dbus.MakeVariant(int64(unread)),
		"count-visible": dbus.MakeVariant(unread > 0),
	})
}

func toPixmap(img image.Image) []pixmap {
	b := img.Bounds()
	p := pixmap{W: int32(b.Dx()), H: int32(b.Dy())}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, a := img.At(x, y).RGBA()
			p.Data = append(p.Data, byte(a>>8), byte(r>>8), byte(g>>8), byte(bl>>8))
		}
	}
	return []pixmap{p}
}

// Quit runs the clean shutdown given to EnableTray.
func Quit() {
	if quit != nil {
		quit()
	}
}

// trayItem answers clicks on the icon.
type trayItem struct{}

func (trayItem) Activate(x, y int32) *dbus.Error            { askShow(); return nil }
func (trayItem) SecondaryActivate(x, y int32) *dbus.Error   { askShow(); return nil }
func (trayItem) ContextMenu(x, y int32) *dbus.Error         { return nil }
func (trayItem) Scroll(delta int32, dir string) *dbus.Error { return nil }

// trayMenu is the icon's menu, drawn by the desktop (com.canonical.dbusmenu).
type trayMenu struct{}

type menuProps = map[string]dbus.Variant

type menuNode struct {
	ID    int32
	Props menuProps
	Kids  []dbus.Variant
}

type menuItem struct {
	ID    int32
	Props menuProps
}

type menuEvent struct {
	ID   int32
	Kind string
	Data dbus.Variant
	Time uint32
}

const (
	menuOpen = iota + 1
	menuAuto
	menuSep
	menuQuit
)

func menuItems() []menuItem {
	v := func(x any) dbus.Variant { return dbus.MakeVariant(x) }
	auto := int32(0)
	if AutostartEnabled() {
		auto = 1
	}
	return []menuItem{
		{menuOpen, menuProps{"label": v("Aç")}},
		{menuAuto, menuProps{"label": v("Oturum açılınca başlat"), "toggle-type": v("checkmark"), "toggle-state": v(auto)}},
		{menuSep, menuProps{"type": v("separator")}},
		{menuQuit, menuProps{"label": v("Çık")}},
	}
}

func (trayMenu) GetLayout(parent, depth int32, names []string) (uint32, menuNode, *dbus.Error) {
	root := menuNode{ID: parent, Props: menuProps{}, Kids: []dbus.Variant{}}
	for _, it := range menuItems() {
		n := menuNode{it.ID, it.Props, []dbus.Variant{}}
		if parent == it.ID {
			root = n
			break
		}
		if parent == 0 && depth != 0 {
			root.Kids = append(root.Kids, dbus.MakeVariant(n))
		}
	}
	if parent == 0 {
		root.Props["children-display"] = dbus.MakeVariant("submenu")
	}
	trayMu.Lock()
	defer trayMu.Unlock()
	return menuRev, root, nil
}

func (trayMenu) GetGroupProperties(ids []int32, names []string) ([]menuItem, *dbus.Error) {
	out := []menuItem{}
	for _, it := range menuItems() {
		match := len(ids) == 0
		for _, id := range ids {
			match = match || id == it.ID
		}
		if match {
			out = append(out, it)
		}
	}
	return out, nil
}

func (trayMenu) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	for _, it := range menuItems() {
		if v, ok := it.Props[name]; ok && it.ID == id {
			return v, nil
		}
	}
	return dbus.Variant{}, dbus.MakeFailedError(dbus.ErrMsgInvalidArg)
}

func (trayMenu) Event(id int32, kind string, data dbus.Variant, time uint32) *dbus.Error {
	if kind != "clicked" {
		return nil
	}
	switch id {
	case menuOpen:
		askShow()
	case menuAuto:
		SetAutostart(!AutostartEnabled())
		trayMu.Lock()
		menuRev++
		rev := menuRev
		trayMu.Unlock()
		bus.Emit(menuPath, menuIface+".LayoutUpdated", rev, int32(0))
	case menuQuit:
		go Quit() // after the reply
	}
	return nil
}

func (m trayMenu) EventGroup(evs []menuEvent) ([]int32, *dbus.Error) {
	for _, e := range evs {
		m.Event(e.ID, e.Kind, e.Data, e.Time)
	}
	return []int32{}, nil
}

func (trayMenu) AboutToShow(id int32) (bool, *dbus.Error) { return false, nil }

func (trayMenu) AboutToShowGroup(ids []int32) ([]int32, []int32, *dbus.Error) {
	return []int32{}, []int32{}, nil
}
