package gui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vane/internal/config"
	"vane/internal/tunnel"
	"vane/internal/update"
)

func TestUpdaterEndpointsAndSkipPersistence(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:0"

	mgr, err := tunnel.NewManager(cfgPath, cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Shutdown()

	host := &stubHost{}
	u := newAppUpdater("0.2.0")
	h := NewHandlerWithUpdater(mgr, host, "0.2.0", u)

	// 1. Initial GET /api/ui/update returns idle state
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/ui/update", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/ui/update: %d %s", rec.Code, rec.Body.String())
	}
	var snap updateStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	if snap.State != "idle" || snap.Current != "0.2.0" || snap.RunID == "" {
		t.Fatalf("unexpected initial snapshot: %+v", snap)
	}

	// 2. Skip update persists in config.json, quiets ready/newer releases for 72h, and clears with empty version
	u.mu.Lock()
	u.rel = &update.Release{Tag: "v0.3.0", Version: "0.3.0"}
	u.state = "ready"
	u.mu.Unlock()

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ui/update/skip", bytes.NewBufferString(`{"version":"v0.3.0"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/ui/update/skip: %d %s", rec.Code, rec.Body.String())
	}
	gotCfg := mgr.Config()
	if gotCfg.UpdateSkipVersion != "v0.3.0" || gotCfg.UpdateSkipUntil == "" {
		t.Fatalf("expected skip persisted, got version=%q until=%q", gotCfg.UpdateSkipVersion, gotCfg.UpdateSkipUntil)
	}
	if exp, err := time.Parse(time.RFC3339, gotCfg.UpdateSkipUntil); err != nil || time.Until(exp) < 71*time.Hour {
		t.Fatalf("expected ~72h skip expiry, got %q (err=%v)", gotCfg.UpdateSkipUntil, err)
	}
	if !u.Snapshot().Quiet {
		t.Fatalf("expected Snapshot().Quiet == true in ready state after dismissing pill")
	}
	u.mu.Lock()
	u.rel = &update.Release{Tag: "v0.3.1", Version: "0.3.1"}
	u.mu.Unlock()
	if !u.Snapshot().Quiet {
		t.Fatalf("expected 72h quiet window to hold across newer releases")
	}
	u.mu.Lock()
	u.rel = &update.Release{Tag: "v0.2.0", Version: "0.2.0"}
	u.state = "latest"
	u.mu.Unlock()
	if u.Snapshot().Quiet {
		t.Fatalf("expected Quiet == false once up to date")
	}
	u.mu.Lock()
	u.rel = &update.Release{Tag: "v0.3.1", Version: "0.3.1"}
	u.state = "ready"
	u.mu.Unlock()

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ui/update/skip", bytes.NewBufferString(`{"version":""}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("clear skip: %d %s", rec.Code, rec.Body.String())
	}
	if mgr.Config().UpdateSkipVersion != "" || u.Snapshot().Quiet {
		t.Fatalf("expected skip cleared and Quiet == false, got cfg=%+v snap=%+v", mgr.Config(), u.Snapshot())
	}

	// 3. open-url allows GitHub release tag URLs and blocks arbitrary hosts
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ui/open-url", bytes.NewBufferString(`{"target":"https://github.com/vvard3n/Vane/releases/tag/v0.3.0"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for release tag URL, got %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ui/open-url", bytes.NewBufferString(`{"target":"https://evil.example/payload"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for untrusted URL, got %d %s", rec.Code, rec.Body.String())
	}

	// 4. Download endpoint rejects when no checksum is present
	u.mu.Lock()
	u.rel = &update.Release{Tag: "v0.3.0", Version: "0.3.0"}
	u.asset = update.Asset{Name: "Vane-v0.3.0-darwin-arm64.dmg", URL: "https://example.invalid/a.dmg"}
	u.hasAsset = true
	u.state = "available"
	u.mu.Unlock()

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ui/update/download", nil))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "SHA256") {
		t.Fatalf("expected 400 missing SHA256, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestUpdaterAutoPrefsUsingAndWaitCancel(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:0"
	f := false
	cfg.UpdateAuto = &f
	cfg.UpdateAutoDownload = &f
	cfg.UpdateShowPill = &f

	mgr, err := tunnel.NewManager(cfgPath, cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Shutdown()

	host := &stubHost{}
	u := newAppUpdaterWith("0.2.0", mgr.Config, func() (int64, time.Time) {
		return 2, time.Time{}
	}, nil)
	h := NewHandlerWithUpdater(mgr, host, "0.2.0", u)

	// Snapshot reflects auto_off, active_conns, and quiet pill state.
	u.mu.Lock()
	u.rel = &update.Release{Tag: "v0.3.0", Version: "0.3.0"}
	u.state = "found"
	u.mu.Unlock()

	snap := u.Snapshot()
	if !snap.AutoOff || !snap.Quiet || snap.ActiveConns != 2 {
		t.Fatalf("unexpected snapshot flags: autoOff=%v quiet=%v conns=%d", snap.AutoOff, snap.Quiet, snap.ActiveConns)
	}

	// POST /api/ui/update/using updates NoteUse.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ui/update/using", bytes.NewBufferString(`{"open":true}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/ui/update/using: %d %s", rec.Code, rec.Body.String())
	}
	if !u.inUseAt(time.Now()) {
		t.Fatalf("expected inUseAt == true after NoteUse(true)")
	}

	// waitIdle + InstallWhen("cancel") aborts wait and records autoSkip.
	u.mu.Lock()
	u.state = "ready"
	u.mu.Unlock()
	u.waitIdle(func() bool { return true }, false)
	if !u.Snapshot().Waiting {
		t.Fatalf("expected Waiting == true")
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ui/update/install", bytes.NewBufferString(`{"when":"cancel"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/ui/update/install cancel: %d %s", rec.Code, rec.Body.String())
	}
	if u.Snapshot().Waiting {
		t.Fatalf("expected Waiting == false after cancel")
	}
	u.mu.Lock()
	skip := u.autoSkip
	u.mu.Unlock()
	if skip != "v0.3.0" {
		t.Fatalf("expected autoSkip v0.3.0, got %q", skip)
	}
}

func TestCanOpenPkgFor(t *testing.T) {
	cases := []struct {
		goos       string
		asset      string
		canReplace bool
		nogui      bool
		want       bool
	}{
		{"darwin", "Vane-v1.0.0-darwin-arm64.dmg", false, false, true},
		{"darwin", "Vane-v1.0.0-darwin-arm64.dmg", true, false, false},
		{"windows", "Vane-v1.0.0-windows-amd64.zip", false, false, true},
		{"windows", "Vane-v1.0.0-windows-amd64.zip", true, false, false},
		{"linux", "Vane-v1.0.0-linux-amd64.tar.gz", false, false, true},
		{"linux", "Vane-v1.0.0-nogui-linux-amd64.tar.gz", false, true, false},
		{"linux", "Vane-v1.0.0-linux-amd64.tar.gz", true, false, false},
		{"freebsd", "Vane-v1.0.0-freebsd-amd64.tar.gz", false, false, false},
		{"darwin", "", false, false, false},
	}
	for _, tc := range cases {
		if got := canOpenPkgFor(tc.goos, tc.asset, tc.canReplace, tc.nogui); got != tc.want {
			t.Errorf("canOpenPkgFor(%q, %q, %v, %v) = %v, want %v",
				tc.goos, tc.asset, tc.canReplace, tc.nogui, got, tc.want)
		}
	}
}
