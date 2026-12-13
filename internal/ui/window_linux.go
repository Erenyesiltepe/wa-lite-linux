package ui

import (
	"os"
	"sync/atomic"
	"time"

	"gioui.org/app"
	"gioui.org/io/system"

	"wa-lite/assets"
	core "wa-lite/internal/app"
	"wa-lite/internal/platform/win32"
)

// shell ties the window to the desktop. Wayland can neither hide a window nor
// bring one forward, so closing destroys it and the tray opens a new one; a
// window that is open but buried is closed and opened again.
type shell struct {
	a     *core.App
	open  atomic.Bool
	raise atomic.Bool   // asked to come forward
	wake  chan struct{} // asked to open again
	again bool          // closing only to open again; window loop only
}

func newShell(w *app.Window, a *core.App, hidden bool) *shell {
	// Gio 0.10.3 turns vsync off before a GL context is current, which does
	// nothing; Mesa then blocks the window loop while minimized or locked.
	os.Setenv(win32.VsyncEnv, "0")
	s := &shell{a: a, wake: make(chan struct{}, 1)}
	win32.EnableTray(assets.Icon, "wa-lite", func() {
		a.Shutdown()
		os.Exit(0)
	})
	s.open.Store(!hidden)
	go func() {
		for range win32.ShowRequests() {
			switch {
			case !s.open.Load():
				s.signal()
			case !a.Focused():
				s.raise.Store(true)
				w.Invalidate() // wakes the loop, which runs tick
			}
		}
	}()
	if hidden {
		a.SetFocused(false)
		s.wait()
	}
	return s
}

func (s *shell) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *shell) wait() {
	<-s.wake
	s.open.Store(true)
}

func (s *shell) view(app.ViewEvent) {}

// tick runs after every window event. Closing has to happen on this goroutine:
// Gio's Wayland backend does not synchronise Perform.
func (s *shell) tick(w *app.Window) {
	if s.raise.Swap(false) {
		s.again = true
		w.Perform(system.ActionClose)
	}
}

// reopen runs after the window closed. It returns true when there should be a
// window again, or false to quit because no tray icon could bring one back.
func (s *shell) reopen() bool {
	s.a.SetFocused(false)
	if s.again {
		s.again = false
		return true
	}
	if !win32.TrayReady() {
		return false
	}
	s.open.Store(false)
	time.AfterFunc(10*time.Second, win32.TrimMemory)
	s.wait()
	return true
}
