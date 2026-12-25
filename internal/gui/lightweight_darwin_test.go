//go:build darwin && cgo && !nogui

package gui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"vane/internal/config"
	"vane/internal/tunnel"
)

func runAppKit(t *testing.T, timeout time.Duration, env []string) ([]byte, error) {
	t.Helper()
	mgrOut, err := exec.Command("launchctl", "managername").Output()
	if err != nil || strings.TrimSpace(string(mgrOut)) != "Aqua" {
		t.Skipf("requires macOS Aqua GUI session (got %q, err=%v)", strings.TrimSpace(string(mgrOut)), err)
	}

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("%s-%d", filepath.Base(self), time.Now().UnixNano())
	bin := filepath.Join(t.TempDir(), name)
	if err := os.Link(self, bin); err != nil {
		b, rerr := os.ReadFile(self)
		if rerr != nil {
			t.Fatal(rerr)
		}
		if werr := os.WriteFile(bin, b, 0o755); werr != nil {
			t.Fatal(werr)
		}
	}

	tempHome := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin)
	cmd.Env = append(
		append(os.Environ(), env...),
		"XDG_CONFIG_HOME="+tempHome,
		"CFFIXED_USER_HOME="+tempHome,
		"HOME="+tempHome,
	)
	out, runErr := cmd.CombinedOutput()

	// WebKit may create empty scratch directories named after the executable under os.TempDir().
	if rerr := os.RemoveAll(filepath.Join(os.TempDir(), name)); rerr != nil {
		t.Errorf("failed to remove WebKit temp dir: %v", rerr)
	}
	account, uerr := user.Current()
	if uerr != nil {
		t.Errorf("failed to determine current user home: %v", uerr)
		return out, runErr
	}
	for _, dir := range []string{"WebKit", "Caches"} {
		left := filepath.Join(account.HomeDir, "Library", dir, name)
		switch _, serr := os.Lstat(left); {
		case serr == nil:
			t.Errorf("AppKit subprocess left %s in real user home", left)
		case !errors.Is(serr, fs.ErrNotExist):
			t.Errorf("failed to check %s: %v", left, serr)
		}
	}
	return out, runErr
}

// TestLightweightRuntimeDarwin exercises the real Wails v3 + WKWebView
// hide -> idle guard -> release/destroy -> recreate lifecycle on macOS.
func TestLightweightRuntimeDarwin(t *testing.T) {
	out, err := runAppKit(t, 30*time.Second, []string{"VANE_TEST_LIGHTWEIGHT=1"})
	if err != nil || !strings.Contains(string(out), "lightweight runtime: ok") {
		t.Fatalf("lightweight runtime test failed: %v\n%s", err, out)
	}
}

func init() {
	if os.Getenv("VANE_TEST_LIGHTWEIGHT") != "1" {
		return
	}
	runLightweightRuntimeSubprocess()
}

