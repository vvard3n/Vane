//go:build !nogui && !darwin

package gui

import (
	"runtime"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func mainMacWindow() application.MacWindow { return application.MacWindow{} }

func plainTitlebar(*application.WebviewWindow) {}

func dockPolicy(bool) application.ActivationPolicy { return application.ActivationPolicyRegular }

func setDock(bool, bool) {}

func dockOnFullscreen() {}

func setPageZoom(w *application.WebviewWindow, z float64) {
	if w != nil {
		w.SetZoom(z)
	}
}

func glidePanel(*application.WebviewWindow, int, int) bool { return false }

func windowOpen(w *application.WebviewWindow) bool {
	return w != nil && w.IsVisible()
}

func watchHide() {}

func windowUp(w *application.WebviewWindow) bool {
	return w != nil && (w.IsVisible() || w.IsMinimised())
}

func activateApp() {}

func lowerPanelLevel(*application.WebviewWindow) {}

func setMacTrayStatus(string, string, bool, string, string) bool { return false }

func appIconFor() []byte { return fallbackAppIconPNG() }

func isSystemShutdownQuit() bool { return false }

func promptQuitConfirm(app *application.App, mainWin *application.WebviewWindow, lang string, onResult func(confirmed bool)) {
	if app == nil {
		onResult(true)
		return
	}
	var attachWin *application.WebviewWindow
	if mainWin != nil && windowOpen(mainWin) {
		attachWin = mainWin
	}
	title, msg, quitLbl, cancelLbl := "退出 Vane?", "活动的连接将会被强制打断。", "退出", "取消"
	if lang == "en" {
		title, msg, quitLbl, cancelLbl = "Quit Vane?", "Active connections will be interrupted.", "Quit", "Cancel"
	}
	go func() {
		var once sync.Once
		finish := func(ok bool) {
			once.Do(func() { onResult(ok) })
		}
		d := app.Dialog.Question().
			SetTitle(title).
			SetMessage(msg).
			SetIcon(appIconFor())
		if attachWin != nil {
			d.AttachToWindow(attachWin)
		}
		if runtime.GOOS == "windows" {
			d.AddButton("Yes").SetAsDefault().OnClick(func() { finish(true) })
			d.AddButton("No").SetAsCancel().OnClick(func() { finish(false) })
			d.Show()
			finish(false)
			return
		}
		d.AddButton(cancelLbl).SetAsCancel().OnClick(func() { finish(false) })
		d.AddButton(quitLbl).SetAsDefault().OnClick(func() { finish(true) })
		d.Show()
		application.InvokeAsync(func() {
			time.AfterFunc(150*time.Millisecond, func() { finish(false) })
		})
	}()
}
