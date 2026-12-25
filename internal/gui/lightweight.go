//go:build !nogui

package gui

import (
	"fmt"
	"log"
	"runtime"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// h.main, h.panel, h.loading, h.mainMake, h.makingPanel, and h.mainOpens are
// accessed on the main thread only (via application.InvokeSync). h.winMu guards
// releasing a window and is never held while calling w.Close().

func (h *desktopHost) zoom() float64 {
	p := h.textSize.Load()
	if p < 90 || p > 150 {
		p = 100
	}
	return float64(p) / 100.0
}

func (h *desktopHost) zoomWhenLoaded(w *application.WebviewWindow) {
	if runtime.GOOS != "windows" {
		return
	}
	w.OnWindowEvent(events.Windows.WebViewNavigationCompleted, func(*application.WindowEvent) {
		application.InvokeAsync(func() { setPageZoom(w, h.zoom()) })
	})
}

func (h *desktopHost) makeMain(url string) *application.WebviewWindow {
	w := h.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:        "main",
		Title:       "Vane",
		URL:         url,
		Width:       mainDefaultW,
		Height:      mainDefaultH,
		MinWidth:    mainMinW,
		MinHeight:   mainMinH,
		Zoom:        h.zoom(),
		Hidden:      true,
		AlwaysOnTop: h.onTop.Load(),
		Frameless:   runtime.GOOS == "windows",
		Mac:         mainMacWindow(),
	})
	h.zoomWhenLoaded(w)
	lowWhileHidden(w)

	// Closing the current main window NEVER disconnects the VPN or kills the app.
	// Any superseded window or one released by lightweight mode closes for good.
	w.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if !mainClosingHides(h.gone.Load() == w, func() bool {
			return application.InvokeSyncWithResult(func() bool { return h.main == w })
		}) {
			return
		}
		e.Cancel()
		if runtime.GOOS == "darwin" && w.IsFullscreen() {
			h.closingFS.Store(true)
			w.UnFullscreen()
			time.AfterFunc(2500*time.Millisecond, func() {
				if h.closingFS.Swap(false) {
					h.hideMain()
				}
			})
			return
		}
		h.hideMain()
	})
	if runtime.GOOS == "darwin" {
		w.OnWindowEvent(events.Mac.WindowDidExitFullScreen, func(*application.WindowEvent) {
			if h.closingFS.Swap(false) {
				h.hideMain()
				return
			}
			mainOpen := windowOpen(w)
			setDock(shouldShowInDock(h.mgr.Config(), mainOpen, false), mainOpen)
		})
	}
	return w
}

func (h *desktopHost) makePanel() *application.WebviewWindow {
	z := h.zoom()
	pw := int(float64(panelWidth) * z)
	ph := int(h.panelH.Load())
	if ph < panelMinH {
		ph = int(float64(panelDefaultH) * z)
	}
	panelOpts := application.WebviewWindowOptions{
		Name:            "panel",
		Title:           "Vane Panel",
		URL:             "/?mode=panel",
		Width:           pw,
		Height:          ph,
		Zoom:            z,
		Hidden:          true,
		Frameless:       true,
		AlwaysOnTop:     true,
		DisableResize:   true,
		HideOnEscape:    true,
		HideOnFocusLost: true,
		BackgroundType:  application.BackgroundTypeTranslucent,
		Mac: application.MacWindow{
			Backdrop:     application.MacBackdropTranslucent,
			CornerRadius: 12,
			CollectionBehavior: application.MacWindowCollectionBehaviorCanJoinAllSpaces |
				application.MacWindowCollectionBehaviorFullScreenAuxiliary,
			WindowClass:      application.MacWindowClassPanel,
			PanelPreferences: application.MacPanelPreferences{NonActivating: true},
		},
		Windows: application.WindowsWindow{
			HiddenOnTaskbar: true,
		},
	}
	if runtime.GOOS == "linux" {
		panelOpts.BackgroundType = application.BackgroundTypeSolid
	}
	if runtime.GOOS == "windows" {
		panelOpts.MinimiseButtonState = application.ButtonHidden
		panelOpts.MaximiseButtonState = application.ButtonHidden
		panelOpts.CloseButtonState = application.ButtonHidden
	}
	w := h.app.Window.NewWithOptions(panelOpts)
	h.zoomWhenLoaded(w)
	lowWhileHidden(w)
	if h.tray != nil {
		h.tray.AttachWindow(w).WindowOffset(6)
	}
	w.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if !application.InvokeSyncWithResult(func() bool { return h.panel == w }) {
			return
		}
		e.Cancel()
		hideWebview(w)
	})
	w.OnWindowEvent(events.Common.WindowLostFocus, func(*application.WindowEvent) {
		w.ExecJS("window.ikev2WindowVisibility?.(false)")
	})
	return w
}

func (h *desktopHost) madeAgain(w *application.WebviewWindow) {
	if runtime.GOOS == "darwin" {
		if z := h.zoom(); z != 1.0 {
			setPageZoom(w, z)
		}
	}
	if w.Name() == "main" {
		plainTitlebar(w)
	}
}

