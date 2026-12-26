//go:build !nogui

package gui

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"vane/internal/applog"
	"vane/internal/autostart"
	"vane/internal/config"
	"vane/internal/sysinfo"
	"vane/internal/tunnel"
	"vane/internal/update"
)

const (
	mainMinW     = 920
	mainMinH     = 620
	mainDefaultW = 1060
	mainDefaultH = 690
)

type desktopHost struct {
	app   *application.App
	mgr   *tunnel.Manager
	main  *application.WebviewWindow
	panel *application.WebviewWindow
	tray  *application.SystemTray

	onTop           atomic.Bool
	closingFS       atomic.Bool
	skipQuitConfirm atomic.Bool
	confirmingQuit  atomic.Bool
	restartOnExit   atomic.Bool
	textSize        atomic.Int64
	panelH          atomic.Int64
	ready           chan struct{}
	readyOnce       sync.Once

	winMu       sync.Mutex
	gone        atomic.Pointer[application.WebviewWindow]
	loading     map[*application.WebviewWindow]bool
	mainMake    pendingMain
	makingPanel bool
	mainOpens   int

	menuOpen   *application.MenuItem
	menuToggle *application.MenuItem
	menuQuit   *application.MenuItem
	stopWatch  chan struct{}

	trayMu        sync.Mutex
	lastTrayKey   string
	lastMenuState string
	lastMenuLang  string
	lastBadge     string
	lastSampleAt  time.Time
	lastBytesUp   uint64
	lastBytesDown uint64
	lastUpRate    float64
	lastDownRate  float64
}

func (h *desktopHost) Mode() string { return "desktop" }

func (h *desktopHost) AlwaysOnTop() bool { return h.onTop.Load() }

func (h *desktopHost) SetAlwaysOnTop(on bool) bool {
	h.onTop.Store(on)
	application.InvokeSync(func() {
		if h.main != nil {
			h.main.SetAlwaysOnTop(on)
		}
	})
	return on
}

func (h *desktopHost) ShowMain(view string) {
	application.InvokeSync(func() {
		h.openMain(view)
	})
}

func (h *desktopHost) HidePanel() {
	application.InvokeSync(func() {
		hideWebview(h.panel)
	})
}

func (h *desktopHost) FitPanel(height int) {
	application.InvokeSync(func() {
		if h.panel == nil {
			return
		}
		workAreaH := 0
		if s, err := h.panel.GetScreen(); err == nil && s != nil && s.WorkArea.Height > 0 {
			workAreaH = s.WorkArea.Height
		}
		w, scaledH := clampPanelSize(height, workAreaH, int(h.textSize.Load()))
		if int(h.panelH.Swap(int64(scaledH))) == scaledH {
			return
		}
		if windowOpen(h.panel) && glidePanel(h.panel, w, scaledH) {
			return
		}
		h.panel.SetSize(w, scaledH)
	})
}

func (h *desktopHost) Copy(text string) bool {
	if h.app == nil {
		return false
	}
	return h.app.Clipboard.SetText(text)
}

func (h *desktopHost) Paste() (string, bool) {
	if h.app == nil {
		return "", false
	}
	return h.app.Clipboard.Text()
}

func (h *desktopHost) PickCertFile() (string, error) {
	if h.app == nil {
		return "", nil
	}
	title := "选择 CA 根证书（PEM / CRT）"
	if effectiveLang(h.mgr.Config().Lang) == config.LangEN {
		title = "Select CA Root Certificate (PEM / CRT)"
	}
	d := h.app.Dialog.OpenFile().
		SetTitle(title).
		CanChooseFiles(true).
		CanChooseDirectories(false).
		AddFilter("Certificate Files", "*.pem;*.crt;*.cer")
	if w := application.InvokeSyncWithResult(func() *application.WebviewWindow { return h.main }); w != nil {
		d.AttachToWindow(w)
	}
	return d.PromptForSingleSelection()
}

