//go:build darwin && cgo && !nogui

package gui

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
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

// TestUIMaskAccountsAndDarkSwitchDarwin runs a real Wails v3 + WKWebView
// integration test (isolated temp HOME, ActivationPolicyProhibited, hidden windows)
// verifying dark-mode switch contrast, removal of password update time badges,
// and global cross-view / cross-window account masking.
func TestUIMaskAccountsAndDarkSwitchDarwin(t *testing.T) {
	out, err := runAppKit(t, 30*time.Second, []string{"VANE_TEST_UI_MASK=1"})
	if err != nil || !strings.Contains(string(out), "ui mask runtime: ok") {
		t.Fatalf("ui mask runtime test failed: %v\n%s", err, out)
	}
}

func init() {
	if os.Getenv("VANE_TEST_UI_MASK") != "1" {
		return
	}
	runUIMaskRuntimeSubprocess()
}

func runUIMaskRuntimeSubprocess() {
	fail := func(format string, a ...any) {
		fmt.Printf("ui mask runtime: FAIL: "+format+"\n", a...)
		os.Exit(1)
	}

	tmpDir, err := os.MkdirTemp("", "vane-ui-mask-*")
	if err != nil {
		fail("mkdtemp: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	boolPtr := func(v bool) *bool { return &v }
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:0"
	cfg.ShowInDock = config.DockNever
	cfg.LightweightMode = boolPtr(false)
	cfg.Theme = config.ThemeDark
	cfg.Accent = "graphite"
	cfg.ReduceMotion = true
	cfg.Lang = config.LangZH
	cfg.Profiles = []config.VPNProfile{
		{
			ID:                "p-sitech",
			Name:              "SITECH IKEv2",
			Protocol:          config.ProtocolIKEv2,
			AuthMode:          config.AuthModeEAP,
			Server:            "mynet.sitechcloud.com",
			Username:          "18680809595",
			Password:          "secret-pass",
			PasswordUpdatedAt: time.Now().Format(time.RFC3339),
			AutoReconnect:     true,
			FallbackDirect:    true,
		},
	}
	cfg.ActiveProfileID = "p-sitech"
	cfg.Normalize()

	mgr, err := tunnel.NewManager(filepath.Join(tmpDir, "config.json"), cfg)
	if err != nil {
		fail("new manager: %v", err)
	}
	defer mgr.Shutdown()

	// Seed a log entry containing the configured username to verify log redaction.
	slog.New(mgr.LogBuffer()).Info("EAP authenticating user 18680809595 on mynet.sitechcloud.com")

	h := &desktopHost{
		mgr:       mgr,
		ready:     make(chan struct{}),
		stopWatch: make(chan struct{}),
	}
	h.textSize.Store(100)

	updater := newAppUpdater("1.2.0-test")
	updater.SetConfigDir(tmpDir)
	baseHandler := NewHandlerWithUpdater(mgr, h, "1.2.0-test", updater)

	var reportVal atomic.Value
	mux := http.NewServeMux()
	mux.HandleFunc("/__test_report", func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		reportVal.Store(payload)
		w.WriteHeader(http.StatusOK)
	})
	mux.Handle("/", baseHandler)

	app := application.New(application.Options{
		Name: "vane ui mask runtime test",
		Mac:  application.MacOptions{ActivationPolicy: application.ActivationPolicyProhibited},
		Assets: application.AssetOptions{
			Handler: mux,
		},
	})
	h.app = app

	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		h.readyOnce.Do(func() { close(h.ready) })
		application.InvokeSync(func() {
			h.main = app.Window.NewWithOptions(application.WebviewWindowOptions{
				Name:   "main",
				Width:  1060,
				Height: 690,
				Hidden: true,
				URL:    "/?view=connection",
			})
			h.panel = app.Window.NewWithOptions(application.WebviewWindowOptions{
				Name:   "panel",
				Width:  348,
				Height: 420,
				Hidden: true,
				URL:    "/?mode=panel",
			})
		})

		go func() {
			// Wait for initial boot in both hidden WKWebViews, then run end-to-end UI assertions.
			time.Sleep(700 * time.Millisecond)

			script := `(async () => {
  const post = async (obj) => {
    await fetch('/__test_report', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(obj),
    });
  };
  try {
    const wait = (ms) => new Promise((r) => setTimeout(r, ms));
    for (let i = 0; i < 40; i++) {
      if (document.querySelector('#view-connection .conn-row')) break;
      await wait(50);
    }
    const connView = document.getElementById('view-connection');
    const row = connView?.querySelector('.conn-row');
    if (!row) return post({ ok: false, err: 'connection row not rendered' });

    // 1. Password update time badge must not exist anywhere in connection row.
    const rowTextBefore = row.textContent || '';
    if (rowTextBefore.includes('更新') && rowTextBefore.includes(':')) {
      return post({ ok: false, err: 'password update time still shown in connection row: ' + rowTextBefore });
    }
    if (!rowTextBefore.includes('18680809595')) {
      return post({ ok: false, err: 'expected unmasked username initially, got: ' + rowTextBefore });
    }

    // 2. Dark mode switch contrast check (off & on states, compatible with rgb() and WebKit color(srgb ...)).
    const cvs = document.createElement('canvas');
    cvs.width = 1;
    cvs.height = 1;
    const ctx = cvs.getContext('2d');
    const lum = (cssColor) => {
      ctx.clearRect(0, 0, 1, 1);
      ctx.fillStyle = cssColor;
      ctx.fillRect(0, 0, 1, 1);
      const [r, g, b, a] = ctx.getImageData(0, 0, 1, 1).data;
      if (a === 0) return -1;
      return 0.299 * r + 0.587 * g + 0.114 * b;
    };
    const sw = row.querySelector('.lib-switch');
    const knob = sw?.querySelector('i');
    sw.style.transition = 'none';
    knob.style.transition = 'none';
    const offTrackColor = getComputedStyle(sw).backgroundColor;
    const offKnobColor = getComputedStyle(knob).backgroundColor;
    const offTrackLum = lum(offTrackColor);
    const offKnobLum = lum(offKnobColor);
    sw.classList.add('on');
    const onTrackColor = getComputedStyle(sw).backgroundColor;
    const onKnobColor = getComputedStyle(knob).backgroundColor;
    const onTrackLum = lum(onTrackColor);
    const onKnobLum = lum(onKnobColor);
    sw.classList.remove('on');
    sw.style.transition = '';
    knob.style.transition = '';
    if (Math.abs(onTrackLum - onKnobLum) < 150) {
      return post({ ok: false, err: 'dark switch.on contrast too low: track=' + onTrackColor + '(' + onTrackLum + ') knob=' + onKnobColor + '(' + onKnobLum + ')' });
    }
    if (Math.abs(offTrackLum - offKnobLum) < 70) {
      return post({ ok: false, err: 'dark switch(off) contrast too low: track=' + offTrackColor + '(' + offTrackLum + ') knob=' + offKnobColor + '(' + offKnobLum + ')' });
    }

    // 3. Click global "账号打码" button on connection view.
    const maskBtn = connView.querySelector('[data-act="toggle-mask-acct"]');
    if (!maskBtn || !maskBtn.textContent.includes('账号打码')) {
      return post({ ok: false, err: 'mask button missing on connection view' });
    }
    maskBtn.click();
    await wait(120);

    const maskBtnAfter = connView.querySelector('[data-act="toggle-mask-acct"]');
    if (!maskBtnAfter || !maskBtnAfter.textContent.includes('账号已打码') || maskBtnAfter.getAttribute('aria-pressed') !== 'true') {
      return post({ ok: false, err: 'mask button did not switch to 账号已打码' });
    }
    const rowAfter = connView.querySelector('.conn-row');
    if ((rowAfter.textContent || '').includes('18680809595')) {
      return post({ ok: false, err: 'plaintext username still present in DOM after masking' });
    }
    const blurSpan = rowAfter.querySelector('.acct-blur');
    if (!blurSpan || !getComputedStyle(blurSpan).filter.includes('blur')) {
      return post({ ok: false, err: '.acct-blur span or CSS blur filter missing' });
    }

    // 4. Open profile detail modal -> global mask button & #peUser input must already be masked, and no password freshness hint.
    rowAfter.click();
    await wait(80);
    const dlg = document.querySelector('#modal .profile-dialog');
    if (!dlg) return post({ ok: false, err: 'profile detail modal did not open' });
    const modalBtn = dlg.querySelector('[data-act="toggle-mask-acct"]');
    if (!modalBtn || !modalBtn.textContent.includes('账号已打码')) {
      return post({ ok: false, err: 'detail modal mask button out of sync' });
    }
    const peUser = dlg.querySelector('#peUser');
    if (!peUser || !peUser.classList.contains('acct-input-masked') || peUser.value !== '18680809595') {
      return post({ ok: false, err: '#peUser mask class or underlying value broken' });
    }
    if ((dlg.textContent || '').includes('未记录更新时间') || ((dlg.textContent || '').includes('今日') && (dlg.textContent || '').includes('更新'))) {
      return post({ ok: false, err: 'password update time hint still shown in detail modal' });
    }
    dlg.querySelector('#peCancel')?.click();
    await wait(60);

    // 5. Switch to Logs view -> toolbar button is synced to "账号已打码" and log entry masks username.
    window.ikev2Navigate('logs');
    for (let i = 0; i < 30; i++) {
      if (document.querySelector('#view-logs .log-line')) break;
      await wait(50);
    }
    const logsView = document.getElementById('view-logs');
    const logMaskBtn = logsView?.querySelector('[data-act="toggle-mask-acct"]');
    if (!logMaskBtn || !logMaskBtn.textContent.includes('账号已打码')) {
      return post({ ok: false, err: 'logs view mask button out of sync' });
    }
    const logBoxText = logsView.querySelector('#logBox')?.textContent || '';
    if (logBoxText.includes('18680809595') || !logsView.querySelector('#logBox .acct-blur')) {
      return post({ ok: false, err: 'log entry username was not masked: ' + logBoxText });
    }

    await post({ ok: true });
  } catch (e) {
    await post({ ok: false, err: String(e && e.stack || e) });
  }
})();`

			application.InvokeSync(func() {
				h.main.ExecJS(script)
			})

			deadline := time.Now().Add(10 * time.Second)
			for reportVal.Load() == nil {
				if time.Now().After(deadline) {
					fail("timed out waiting for WKWebView test report")
				}
				time.Sleep(40 * time.Millisecond)
			}

			rep, _ := reportVal.Load().(map[string]any)
			if ok, _ := rep["ok"].(bool); !ok {
				fail("webview assertion failed: %v", rep["err"])
			}
			if !mgr.Config().MaskAccounts {
				fail("expected mgr.Config().MaskAccounts=true after UI click")
			}

			fmt.Println("ui mask runtime: ok")
			app.Quit()
		}()
	})

	if err := app.Run(); err != nil {
		fail("app.Run: %v", err)
	}
	os.Exit(0)
}
