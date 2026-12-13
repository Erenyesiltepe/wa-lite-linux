package ui

import (
	"os"

	"gioui.org/app"

	"wa-lite/assets"
	core "wa-lite/internal/app"
	"wa-lite/internal/platform/win32"
)

// shell ties the window to the desktop: icon, tray, badge, file drops.
type shell struct {
	a        *core.App
	hidden   bool
	centered bool
}

func newShell(_ *app.Window, a *core.App, hidden bool) *shell { return &shell{a: a, hidden: hidden} }

func (s *shell) view(ev app.ViewEvent) {
	e, ok := ev.(app.Win32ViewEvent)
	if !ok || e.HWND == 0 {
		return
	}
	a := s.a
	win32.StyleTitleBar(e.HWND, win32.ColorRef(HexCaption), win32.ColorRef(HexCaptionText), win32.ColorRef(HexEdge))
	win32.SetWindowIcon(e.HWND, assets.Icon)
	a.SetWindow(e.HWND)
	win32.BadgeWindow(e.HWND, assets.Icon)
	hide := s.hidden
	s.hidden = false
	go func() {
		win32.EnableFileDrop(e.HWND, a.AddAttachments)
		win32.EnableTray(e.HWND, assets.Icon, "wa-lite", func() { a.SetFocused(false) }, func() {
			a.Shutdown()
			os.Exit(0)
		})
		if hide {
			win32.HideToTray(e.HWND)
		}
	}()
	if !s.centered {
		s.centered = true
		win32.CenterWindow(e.HWND)
	}
}

// tick runs after every window event; the window procedure does all the work here.
func (s *shell) tick(*app.Window) {}

// reopen is false: closing only hides the window, so a destroyed one means quit.
func (s *shell) reopen() bool { return false }