func (h *desktopHost) SyncPrefs(cfg config.Config) {
	h.applyTextSize(cfg.TextSize)
	var mainOpen, mainFull bool
	application.InvokeSync(func() {
		mainOpen = windowOpen(h.main)
		mainFull = h.main != nil && h.main.IsFullscreen()
	})
	setDock(shouldShowInDock(cfg, mainOpen, mainFull), mainOpen)
	// Broadcast config update so both main window and tray panel stay in sync immediately.
	application.InvokeSync(func() {
		if h.main != nil {
			h.main.ExecJS("window.ikev2SyncConfig?.()")
		}
		if h.panel != nil {
			h.panel.ExecJS("window.ikev2SyncConfig?.()")
		}
	})
	go h.updateTrayVisual()
}

func (h *desktopHost) applyTextSize(percent int) {
	if percent < 90 || percent > 150 {
		percent = 100
	}
	if int(h.textSize.Swap(int64(percent))) == percent {
		return
	}
	z := float64(percent) / 100.0
	application.InvokeSync(func() {
		if h.main != nil {
			setPageZoom(h.main, z)
		}
		if h.panel != nil {
			setPageZoom(h.panel, z)
		} else {
			h.panelH.Store(0)
		}
	})
}

func (h *desktopHost) WindowAction(action string) {
	application.InvokeSync(func() {
		if h.main == nil {
			return
		}
		switch action {
		case "min":
			h.main.Minimise()
		case "max":
			h.main.ToggleMaximise()
		case "close":
			h.hideMain()
		}
	})
}

func (h *desktopHost) Quit() {
	if h.app != nil {
		h.app.Quit()
	}
}

func (h *desktopHost) QuitImmediate() {
	h.skipQuitConfirm.Store(true)
	if h.app != nil {
		h.app.Quit()
	}
}

func (h *desktopHost) Restart() {
	h.restartOnExit.Store(true)
	h.QuitImmediate()
}

func (h *desktopHost) OpenConfigDir() error {
	dir := filepath.Dir(h.mgr.ConfigPath())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return sysinfo.OpenPath(dir)
}

func (h *desktopHost) OpenLogDir() error {
	p := applog.Current()
	if p == "" {
		var err error
		p, err = applog.Path()
		if err != nil {
			return err
		}
	}
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return sysinfo.OpenPath(dir)
}

func (h *desktopHost) OpenURL(target string) error {
	u, err := resolveAllowedURL(target)
	if err != nil {
		return err
	}
	return sysinfo.OpenURL(u)
}

func relaunchSelf() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	if runtime.GOOS == "darwin" {
		macOSDir := filepath.Dir(exe)
		contentsDir := filepath.Dir(macOSDir)
		bundleDir := filepath.Dir(contentsDir)
		if filepath.Base(macOSDir) == "MacOS" && filepath.Base(contentsDir) == "Contents" && filepath.Ext(bundleDir) == ".app" {
			_ = exec.Command("/usr/bin/open", "-n", bundleDir).Start()
			return
		}
	}
	if runtime.GOOS == "linux" {
		if appImage := os.Getenv("APPIMAGE"); appImage != "" {
			if fi, err := os.Stat(appImage); err == nil && !fi.IsDir() {
				exe = appImage
			}
		}
	}
	cmd := exec.Command(exe)
	detachCommand(cmd)
	_ = cmd.Start()
}

func (h *desktopHost) hideMain() {
	application.InvokeSync(func() {
		if h.main != nil {
			hideWebview(h.main)
		}
	})
	cfg := h.mgr.Config()
	setDock(shouldShowInDock(cfg, false, false), false)
}

func (h *desktopHost) togglePanel() {
	application.InvokeSync(h.togglePanelNow)
}

