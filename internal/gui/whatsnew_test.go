package gui

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vane/internal/config"
	"vane/internal/tunnel"
	"vane/internal/update"
)

func TestWhatsNewLifecycleAndSuppression(t *testing.T) {
	origList := whatsNewListReleases
	origToday := whatsNewToday
	t.Cleanup(func() {
		whatsNewListReleases = origList
		whatsNewToday = origToday
	})

	whatsNewToday = func() string { return "2026-12-26" }
	whatsNewListReleases = func(context.Context, string, int) ([]update.Note, error) {
		return []update.Note{
			{Version: "1.3.0", Tag: "v1.3.0", Notes: "## Features\n- New UI"},
			{Version: "1.2.0", Tag: "v1.2.0", Notes: "## Bug Fixes\n- Fix leak"},
			{Version: "1.1.0", Tag: "v1.1.0", Notes: "## Features\n- Init"},
		}, nil
	}

	// 1. Fresh install: Show == false even if whats_new_when is "before".
	freshDir := t.TempDir()
	wnFresh := newWhatsNew(freshDir, "1.3.0")
	gotFresh := wnFresh.get(context.Background(), false, config.WhatsNewBefore)
	if gotFresh.Show {
		t.Fatalf("fresh install must not auto-show what's new")
	}

	// 2. Upgrade from 1.1.0 -> 1.3.0 without updated-in-app: Show == true.
	upgDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(upgDir, lastRunFile), []byte("1.1.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wnUpg := newWhatsNew(upgDir, "1.3.0")
	gotUpg := wnUpg.get(context.Background(), false, config.WhatsNewBefore)
	if !gotUpg.Show || len(gotUpg.Releases) != 2 {
		t.Fatalf("expected Show=true with 2 releases (1.3.0, 1.2.0), got show=%v len=%d", gotUpg.Show, len(gotUpg.Releases))
	}
	wnUpg.seen()
	if wnUpg.get(context.Background(), false, config.WhatsNewBefore).Show {
		t.Fatalf("expected Show=false after seen()")
	}

	// 3. In-app update suppresses popup on "before", but shows on "after".
	inAppDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(inAppDir, lastRunFile), []byte("1.2.0\n"), 0o600)
	markUpdatedInApp(inAppDir, "1.3.0")
	wnInApp := newWhatsNew(inAppDir, "1.3.0")
	if wnInApp.get(context.Background(), false, config.WhatsNewBefore).Show {
		t.Fatalf("expected in-app update suppressed under WhatsNewBefore")
	}
	if !wnInApp.get(context.Background(), false, config.WhatsNewAfter).Show {
		t.Fatalf("expected in-app update shown under WhatsNewAfter")
	}
	if wnInApp.get(context.Background(), false, config.WhatsNewOff).Show {
		t.Fatalf("expected WhatsNewOff never shows")
	}

	// 4. HTTP endpoints: /api/ui/whatsnew/today & ?all=1&last=10.
	cfgPath := filepath.Join(upgDir, "config.json")
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:0"
	mgr, err := tunnel.NewManager(cfgPath, cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Shutdown()

	h := NewHandler(mgr, &stubHost{}, "1.3.0")

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ui/whatsnew/today", bytes.NewBufferString(`{"on":true}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/ui/whatsnew/today: %d %s", rec.Code, rec.Body.String())
	}
	if !wnUpg.quietToday() {
		t.Fatalf("expected quietToday == true")
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/ui/whatsnew?all=1&last=10", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/ui/whatsnew?all=1&last=10: %d %s", rec.Code, rec.Body.String())
	}
	var res whatsNewJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode whatsnew: %v", err)
	}
	if len(res.Releases) != 3 {
		t.Fatalf("expected 3 releases for last=10, got %d", len(res.Releases))
	}
}

