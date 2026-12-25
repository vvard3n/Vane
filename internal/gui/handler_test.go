package gui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"vane/internal/config"
	"vane/internal/tunnel"
)

type stubHost struct {
	mu          sync.Mutex
	copied      string
	fitH        int
	syncedTheme string
	onTop       bool
	openedView  string
	quitCh      chan bool
}

func (s *stubHost) Mode() string                  { return "desktop" }
func (s *stubHost) ShowMain(v string)             { s.mu.Lock(); s.openedView = v; s.mu.Unlock() }
func (s *stubHost) HidePanel()                    {}
func (s *stubHost) FitPanel(h int)                { s.mu.Lock(); s.fitH = h; s.mu.Unlock() }
func (s *stubHost) Copy(t string) bool            { s.mu.Lock(); s.copied = t; s.mu.Unlock(); return true }
func (s *stubHost) Paste() (string, bool)         { return "pasted-secret", true }
func (s *stubHost) PickCertFile() (string, error) { return "/tmp/ca.pem", nil }
func (s *stubHost) AlwaysOnTop() bool             { s.mu.Lock(); defer s.mu.Unlock(); return s.onTop }
func (s *stubHost) SetAlwaysOnTop(on bool) bool   { s.mu.Lock(); s.onTop = on; s.mu.Unlock(); return on }
func (s *stubHost) SyncPrefs(c config.Config)     { s.mu.Lock(); s.syncedTheme = c.Theme; s.mu.Unlock() }
func (s *stubHost) WindowAction(string)           {}
func (s *stubHost) Quit() {
	if s.quitCh != nil {
		s.quitCh <- false
	}
}
func (s *stubHost) QuitImmediate() {
	if s.quitCh != nil {
		s.quitCh <- true
	}
}
func (s *stubHost) Restart()             {}
func (s *stubHost) OpenConfigDir() error { return nil }
func (s *stubHost) OpenURL(string) error { return nil }

func TestHandlerServesEmbeddedUIAndSyncsPrefs(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:0"

	mgr, err := tunnel.NewManager(cfgPath, cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Shutdown()

	host := &stubHost{quitCh: make(chan bool, 2)}
	h := NewHandler(mgr, host, "0.2.0-test")

	// 1. Embedded HTML & CSS assets load cleanly.
	for _, path := range []string{"/", "/app.css", "/app.js", "/ui.js"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status %d", path, rec.Code)
		}
		if rec.Body.Len() == 0 {
			t.Fatalf("GET %s: empty body", path)
		}
		if path == "/" && !strings.Contains(rec.Body.String(), "/wails/runtime.js") {
			t.Fatalf("GET /: expected /wails/runtime.js script reference")
		}
	}

	// 1b. Wails runtime fallback serves a valid JS module for headless web mode.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/wails/runtime.js", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /wails/runtime.js: status %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/javascript") {
		t.Fatalf("GET /wails/runtime.js: unexpected Content-Type %q", ct)
	}

	// 2. Meta endpoint returns version and mode.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/ui/meta", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "0.2.0-test") {
		t.Fatalf("unexpected /api/ui/meta: %d %s", rec.Code, rec.Body.String())
	}

	// 3. Copy, paste, and fit-panel delegate to host.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ui/copy", bytes.NewBufferString(`{"text":"hello"}`)))
	if rec.Code != http.StatusOK || host.copied != "hello" {
		t.Fatalf("copy failed: %d %q", rec.Code, host.copied)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ui/fit-panel", bytes.NewBufferString(`{"height":412}`)))
	if rec.Code != http.StatusOK || host.fitH != 412 {
		t.Fatalf("fit-panel failed: %d %d", rec.Code, host.fitH)
	}

	// 4. PUT /api/config saves UI prefs and calls host.SyncPrefs.
	cur := mgr.Config()
	cur.Theme = config.ThemeDark
	cur.Accent = "teal"
	cur.TextSize = 115
	body, _ := json.Marshal(cur)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/config", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/config failed: %d %s", rec.Code, rec.Body.String())
	}
	if host.syncedTheme != config.ThemeDark {
		t.Fatalf("expected SyncPrefs theme=%q, got %q", config.ThemeDark, host.syncedTheme)
	}

	// 5. POST /api/ui/quit delegates to Quit() by default and QuitImmediate() when force=true.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ui/quit", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/ui/quit failed: %d %s", rec.Code, rec.Body.String())
	}
	select {
	case forced := <-host.quitCh:
		if forced {
			t.Fatalf("expected Quit() for empty body, got QuitImmediate()")
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for Quit()")
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ui/quit", bytes.NewBufferString(`{"force":true}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/ui/quit force failed: %d %s", rec.Code, rec.Body.String())
	}
	select {
	case forced := <-host.quitCh:
		if !forced {
			t.Fatalf("expected QuitImmediate() for force=true, got Quit()")
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for QuitImmediate()")
	}
}

