package gui

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"vane/internal/config"
	"vane/internal/tunnel"
	"vane/internal/uninstall"
)

type webModeStubHost struct{ stubHost }

func (w *webModeStubHost) Mode() string { return "web" }

func TestUninstallRoutesDesktopAndWeb(t *testing.T) {
	origSys := uninstallSystemFn
	origData := uninstallDataFn
	origStopLog := uninstallStopLog
	t.Cleanup(func() {
		uninstallSystemFn = origSys
		uninstallDataFn = origData
		uninstallStopLog = origStopLog
	})

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:0"
	mgr, err := tunnel.NewManager(cfgPath, cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Shutdown()

	// 1. Web mode must refuse uninstall with 403 Forbidden.
	webH := NewHandler(mgr, &webModeStubHost{}, "1.0.0")
	rec := httptest.NewRecorder()
	webH.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ui/uninstall", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 in web mode for /api/ui/uninstall, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	webH.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ui/uninstall/finish", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 in web mode for /api/ui/uninstall/finish, got %d", rec.Code)
	}

	// 2. Desktop mode two-phase uninstall.
	host := &stubHost{quitCh: make(chan bool, 2)}
	h := NewHandler(mgr, host, "1.0.0")

	uninstallSystemFn = func(r *uninstall.Report) {
		r.System = append(r.System, uninstall.Done{What: "open at login"})
	}
	dataCalled := false
	uninstallDataFn = func() error {
		dataCalled = true
		return nil
	}
	uninstallStopLog = func() {}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ui/uninstall", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"failed":false`) {
		t.Fatalf("POST /api/ui/uninstall unexpected: %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ui/uninstall/finish", nil))
	if rec.Code != http.StatusOK || !dataCalled {
		t.Fatalf("POST /api/ui/uninstall/finish unexpected: %d dataCalled=%v %s", rec.Code, dataCalled, rec.Body.String())
	}
	forced := <-host.quitCh
	if !forced {
		t.Fatalf("expected QuitImmediate after uninstall/finish")
	}

	// 3. Stage 1 failure reports failed=true.
	uninstallSystemFn = func(r *uninstall.Report) {
		r.System = append(r.System, uninstall.Done{What: "open at login", Err: "permission denied"})
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ui/uninstall", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"failed":true`) {
		t.Fatalf("expected failed=true, got %d %s", rec.Code, rec.Body.String())
	}
}