func TestQuietButtonsAndWhatsNewOutlineAssets(t *testing.T) {
	cssBytes, err := embeddedAssets.ReadFile("assets/app.css")
	if err != nil {
		t.Fatalf("read assets/app.css: %v", err)
	}
	appJSBytes, err := embeddedAssets.ReadFile("assets/app.js")
	if err != nil {
		t.Fatalf("read assets/app.js: %v", err)
	}
	wnJSBytes, err := embeddedAssets.ReadFile("assets/whatsnew.js")
	if err != nil {
		t.Fatalf("read assets/whatsnew.js: %v", err)
	}

	css := string(cssBytes)
	appJS := string(appJSBytes)
	wnJS := string(wnJSBytes)

	if strings.Contains(appJS, "text action") {
		t.Fatalf("assets/app.js must not use legacy 'text action' button class")
	}
	if strings.Contains(wnJS, "text action") {
		t.Fatalf("assets/whatsnew.js must not use legacy 'text action' button class")
	}
	if strings.Contains(css, ".text.action") {
		t.Fatalf("assets/app.css must not define legacy '.text.action' rule")
	}
	for _, want := range []string{
		".modal .dialog > .editor",
		".whatsnew .ebar",
		".whatsnew .wn-notes .wn-h",
		".whatsnew .wn-notes .wn-n",
		".whatsnew .wn-toc-i.wn-in",
	} {
		if !strings.Contains(css, want) {
			t.Fatalf("assets/app.css missing expected rule %q", want)
		}
	}
	for _, want := range []string{
		"export function groupMergedReleases(",
		"const areas =",
		"body.prepend(pin);",
	} {
		if !strings.Contains(wnJS, want) {
			t.Fatalf("assets/whatsnew.js missing expected implementation %q", want)
		}
	}
}

func TestUpdateReadyPromptButtonsAndQuietHierarchy(t *testing.T) {
	cssBytes, err := embeddedAssets.ReadFile("assets/app.css")
	if err != nil {
		t.Fatalf("read assets/app.css: %v", err)
	}
	appJSBytes, err := embeddedAssets.ReadFile("assets/app.js")
	if err != nil {
		t.Fatalf("read assets/app.js: %v", err)
	}
	wnJSBytes, err := embeddedAssets.ReadFile("assets/whatsnew.js")
	if err != nil {
		t.Fatalf("read assets/whatsnew.js: %v", err)
	}
	i18nBytes, err := embeddedAssets.ReadFile("assets/i18n.js")
	if err != nil {
		t.Fatalf("read assets/i18n.js: %v", err)
	}

	css := string(cssBytes)
	appJS := string(appJSBytes)
	wnJS := string(wnJSBytes)
	i18nJS := string(i18nBytes)

	if strings.Contains(css, ".update.ready") {
		t.Fatalf("assets/app.css must not highlight header update pill with '.update.ready'")
	}

	for _, forbidden := range []string{
		"classList.toggle('ready'",
		"更新已就绪",
		"完成后点击顶栏",
		`class="text primary sm" id="aboutInstallUpdate"`,
		`class="text primary sm" id="aboutInstallNowBtn"`,
		`class="text soft-accent sm" id="aboutDownloadBtn"`,
	} {
		if strings.Contains(appJS, forbidden) {
			t.Fatalf("assets/app.js still contains unaligned update UI snippet %q", forbidden)
		}
	}

	for _, want := range []string{
		`t('{v} 已下载', { v: u.latest })`,
		`class="text sm" id="aboutInstallUpdate"`,
		`class="text sm" id="aboutInstallNowBtn"`,
		`class="text sm" id="aboutDownloadBtn"`,
		`t('重启以更新')`,
		`t('下载更新')`,
		`label.textContent = u.error ? t('更新失败') : t('更新');`,
		`const pillHidden = !!u?.quiet || updatePillHidden(u?.latest);`,
		`(st === 'ready' || st === 'found' || st === 'available' || (st === 'error' && !!u.retry))`,
	} {
		if !strings.Contains(appJS, want) {
			t.Fatalf("assets/app.js missing aligned update UI snippet %q", want)
		}
	}

	for _, want := range []string{
		`t('重启以更新')`,
		`t('下载更新')`,
	} {
		if !strings.Contains(wnJS, want) {
			t.Fatalf("assets/whatsnew.js missing aligned modal button label %q", want)
		}
	}

	for _, want := range []string{
		`'{v} 已下载': '{v} is downloaded'`,
		`'重启以更新': 'Restart to update'`,
		`'重启以更新到 {v}': 'Restart to update to {v}'`,
		`'下载更新': 'Download update'`,
	} {
		if !strings.Contains(i18nJS, want) {
			t.Fatalf("assets/i18n.js missing aligned translation entry %q", want)
		}
	}
}
