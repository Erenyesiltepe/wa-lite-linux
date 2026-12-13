//go:build windows

package win32

import (
	"log"
	"os"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const (
	runKey     = `Software\Microsoft\Windows\CurrentVersion\Run`
	runValue   = "wa-lite"
	prefsKey   = `Software\wa-lite`
	chosenName = "AutostartChosen" // set once the user's choice exists, so we never override it
)

// InitAutostart turns autostart on the first time wa-lite runs, and keeps an
// enabled entry pointing at the current executable (a new release may live elsewhere).
func InitAutostart() {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, prefsKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	if _, _, err := k.GetIntegerValue(chosenName); err != nil {
		SetAutostart(true)
		return
	}
	if AutostartEnabled() {
		SetAutostart(true)
	}
}

// AutostartEnabled reports whether wa-lite starts with Windows.
func AutostartEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	_, _, err = k.GetStringValue(runValue)
	return err == nil
}

// SetAutostart adds or removes wa-lite from the programs started at sign-in.
func SetAutostart(on bool) {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		log.Printf("autostart: %v", err)
		return
	}
	defer k.Close()
	if !on {
		k.DeleteValue(runValue)
		rememberChoice()
		return
	}
	exe, err := os.Executable()
	if err != nil || strings.Contains(exe, "go-build") { // `go run` binaries live in a temp dir
		return
	}
	if err := k.SetStringValue(runValue, `"`+exe+`" `+TrayFlag); err != nil {
		log.Printf("autostart: %v", err)
		return
	}
	rememberChoice()
}

func rememberChoice() {
	if p, _, err := registry.CreateKey(registry.CURRENT_USER, prefsKey, registry.SET_VALUE); err == nil {
		p.SetDWordValue(chosenName, 1)
		p.Close()
	}
}

// HideToTray hides the window as its close button would. Call only after EnableTray.
func HideToTray(hwnd uintptr) {
	procPostMessageW.Call(hwnd, wmClose, 0, 0)
}
