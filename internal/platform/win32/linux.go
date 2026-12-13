//go:build linux

// Linux side of the package; the name is kept so the callers and upstream
// merges stay the same.

package win32

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/godbus/dbus/v5"

	"wa-lite/internal/imaging"
)

// HideConsole does nothing: Linux opens no console for child processes.
func HideConsole(*exec.Cmd) {}

// VsyncEnv is Mesa's vsync switch; wa-lite sets it for itself only.
const VsyncEnv = "vblank_mode"

// ShellOpen opens a file or URL with the desktop's default app.
func ShellOpen(path string) {
	cmd := exec.Command("xdg-open", path)
	cmd.Env = slices.DeleteFunc(os.Environ(), func(e string) bool { return strings.HasPrefix(e, VsyncEnv+"=") })
	if err := cmd.Run(); err != nil {
		log.Printf("xdg-open: %v", err)
	}
}

func DownloadsDir() string {
	out, err := exec.Command("xdg-user-dir", "DOWNLOAD").Output()
	if p := strings.TrimSpace(string(out)); err == nil && p != "" {
		return p
	}
	home, _ := os.UserHomeDir()
	p := filepath.Join(home, "Downloads")
	os.MkdirAll(p, 0o755)
	return p
}

// PlayPCM plays 16-bit samples on the default device and returns when they
// are over or stop closes.
func PlayPCM(pcm []int16, rate, channels int, stop <-chan struct{}) {
	if len(pcm) == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	r, c := strconv.Itoa(rate), strconv.Itoa(channels)
	cmd := exec.CommandContext(ctx, "paplay", "--raw", "--format=s16le", "--rate="+r, "--channels="+c)
	if cmd.Err != nil {
		cmd = exec.CommandContext(ctx, "aplay", "-q", "-t", "raw", "-f", "S16_LE", "-r", r, "-c", c)
	}
	var buf bytes.Buffer
	binary.Write(&buf, binary.LittleEndian, pcm)
	cmd.Stdin = &buf
	if err := cmd.Run(); err != nil && ctx.Err() == nil {
		log.Printf("play sound: %v", err)
	}
}

// ---------- file dialog ----------

// PickFiles shows the desktop's "Open" dialog (multi-select) through
// xdg-desktop-portal. Blocks until closed.
func PickFiles(uintptr) []string {
	files, err := pickFiles()
	if err != nil {
		log.Printf("file dialog: %v", err)
	}
	return files
}

func pickFiles() ([]string, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	// Listen before asking, so the answer cannot be missed.
	if err := conn.AddMatchSignal(dbus.WithMatchInterface("org.freedesktop.portal.Request"), dbus.WithMatchMember("Response")); err != nil {
		return nil, err
	}
	sigs := make(chan *dbus.Signal, 8)
	conn.Signal(sigs)

	type pattern struct {
		Kind uint32 // 0: glob
		Glob string
	}
	type filter struct {
		Name     string
		Patterns []pattern
	}
	media := filter{Name: "Fotoğraf ve video"}
	for _, e := range []string{"jpg", "jpeg", "png", "webp", "mp4", "m4v", "3gp"} {
		media.Patterns = append(media.Patterns, pattern{0, "*." + e}, pattern{0, "*." + strings.ToUpper(e)})
	}
	var req dbus.ObjectPath
	err = conn.Object("org.freedesktop.portal.Desktop", "/org/freedesktop/portal/desktop").
		Call("org.freedesktop.portal.FileChooser.OpenFile", 0, "", "Gönderilecek dosyaları seç", map[string]dbus.Variant{
			"multiple": dbus.MakeVariant(true),
			"filters":  dbus.MakeVariant([]filter{media, {"Tüm dosyalar", []pattern{{0, "*"}}}}),
		}).Store(&req)
	if err != nil {
		return nil, err
	}
	for s := range sigs {
		if s.Path != req || len(s.Body) != 2 {
			continue
		}
		res, _ := s.Body[1].(map[string]dbus.Variant)
		uris, _ := res["uris"].Value().([]string)
		return filePaths(uris), nil // empty when cancelled
	}
	return nil, errors.New("session bus closed")
}

