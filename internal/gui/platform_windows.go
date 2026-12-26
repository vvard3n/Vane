//go:build !nogui && windows

package gui

import (
	"os/exec"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	wmEndSession       = 0x0016
	winDetachedProcess = 0x00000008
	winNewProcessGroup = 0x00000200
)

var winSystemShutdown atomic.Bool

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

func isSystemShutdownQuit() bool { return winSystemShutdown.Load() }

func windowsAppOptions() application.WindowsOptions {
	return application.WindowsOptions{
		DisableQuitOnLastWindowClosed: true,
		WndProcInterceptor: func(_ uintptr, msg uint32, wParam, _ uintptr) (uintptr, bool) {
			if msg == wmEndSession {
				winSystemShutdown.Store(wParam != 0)
			}
			return 0, false
		},
	}
}

func detachCommand(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= winDetachedProcess | winNewProcessGroup
}

func promptQuitConfirm(app *application.App, mainWin *application.WebviewWindow, lang string, onResult func(confirmed bool)) {
	if app == nil {
		onResult(true)
		return
	}
	var attachWin *application.WebviewWindow
	if mainWin != nil && windowOpen(mainWin) {
		attachWin = mainWin
	}
	title, msg := "退出 Vane?", "活动的连接将会被强制打断。"
	if lang == "en" {
		title, msg = "Quit Vane?", "Active connections will be interrupted."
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
		// Wails v3 maps Win32 MessageBoxW(MB_YESNO) responses to literal "Yes"/"No".
		d.AddButton("Yes").SetAsDefault().OnClick(func() { finish(true) })
		d.AddButton("No").SetAsCancel().OnClick(func() { finish(false) })
		d.Show()
		finish(false)
	}()
}