func (h *desktopHost) updateTrayVisual() {
	if h.mgr == nil {
		return
	}
	st := h.mgr.Status()
	cfg := h.mgr.Config()
	now := time.Now()
	up := st.Proxy.BytesUp
	down := st.Proxy.BytesDown

	h.trayMu.Lock()
	var upRate, downRate float64
	if !h.lastSampleAt.IsZero() {
		dt := now.Sub(h.lastSampleAt).Seconds()
		if dt >= 0.25 {
			if up >= h.lastBytesUp {
				upRate = float64(up-h.lastBytesUp) / dt
			}
			if down >= h.lastBytesDown {
				downRate = float64(down-h.lastBytesDown) / dt
			}
			h.lastUpRate = upRate
			h.lastDownRate = downRate
			h.lastSampleAt = now
			h.lastBytesUp = up
			h.lastBytesDown = down
		} else {
			upRate = h.lastUpRate
			downRate = h.lastDownRate
		}
	} else {
		h.lastSampleAt = now
		h.lastBytesUp = up
		h.lastBytesDown = down
	}
	if st.State != tunnel.StateConnected {
		upRate = 0
		downRate = 0
	}

	lang := effectiveLang(cfg.Lang)
	badge := routingModeBadge(cfg.RoutingMode)
	showRate := shouldShowTrayRate(cfg.TrayRateMode, st.State)
	upStr := formatTrayRate(upRate)
	downStr := formatTrayRate(downRate)
	trayKey := fmt.Sprintf("%s|%s|%s|%t|%s|%s", lang, st.State, badge, showRate, upStr, downStr)
	if !showRate {
		trayKey = fmt.Sprintf("%s|%s|%s|false", lang, st.State, badge)
	}
	if trayKey == h.lastTrayKey {
		h.trayMu.Unlock()
		return
	}
	prevMenuState := h.lastMenuState
	prevMenuLang := h.lastMenuLang
	prevBadge := h.lastBadge
	h.lastTrayKey = trayKey
	h.lastMenuState = st.State
	h.lastMenuLang = lang
	h.lastBadge = badge
	h.trayMu.Unlock()

	tooltip := fmt.Sprintf("Vane · %s", routingModeLabel(cfg.RoutingMode, lang))
	if st.State == tunnel.StateConnected {
		tooltip = fmt.Sprintf("%s · ↑ %s / ↓ %s", tooltip, upStr, downStr)
	}

	macApplied := false
	application.InvokeSync(func() {
		if h.tray == nil {
			return
		}
		if runtime.GOOS == "darwin" {
			macApplied = setMacTrayStatus(st.State, badge, showRate, upStr, downStr)
			if !macApplied {
				h.tray.SetTemplateIcon(trayIconPNG(st.State, badge, true))
			}
		} else if st.State != prevMenuState || badge != prevBadge {
			h.tray.SetIcon(trayIconPNG(st.State, badge, false))
		}
		h.tray.SetTooltip(tooltip)
		if h.menuOpen != nil && lang != prevMenuLang {
			if lang == config.LangEN {
				h.menuOpen.SetLabel("Open Console & Dashboard")
			} else {
				h.menuOpen.SetLabel("打开控制台与仪表盘")
			}
		}
		if h.menuQuit != nil && lang != prevMenuLang {
			if lang == config.LangEN {
				h.menuQuit.SetLabel("Quit Vane")
			} else {
				h.menuQuit.SetLabel("退出 Vane")
			}
		}
		if h.menuToggle != nil && (st.State != prevMenuState || lang != prevMenuLang) {
			active := st.State == tunnel.StateConnected || st.State == tunnel.StateConnecting
			if lang == config.LangEN {
				if active {
					h.menuToggle.SetLabel("Disconnect VPN Tunnel")
				} else {
					h.menuToggle.SetLabel("Connect VPN Tunnel")
				}
			} else if active {
				h.menuToggle.SetLabel("断开 VPN 隧道")
			} else {
				h.menuToggle.SetLabel("连接 VPN 隧道")
			}
		}
	})
	if runtime.GOOS == "darwin" && !macApplied {
		h.trayMu.Lock()
		if h.lastTrayKey == trayKey {
			h.lastTrayKey = ""
		}
		h.trayMu.Unlock()
	}
}

func shouldShowInDock(cfg config.Config, mainOpen, fullscreen bool) bool {
	return shouldShowInDockFor(runtime.GOOS, cfg.ShowInDock, mainOpen, fullscreen)
}

