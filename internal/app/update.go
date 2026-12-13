package app

import (
	"context"
	"log"
	"os"
	"runtime"
	"time"

	"wa-lite/internal/update"
)

// How soon after start, and then how often, GitHub is asked for a new release.
const (
	updateFirst = 20 * time.Second
	updateEvery = 6 * time.Hour
)

// updateLoop checks for a newer release shortly after start and then
// periodically, downloading it in the background. Installing waits for the
// user (ApplyUpdate), so a message being typed is never cut off.
func (a *App) updateLoop() {
	if update.Version == "dev" || runtime.GOOS != "windows" { // releases carry only wa-lite.exe
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	update.Cleanup(exe)
	time.Sleep(updateFirst)
	for {
		if a.checkUpdate(exe) {
			return // downloaded; nothing more to fetch until it is installed
		}
		time.Sleep(updateEvery)
	}
}

// checkUpdate downloads a newer release if there is one; it reports whether
// one is now ready to install.
func (a *App) checkUpdate(exe string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	r, err := update.Latest(ctx)
	if err != nil {
		log.Printf("update check: %v", err)
		return false
	}
	if !update.Newer(r.Tag, update.Version) {
		return false
	}
	if err := update.Download(ctx, r, exe+".new"); err != nil {
		log.Printf("update download %s: %v", r.Tag, err)
		return false
	}
	log.Printf("update %s ready", r.Tag)
	a.set(func() { a.updateTag = r.Tag })
	return true
}

// ApplyUpdate installs the downloaded release and starts it. On success the
// caller must quit right away so the new process can take over.
func (a *App) ApplyUpdate() bool {
	a.mu.Lock()
	if a.updateTag == "" || a.updating {
		a.mu.Unlock()
		return false
	}
	a.updating = true
	a.mu.Unlock()
	a.changed()

	exe, err := os.Executable()
	if err == nil {
		if err = update.Swap(exe, exe+".new"); err == nil {
			if err = update.Restart(exe); err != nil { // put the running version back
				os.Rename(exe, exe+".new")
				os.Rename(exe+".old", exe)
			}
		}
	}
	if err != nil {
		log.Printf("update apply: %v", err)
		a.set(func() { a.updating = false })
		a.ShowToast("Güncelleme kurulamadı: " + err.Error())
		return false
	}
	return true
}