// whenLoaded runs fn on the main thread once w is safe to show. On Windows,
// waits for WebViewNavigationCompleted with a timeout fallback so a missed
// event cannot deadlock h.loading.
func (h *desktopHost) whenLoaded(w *application.WebviewWindow, fn func()) {
	if runtime.GOOS != "windows" {
		fn()
		return
	}
	if h.loading == nil {
		h.loading = map[*application.WebviewWindow]bool{}
	}
	h.loading[w] = true
	var once sync.Once
	var timer *time.Timer
	done := func() {
		once.Do(func() {
			if timer != nil {
				timer.Stop()
			}
			application.InvokeAsync(func() {
				delete(h.loading, w)
				fn()
			})
		})
	}
	timer = time.AfterFunc(windowsLoadTimeout, done)
	w.OnWindowEvent(events.Windows.WebViewNavigationCompleted, func(*application.WindowEvent) {
		done()
	})
}

func (h *desktopHost) lightShown(w *application.WebviewWindow) bool {
	return windowUp(w) || (w == h.main && h.closingFS.Load())
}

// lighten periodically checks hidden windows and releases their WebViews when
// lightweight mode is enabled and they have stayed closed across lightTicks checks.
func (h *desktopHost) lighten() {
	select {
	case <-h.ready:
	case <-h.stopWatch:
		return
	}
	var ticks [2]int
	ticker := time.NewTicker(lightEvery)
	defer ticker.Stop()
	for {
		select {
		case <-h.stopWatch:
			return
		case <-ticker.C:
		}
		on := h.mgr.Config().IsLightweightMode()
		var let []*application.WebviewWindow
		h.winMu.Lock()
		application.InvokeSync(func() {
			for i, wp := range []**application.WebviewWindow{&h.main, &h.panel} {
				w := *wp
				if w == nil || h.loading[w] {
					ticks[i] = 0
					continue
				}
				var release bool
				if ticks[i], release = lightStep(on, h.lightShown(w), ticks[i]); !release {
					continue
				}
				ticks[i] = 0
				dropWebView(w)
				*wp = nil
				if i == 0 {
					h.gone.Store(w)
				} else if h.tray != nil {
					h.tray.AttachWindow(nil)
				}
				let = append(let, w)
			}
		})
		h.winMu.Unlock()
		for _, w := range let {
			log.Printf("lightweight: the %s window's webview let go", w.Name())
			w.Close()
		}
	}
}

func (h *desktopHost) openMain(view string) {
	h.mainOpens++
	h.closingFS.Store(false)
	hideWebview(h.panel)
	cfg := h.mgr.Config()
	if shouldShowInDock(cfg, true, false) {
		setDock(true, true)
	}
	if h.main == nil {
		if !h.mainMake.begin(view) {
			return
		}
		defer h.mainMake.cancel()
		initialURL := mainWindowURL(view)
		w := h.makeMain(initialURL)
		nextView := h.mainMake.finish()
		h.main = w
		h.madeAgain(w)
		h.whenLoaded(w, func() {
			if h.main == w {
				h.revealMain(w)
			}
		})
		if nextView != "" && nextView != view {
			w.SetURL(mainWindowURL(nextView))
		}
		return
	}
	if view != "" {
		if h.loading[h.main] {
			h.main.SetURL(mainWindowURL(view))
		} else {
			h.main.ExecJS(fmt.Sprintf("window.ikev2Navigate?.(%q)", view))
		}
	}
	if h.loading[h.main] {
		return
	}
	h.revealMain(h.main)
}

func (h *desktopHost) revealMain(w *application.WebviewWindow) {
	if runtime.GOOS == "darwin" {
		plainTitlebar(w)
	}
	showWebview(w)
	w.Focus()
}

func (h *desktopHost) reopenMain() {
	if h.main == nil || h.loading[h.main] || !windowOpen(h.main) {
		h.openMain("")
		return
	}
	h.closingFS.Store(false)
	hideWebview(h.panel)
	activateApp()
}

func (h *desktopHost) panelWin() (*application.WebviewWindow, bool) {
	if h.panel == nil {
		if h.makingPanel {
			return nil, false
		}
		h.makingPanel = true
		defer func() { h.makingPanel = false }()
		w := h.makePanel()
		h.panel = w
		h.madeAgain(w)
		return w, true
	}
	return h.panel, false
}

func (h *desktopHost) togglePanelNow() {
	if h.makingPanel || h.loading[h.panel] {
		return
	}
	if _, again := h.panelWin(); again {
		opens := h.mainOpens
		h.whenLoaded(h.panel, func() {
			if h.mainOpens == opens && h.panel != nil {
				h.togglePanelNow()
			}
		})
		return
	}
	if h.panel == nil {
		return
	}
	if windowOpen(h.panel) {
		hideWebview(h.panel)
		return
	}
	if runtime.GOOS == "darwin" {
		_ = h.tray.PositionWindow(h.panel, 6)
		lowerPanelLevel(h.panel)
		showWebview(h.panel)
		h.panel.Focus()
		return
	}
	h.tray.ToggleWindow()
	if h.panel.IsVisible() {
		h.panel.ExecJS("window.ikev2WindowVisibility?.(true)")
	}
}