func hideWebview(w *application.WebviewWindow) {
	if w == nil {
		return
	}
	w.ExecJS("window.ikev2WindowVisibility?.(false)")
	w.Hide()
}

func showWebview(w *application.WebviewWindow) {
	if w == nil {
		return
	}
	w.Show()
	w.ExecJS("window.ikev2WindowVisibility?.(true)")
}

// RunDesktop launches the Wails v3 cross-platform desktop shell (menu bar / system tray,
// translucent quick panel, and full main window) backed in-process by mgr.
func RunDesktop(mgr *tunnel.Manager, version string, showMain bool) error {
	update.CleanupOld()
	cfg := mgr.Config()
	h := &desktopHost{
		mgr:       mgr,
		ready:     make(chan struct{}),
		stopWatch: make(chan struct{}),
	}
	h.textSize.Store(int64(cfg.TextSize))
	if h.textSize.Load() == 0 {
		h.textSize.Store(100)
	}

	updater := newAppUpdaterWith(
		version,
		mgr.Config,
		func() (int64, time.Time) {
			st := mgr.Status()
			return st.Proxy.ActiveConns, time.Time{}
		},
		func() bool {
			return true
		},
	)
	updater.SetConfigDir(filepath.Dir(mgr.ConfigPath()))
	defer updater.Stop()
	handler := NewHandlerWithUpdater(mgr, h, version, updater)
	initDock := shouldShowInDock(cfg, showMain, false)

	h.app = application.New(application.Options{
		Name:        "Vane",
		Description: "纯用户态跨平台 IKEv2 VPN 本地混合代理工具",
		Icon:        appIconFor(),
		Assets: application.AssetOptions{
			Handler: handler,
		},
		Mac: application.MacOptions{
			ActivationPolicy: dockPolicy(initDock),
		},
		Windows: windowsAppOptions(),
		Linux: application.LinuxOptions{
			DisableQuitOnLastWindowClosed: true,
			ProgramName:                   "vane",
		},
		DisableDefaultSignalHandler: true,
		ShouldQuit: func() bool {
			if h.skipQuitConfirm.Load() || isSystemShutdownQuit() || !h.mgr.Config().IsConfirmQuit() {
				return true
			}
			if !h.confirmingQuit.CompareAndSwap(false, true) {
				return false
			}
			if h.panel != nil && windowOpen(h.panel) {
				hideWebview(h.panel)
			}
			promptQuitConfirm(h.app, h.main, effectiveLang(h.mgr.Config().Lang), func(confirmed bool) {
				if confirmed {
					h.skipQuitConfirm.Store(true)
					go func() {
						if h.app != nil {
							h.app.Quit()
						}
					}()
					return
				}
				h.confirmingQuit.Store(false)
			})
			return false
		},
		OnShutdown: func() {
			applog.Quitting()
			select {
			case <-h.stopWatch:
			default:
				close(h.stopWatch)
			}
			mgr.Shutdown()
			if h.restartOnExit.Load() {
				applog.Ended("restart")
				relaunchSelf()
				return
			}
			applog.Ended("quit")
		},
	})

	if runtime.GOOS == "darwin" {
		appMenu := application.DefaultApplicationMenu()
		if help := appMenu.FindByRole(application.HelpMenu); help != nil && help.GetSubmenu() != nil {
			help.GetSubmenu().Clear()
		}
		h.app.Menu.Set(appMenu)
		dockOnFullscreen()
		watchHide()
		h.app.Event.RegisterApplicationEventHook(events.Mac.ApplicationShouldHandleReopen, func(e *application.ApplicationEvent) {
			application.InvokeSync(h.reopenMain)
			e.Cancel()
		})
	}

	z := h.zoom()
	if !mainOnFirstOpen(runtime.GOOS, showMain) {
		h.main = h.makeMain(mainWindowURL(""))
	}
	if !panelOnFirstOpen(runtime.GOOS) {
		h.panel = h.makePanel()
	}

	// Native System Tray & Right-Click Menu
	trayMenu := h.app.NewMenu()
	initLang := effectiveLang(cfg.Lang)
	openLbl, toggleLbl, quitLbl := "打开控制台与仪表盘", "连接 VPN 隧道", "退出 Vane"
	if initLang == config.LangEN {
		openLbl, toggleLbl, quitLbl = "Open Console & Dashboard", "Connect VPN Tunnel", "Quit Vane"
	}
	h.menuOpen = trayMenu.Add(openLbl)
	h.menuOpen.OnClick(func(*application.Context) {
		h.ShowMain("")
	})
	trayMenu.AddSeparator()
	h.menuToggle = trayMenu.Add(toggleLbl)
	h.menuToggle.OnClick(func(*application.Context) {
		go func() {
			st := mgr.Status()
			if st.State == tunnel.StateConnected || st.State == tunnel.StateConnecting {
				mgr.Disconnect()
			} else {
				_ = mgr.Connect()
			}
		}()
	})
	trayMenu.AddSeparator()
	trayMenu.Add(fmt.Sprintf("Vane %s", version)).SetEnabled(false)
	trayMenu.AddSeparator()
	h.menuQuit = trayMenu.Add(quitLbl)
	h.menuQuit.OnClick(func(*application.Context) {
		h.QuitImmediate()
	})

	initBadge := routingModeBadge(cfg.RoutingMode)
	h.tray = h.app.SystemTray.New()
	h.tray.SetTooltip("Vane · " + routingModeLabel(cfg.RoutingMode, initLang))
	if runtime.GOOS == "darwin" {
		h.tray.SetTemplateIcon(trayIconPNG(tunnel.StateDisconnected, initBadge, true))
	} else {
		h.tray.SetIcon(trayIconPNG(tunnel.StateDisconnected, initBadge, false))
	}
	h.tray.SetMenu(trayMenu)
	if h.panel != nil {
		h.tray.AttachWindow(h.panel).WindowOffset(6)
	}
	h.tray.OnClick(func() {
		if h.mgr.Config().TrayClick == config.TrayClickWindow {
			h.ShowMain("")
			return
		}
		h.togglePanel()
	})
	h.tray.OnRightClick(func() {
		h.tray.OpenMenu()
	})

	markReady := func() { h.readyOnce.Do(func() { close(h.ready) }) }
	if runtime.GOOS == "windows" && h.main != nil {
		h.main.OnWindowEvent(events.Windows.WebViewNavigationCompleted, func(*application.WindowEvent) {
			markReady()
		})
		time.AfterFunc(windowsLoadTimeout, markReady)
		h.app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
			applog.Running()
			go h.updateTrayVisual()
			if showMain {
				go func() {
					<-h.ready
					h.ShowMain("")
				}()
			}
		})
	} else {
		h.app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
			applog.Running()
			markReady()
			if z != 1.0 && runtime.GOOS == "darwin" {
				application.InvokeSync(func() {
					if h.main != nil {
						setPageZoom(h.main, z)
					}
					if h.panel != nil {
						setPageZoom(h.panel, z)
					}
				})
			}
			go h.updateTrayVisual()
			if showMain {
				go func() {
					<-h.ready
					h.ShowMain("")
				}()
			}
		})
	}

	// Refresh existing autostart entry format without enabling it.
	go func() { _ = autostart.Refresh() }()

	// Begin periodic background GitHub Release checks (8s initial delay, every 6h).
	updater.Start()

	// Periodically release idle hidden WebViews when lightweight mode is enabled.
	go h.lighten()

	// Lightweight background watcher to keep tray icon, badge, live rate & menu label in sync.
	go func() {
		<-h.ready
		t := time.NewTicker(1 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-h.stopWatch:
				return
			case <-t.C:
				h.updateTrayVisual()
			}
		}
	}()

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	go func() {
		select {
		case <-sigCh:
			h.QuitImmediate()
		case <-h.stopWatch:
		}
	}()

	return h.app.Run()
}