func runLightweightRuntimeSubprocess() {
	fail := func(format string, a ...any) {
		fmt.Printf("lightweight runtime: FAIL: "+format+"\n", a...)
		os.Exit(1)
	}

	tmpDir, err := os.MkdirTemp("", "vane-lw-runtime-*")
	if err != nil {
		fail("mkdtemp: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	boolPtr := func(v bool) *bool { return &v }
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:0"
	cfg.ShowInDock = config.DockNever
	cfg.LightweightMode = boolPtr(false)
	cfg.Normalize()

	mgr, err := tunnel.NewManager(filepath.Join(tmpDir, "config.json"), cfg)
	if err != nil {
		fail("new manager: %v", err)
	}
	defer mgr.Shutdown()

	lightEvery = 150 * time.Millisecond

	var (
		mainLoads  atomic.Int64
		panelLoads atomic.Int64
		lastView   atomic.Value
	)
	lastView.Store("")

	app := application.New(application.Options{
		Name: "vane lightweight runtime test",
		Mac:  application.MacOptions{ActivationPolicy: application.ActivationPolicyProhibited},
		Assets: application.AssetOptions{
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/" || r.URL.Path == "/index.html" {
					switch r.URL.Query().Get("mode") {
					case "panel":
						panelLoads.Add(1)
					default:
						mainLoads.Add(1)
						lastView.Store(r.URL.Query().Get("view"))
					}
				}
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				fmt.Fprint(w, `<!doctype html><html><body><p>vane</p></body></html>`)
			}),
		},
	})

	h := &desktopHost{
		app:       app,
		mgr:       mgr,
		ready:     make(chan struct{}),
		stopWatch: make(chan struct{}),
	}
	h.textSize.Store(100)

	waitFor := func(what string, ok func() bool) {
		deadline := time.Now().Add(6 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				fail("timed out waiting until %s", what)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	isOpen := func(w *application.WebviewWindow) bool {
		return application.InvokeSyncWithResult(func() bool { return windowOpen(w) })
	}
	windowRegistered := func(name string) bool {
		_, ok := app.Window.GetByName(name)
		return ok
	}

	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		h.readyOnce.Do(func() { close(h.ready) })
		go func() {
			defer func() {
				select {
				case <-h.stopWatch:
				default:
					close(h.stopWatch)
				}
			}()
			go h.lighten()

			// 1. Open main window, close it -> hidden (not destroyed).
			h.ShowMain("")
			var main1 *application.WebviewWindow
			waitFor("main window opens and loads", func() bool {
				main1 = application.InvokeSyncWithResult(func() *application.WebviewWindow { return h.main })
				return main1 != nil && isOpen(main1) && mainLoads.Load() >= 1
			})

			main1.Close()
			waitFor("main window hides on close", func() bool { return !isOpen(main1) })
			time.Sleep(100 * time.Millisecond)
			if !windowRegistered("main") {
				fail("main window was destroyed immediately on close instead of hiding")
			}
			if application.InvokeSyncWithResult(func() bool { return h.main != main1 }) {
				fail("h.main changed after hiding on close")
			}

			// 2. With lightweight mode disabled, hidden main window must stay alive.
			offCfg := mgr.Config()
			offCfg.LightweightMode = boolPtr(false)
			if err := mgr.UpdateConfig(offCfg); err != nil {
				fail("disable lightweight mode: %v", err)
			}
			time.Sleep(4 * lightEvery)
			if !windowRegistered("main") || application.InvokeSyncWithResult(func() bool { return h.main != main1 }) {
				fail("main window was released while lightweight mode was disabled")
			}

			// 3. Re-enable lightweight mode -> idle hidden main window is released & closed.
			onCfg := mgr.Config()
			onCfg.LightweightMode = boolPtr(true)
			if err := mgr.UpdateConfig(onCfg); err != nil {
				fail("enable lightweight mode: %v", err)
			}
			waitFor("main window webview released and closed", func() bool {
				return application.InvokeSyncWithResult(func() bool { return h.main == nil }) && !windowRegistered("main")
			})
			if h.gone.Load() != main1 {
				fail("h.gone was not set to the released main window")
			}

			// 4. Reopen main window with target view -> recreated & reloaded.
			loadsBefore := mainLoads.Load()
			h.ShowMain("settings")
			var main2 *application.WebviewWindow
			waitFor("recreated main window opens with settings view", func() bool {
				main2 = application.InvokeSyncWithResult(func() *application.WebviewWindow { return h.main })
				v, _ := lastView.Load().(string)
				return main2 != nil && main2 != main1 && isOpen(main2) && windowRegistered("main") && mainLoads.Load() > loadsBefore && v == "settings"
			})

			// 5. Panel hide (with lightweight off) -> release (lightweight on) -> recreate.
			panelOffCfg := mgr.Config()
			panelOffCfg.LightweightMode = boolPtr(false)
			if err := mgr.UpdateConfig(panelOffCfg); err != nil {
				fail("disable lightweight mode for panel: %v", err)
			}
			var panel1 *application.WebviewWindow
			application.InvokeSync(func() {
				panel1, _ = h.panelWin()
				showWebview(panel1)
			})
			waitFor("panel opens and loads", func() bool {
				return panel1 != nil && isOpen(panel1) && panelLoads.Load() >= 1
			})

			panel1.Close()
			waitFor("panel hides on close", func() bool { return !isOpen(panel1) })
			time.Sleep(100 * time.Millisecond)
			if !windowRegistered("panel") {
				fail("panel closed permanently instead of hiding")
			}

			panelOnCfg := mgr.Config()
			panelOnCfg.LightweightMode = boolPtr(true)
			if err := mgr.UpdateConfig(panelOnCfg); err != nil {
				fail("enable lightweight mode for panel: %v", err)
			}
			waitFor("panel webview released and closed", func() bool {
				return application.InvokeSyncWithResult(func() bool { return h.panel == nil }) && !windowRegistered("panel")
			})

			panelLoadsBefore := panelLoads.Load()
			var panel2 *application.WebviewWindow
			application.InvokeSync(func() {
				panel2, _ = h.panelWin()
				showWebview(panel2)
			})
			waitFor("recreated panel opens and reloads", func() bool {
				return panel2 != nil && panel2 != panel1 && isOpen(panel2) && windowRegistered("panel") && panelLoads.Load() > panelLoadsBefore
			})

			fmt.Println("lightweight runtime: ok")
			app.Quit()
		}()
	})

	if err := app.Run(); err != nil {
		fail("app.Run: %v", err)
	}
	os.Exit(0)
}
