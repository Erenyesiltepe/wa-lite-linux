package ui

import (
	"time"

	"gioui.org/app"
	"gioui.org/op"
	"gioui.org/unit"

	core "wa-lite/internal/app"
	"wa-lite/internal/diag"
	"wa-lite/internal/platform/win32"
)

// Run opens the window and drives it until the app should quit. hidden starts
// it in the notification area (launched at sign-in).
func Run(w *app.Window, a *core.App, hidden bool) {
	sh := newShell(w, a, hidden)
	u := New(a, w.Invalidate)
	for {
		w.Option(app.Title("wa-lite"), app.Size(unit.Dp(1100), unit.Dp(720)), app.MinSize(unit.Dp(760), unit.Dp(480)))
		drive(w, a, u, sh)
		if !sh.reopen() {
			return
		}
	}
}

// drive runs one window from opening to closing.
func drive(w *app.Window, a *core.App, u *UI, sh *shell) {
	var ops op.Ops
	var trim *time.Timer
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			return
		case app.ViewEvent:
			sh.view(e)
		case app.ConfigEvent:
			a.SetFocused(e.Config.Focused)
			if e.Config.Focused {
				if trim != nil {
					trim.Stop()
					trim = nil
				}
			} else if trim == nil {
				// in the background: shed memory once things have settled
				trim = time.AfterFunc(10*time.Second, win32.TrimMemory)
			}
		case app.FrameEvent:
			diag.Frames.Add(1)
			gtx := app.NewContext(&ops, e)
			u.Layout(gtx)
			e.Frame(gtx.Ops)
		}
		sh.tick(w)
	}
}