func TestNewUIEndpointsAndValidation(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:0"

	mgr, err := tunnel.NewManager(cfgPath, cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Shutdown()

	host := &stubHost{quitCh: make(chan bool, 2)}
	h := NewHandler(mgr, host, "0.2.0")

	// Fonts endpoint
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/ui/fonts", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"families"`) {
		t.Fatalf("GET /api/ui/fonts unexpected: %d %s", rec.Code, rec.Body.String())
	}

	// Autostart GET (read-only)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/ui/autostart", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"supported"`) {
		t.Fatalf("GET /api/ui/autostart unexpected: %d %s", rec.Code, rec.Body.String())
	}

	// About & memory endpoints
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/ui/about", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"memory_bytes"`) || !strings.Contains(rec.Body.String(), `"config_dir_display"`) {
		t.Fatalf("GET /api/ui/about unexpected: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/ui/memory", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"memory_bytes"`) {
		t.Fatalf("GET /api/ui/memory unexpected: %d %s", rec.Code, rec.Body.String())
	}

	// Strict allow-list validation for open-path and open-url
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ui/open-path", bytes.NewBufferString(`{"target":"/etc"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for disallowed open-path target, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ui/open-url", bytes.NewBufferString(`{"target":"https://evil.example"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for disallowed open-url target, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ui/open-path", bytes.NewBufferString(`{"target":"config_dir"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for config_dir, got %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ui/open-url", bytes.NewBufferString(`{"target":"repo"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for repo, got %d %s", rec.Code, rec.Body.String())
	}

	// Check-update with mocked release server
	origURL := releaseCheckURL
	origClient := updateHTTP
	t.Cleanup(func() {
		releaseCheckURL = origURL
		updateHTTP = origClient
	})

	statusCode := http.StatusOK
	respBody := `{"tag_name":"v0.2.0","html_url":"https://github.com/vvard3n/Vane/releases/tag/v0.2.0"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(statusCode)
		_, _ = w.Write([]byte(respBody))
	}))
	defer srv.Close()
	releaseCheckURL = srv.URL
	updateHTTP = srv.Client()

	// Up to date
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ui/check-update", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"up_to_date"`) {
		t.Fatalf("expected up_to_date, got %d %s", rec.Code, rec.Body.String())
	}

	// Update available
	respBody = `{"tag_name":"v0.3.1","html_url":"https://github.com/vvard3n/Vane/releases/tag/v0.3.1"}`
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ui/check-update", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"update_available"`) || !strings.Contains(rec.Body.String(), `"has_update":true`) {
		t.Fatalf("expected update_available, got %d %s", rec.Code, rec.Body.String())
	}

	// No release (404)
	statusCode = http.StatusNotFound
	respBody = `{}`
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ui/check-update", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"no_release"`) {
		t.Fatalf("expected no_release, got %d %s", rec.Code, rec.Body.String())
	}
}