// filePaths keeps the local files of a URI list.
func filePaths(uris []string) []string {
	var out []string
	for _, s := range uris {
		if u, err := url.Parse(strings.TrimSpace(s)); err == nil && u.Scheme == "file" && u.Path != "" {
			out = append(out, u.Path)
		}
	}
	return out
}

// ---------- clipboard ----------

// ClipboardReady reports whether ReadClipboard can work here. Gio only does
// text on Linux; files and images need wl-clipboard.
// shortcut: Wayland only, add xclip if X11 sessions matter.
func ClipboardReady() bool {
	_, err := exec.LookPath("wl-paste")
	return err == nil && os.Getenv("WAYLAND_DISPLAY") != ""
}

func ReadClipboard(uintptr) Clip {
	paste := func(args ...string) []byte {
		out, err := exec.Command("wl-paste", args...).Output()
		if err != nil {
			return nil // empty clipboard, or the type is gone
		}
		return out
	}
	types := string(paste("--list-types"))
	if strings.Contains(types, "text/uri-list") {
		if f := filePaths(strings.Split(string(paste("--type", "text/uri-list")), "\n")); len(f) > 0 {
			return Clip{Files: f}
		}
	}
	if strings.Contains(types, "image/png") {
		if b := paste("--type", "image/png"); len(b) > 8 {
			return Clip{PNG: b}
		}
	}
	return Clip{Text: string(paste("--no-newline", "--type", "text"))}
}

// WriteClipboardImage puts img on the clipboard as PNG.
func WriteClipboardImage(_ uintptr, img image.Image) bool {
	cmd := exec.Command("wl-copy", "--type", "image/png")
	cmd.Stdin = bytes.NewReader(imaging.EncodePNG(img))
	if err := cmd.Run(); err != nil {
		log.Printf("wl-copy: %v", err)
		return false
	}
	return true
}

// ---------- autostart ----------

func autostartFile() string {
	dir, _ := os.UserConfigDir()
	return filepath.Join(dir, "autostart", "wa-lite.desktop")
}

// chosenFile exists once the user's choice does, so we never override it.
func chosenFile() string {
	dir, _ := os.UserConfigDir()
	return filepath.Join(dir, "wa-lite", "autostart-chosen")
}

// InitAutostart turns autostart on the first time wa-lite runs, and keeps an
// enabled entry pointing at the current executable.
func InitAutostart() {
	if _, err := os.Stat(chosenFile()); err != nil || AutostartEnabled() {
		SetAutostart(true)
	}
}

// AutostartEnabled reports whether wa-lite starts at sign-in.
func AutostartEnabled() bool {
	_, err := os.Stat(autostartFile())
	return err == nil
}

// SetAutostart adds or removes wa-lite from the programs started at sign-in.
func SetAutostart(on bool) {
	var err error
	if on {
		var exe string
		exe, err = os.Executable()
		if err != nil || strings.Contains(exe, "go-build") { // `go run` binaries live in a temp dir
			return
		}
		os.MkdirAll(filepath.Dir(autostartFile()), 0o755)
		err = os.WriteFile(autostartFile(), []byte("[Desktop Entry]\nType=Application\nName=wa-lite\nIcon=wa-lite\nExec="+
			execQuote(exe)+" "+TrayFlag+"\n"), 0o644)
	} else if err = os.Remove(autostartFile()); errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err == nil {
		err = os.WriteFile(chosenFile(), nil, 0o600)
	}
	if err != nil {
		log.Printf("autostart: %v", err)
	}
}

// execQuote quotes a path for a desktop file's Exec key, whose escapes are
// read twice: once as a string value, once as an argument.
func execQuote(s string) string {
	s = strings.NewReplacer(`\`, `\\\\`, `"`, `\\"`, "`", "\\\\`", `$`, `\\$`, `%`, `%%`).Replace(s)
	return `"` + s + `"`
}
