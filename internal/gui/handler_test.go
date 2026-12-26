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
	syncedMask  bool
	syncCalls   int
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
func (s *stubHost) SyncPrefs(c config.Config) {
	s.mu.Lock()
	s.syncedTheme = c.Theme
	s.syncedMask = c.MaskAccounts
	s.syncCalls++
	s.mu.Unlock()
}
func (s *stubHost) WindowAction(string) {}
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
func (s *stubHost) OpenLogDir() error    { return nil }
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
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"memory_bytes"`) || !strings.Contains(rec.Body.String(), `"config_dir_display"`) || !strings.Contains(rec.Body.String(), `"log_path_display"`) {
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
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ui/open-path", bytes.NewBufferString(`{"target":"log_dir"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for log_dir, got %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ui/open-url", bytes.NewBufferString(`{"target":"https://github.com/vvard3n/Vane/issues/42"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for issues URL, got %d %s", rec.Code, rec.Body.String())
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

func TestRoutingModeHelpPopoverAssets(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:0"

	mgr, err := tunnel.NewManager(cfgPath, cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Shutdown()

	h := NewHandler(mgr, &stubHost{}, "0.2.0-test")

	fetch := func(path string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status %d", path, rec.Code)
		}
		return rec.Body.String()
	}

	uiJS := fetch("/ui.js")
	for _, want := range []string{"bindHelpPopover", "closeHelpPopover", "helpCircle"} {
		if !strings.Contains(uiJS, want) {
			t.Errorf("/ui.js missing %q", want)
		}
	}

	appJS := fetch("/app.js")
	for _, want := range []string{"rulesModeHelp", "panelModeHelp", "renderRoutingModeHelpHTML", "bindHelpPopover"} {
		if !strings.Contains(appJS, want) {
			t.Errorf("/app.js missing %q", want)
		}
	}
	for _, forbidden := range []string{"mode-box-hint", "panel-mode-hint"} {
		if strings.Contains(appJS, forbidden) {
			t.Errorf("/app.js should not contain %q", forbidden)
		}
	}

	appCSS := fetch("/app.css")
	for _, want := range []string{".help-btn", ".help-pop", ".help-mode-item"} {
		if !strings.Contains(appCSS, want) {
			t.Errorf("/app.css missing %q", want)
		}
	}
	for _, forbidden := range []string{".mode-box-hint", ".panel-mode-hint"} {
		if strings.Contains(appCSS, forbidden) {
			t.Errorf("/app.css should not contain %q", forbidden)
		}
	}

	i18nJS := fetch("/i18n.js")
	if !strings.Contains(i18nJS, "查看分流模式说明") {
		t.Errorf("/i18n.js missing %q", "查看分流模式说明")
	}
}

func TestRulesFormFieldOrderMatchesTable(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:0"

	mgr, err := tunnel.NewManager(cfgPath, cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Shutdown()

	h := NewHandler(mgr, &stubHost{}, "0.2.0-test")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/app.js", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /app.js: status %d", rec.Code)
	}
	src := rec.Body.String()

	sliceBetween := func(name, startMarker, endMarker string) string {
		t.Helper()
		start := strings.Index(src, startMarker)
		if start < 0 {
			t.Fatalf("%s: start marker %q not found", name, startMarker)
		}
		rest := src[start:]
		end := strings.Index(rest, endMarker)
		if end < 0 {
			t.Fatalf("%s: end marker %q not found", name, endMarker)
		}
		return rest[:end]
	}

	assertOrder := func(name, block string, markers ...string) {
		t.Helper()
		prev := -1
		for _, m := range markers {
			pos := strings.Index(block, m)
			if pos < 0 {
				t.Fatalf("%s: marker %q not found in block:\n%s", name, m, block)
			}
			if pos <= prev {
				t.Fatalf("%s: marker %q appeared out of order (pos=%d <= prev=%d) in block:\n%s", name, m, pos, prev, block)
			}
			prev = pos
		}
	}

	head := sliceBetween("header", `<div class="rule-tbl-head">`, `</div>`)
	assertOrder("header", head, ">ID<", ">类型<", ">值<", ">连接<", "使用计数", ">注释<")

	editRow := sliceBetween("edit", `<div class="rule-add-bar rule-edit-bar"`, `</div>`)
	assertOrder("edit", editRow, "${idx + 1}", `id="ruleEditTypePick"`, `id="ruleEditValIn"`, `id="ruleEditPolicyPick"`, `id="ruleEditCommentIn"`)

	displayRow := sliceBetween("display", `<div class="rule-row`, `<div class="rule-acts">`)
	assertOrder("display", displayRow, "${idx + 1}", "${esc(r.type)}", `rule-val`, `data-role="policy"`, `data-role="hits"`, `r.comment`)

	addRow := sliceBetween("add", `<div class="rule-add-bar">`, `</div>`)
	assertOrder("add", addRow, "${rules.length + 1}", `id="ruleTypePick"`, `id="ruleValIn"`, `id="rulePolicyPick"`, `id="ruleCommentIn"`)

	if strings.Contains(src, "rule-del") || strings.Contains(src, "rulesSaveBtn") {
		t.Fatalf("/app.js should not contain rule-del or rulesSaveBtn")
	}
	if !strings.Contains(src, "rulesResetHitsBtn") || !strings.Contains(src, "/api/rules/hits/reset") {
		t.Fatalf("/app.js missing rulesResetHitsBtn or /api/rules/hits/reset")
	}

	cssRec := httptest.NewRecorder()
	h.ServeHTTP(cssRec, httptest.NewRequest(http.MethodGet, "/app.css", nil))
	if cssRec.Code != http.StatusOK {
		t.Fatalf("GET /app.css: status %d", cssRec.Code)
	}
	if strings.Contains(cssRec.Body.String(), "rule-del") {
		t.Fatalf("/app.css should not contain rule-del")
	}
}

func TestTrayPanelMagpieLayoutAssets(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:0"

	mgr, err := tunnel.NewManager(cfgPath, cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Shutdown()

	h := NewHandler(mgr, &stubHost{}, "0.2.0-test")

	fetch := func(path string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status %d", path, rec.Code)
		}
		return rec.Body.String()
	}

	uiJS := fetch("/ui.js")
	for _, want := range []string{"vaneLogo", "buildTerminalProxyCommand"} {
		if !strings.Contains(uiJS, want) {
			t.Errorf("/ui.js missing %q", want)
		}
	}

	appJS := fetch("/app.js")
	panelStart := strings.Index(appJS, "function renderPanel(")
	if panelStart < 0 {
		t.Fatalf("renderPanel not found in /app.js")
	}
	panelEnd := strings.Index(appJS[panelStart:], "// ---- Modals:")
	if panelEnd < 0 {
		t.Fatalf("end of renderPanel not found in /app.js")
	}
	panelSrc := appJS[panelStart : panelStart+panelEnd]

	// Brand header & top-right icon buttons ordering
	for _, want := range []string{
		`class="panel-brand"`,
		"ICONS.vaneLogo",
		"<span>Vane</span>",
		`data-panel-tab="connection"`,
		`data-panel-tab="usage"`,
		`data-panel-tab="logs"`,
		`panel-conn-acts`,
		`data-act="pwd"`,
		`data-pwd-pid=`,
		`panelPwdProfileID`,
		`updatePassword(pwdTarget.id`,
		`id="panelCopyCmd"`,
		`id="panelOpenMain"`,
		`id="panelQuit"`,
	} {
		if !strings.Contains(panelSrc, want) {
			t.Errorf("renderPanel missing %q", want)
		}
	}
	for _, forbidden := range []string{
		`id="panelPwdToggle"`,
		`id="panelPwdQuickLink"`,
		"panelShowPwd",
	} {
		if strings.Contains(panelSrc, forbidden) {
			t.Errorf("renderPanel should not contain %q", forbidden)
		}
	}

	// Copy terminal proxy command sits immediately to the left of Console button
	headIdx := strings.Index(panelSrc, `<div class="panel-head">`)
	tabsIdx := strings.Index(panelSrc, `<div class="panel-tabs"`)
	if headIdx < 0 || tabsIdx <= headIdx {
		t.Fatalf("panel header / tabs markers missing or out of order")
	}
	headBlock := panelSrc[headIdx:tabsIdx]
	cmdPos := strings.Index(headBlock, `id="panelCopyCmd"`)
	mainPos := strings.Index(headBlock, `id="panelOpenMain"`)
	if cmdPos < 0 || mainPos < 0 || cmdPos >= mainPos {
		t.Errorf("expected #panelCopyCmd to appear left of #panelOpenMain in panel header:\n%s", headBlock)
	}
	if strings.Contains(headBlock, `panelPwdToggle`) {
		t.Errorf("expected panel header not to contain panelPwdToggle:\n%s", headBlock)
	}
	if strings.Contains(headBlock, `t('控制台')`) {
		t.Errorf("expected #panelOpenMain to be icon-only without label text:\n%s", headBlock)
	}

	// Footer quit button is text-only and old copy snippet button is removed
	footIdx := strings.Index(panelSrc, `<div class="panel-foot">`)
	if footIdx < 0 {
		t.Fatalf("panel-foot marker missing")
	}
	footBlock := panelSrc[footIdx : footIdx+200]
	if strings.Contains(footBlock, "ICONS.power") {
		t.Errorf("expected #panelQuit to be text-only without power icon:\n%s", footBlock)
	}
	if strings.Contains(panelSrc, "panelCopySnip") {
		t.Errorf("old #panelCopySnip should be removed from renderPanel")
	}

	// Copy terminal proxy command captures e.currentTarget before awaiting copyText
	copyIdx := strings.Index(panelSrc, `root.querySelector('#panelCopyCmd')?.addEventListener`)
	if copyIdx < 0 {
		t.Fatalf("#panelCopyCmd listener missing in renderPanel")
	}
	copyBlock := panelSrc[copyIdx : copyIdx+300]
	capturePos := strings.Index(copyBlock, "const btn = e.currentTarget;")
	awaitPos := strings.Index(copyBlock, "await copyText(")
	if capturePos < 0 || awaitPos < 0 || capturePos >= awaitPos {
		t.Errorf("expected e.currentTarget to be captured before await copyText in #panelCopyCmd:\n%s", copyBlock)
	}

	// Panel CSS defines new layout classes without hardcoded hex colors in the panel block
	appCSS := fetch("/app.css")
	cssStart := strings.Index(appCSS, "/* ---- Tray Panel Specific Styles")
	if cssStart < 0 {
		t.Fatalf("tray panel CSS section not found")
	}
	cssEnd := strings.Index(appCSS[cssStart:], "/* ---- Modal Framed Dialog")
	if cssEnd < 0 {
		t.Fatalf("modal CSS section marker not found")
	}
	panelCSS := appCSS[cssStart : cssStart+cssEnd]
	for _, want := range []string{".panel-brand", ".panel-tabs", ".panel-tab", ".panel-body", ".panel-body.has-scroll", "body.panel .segs", ".panel-quit", ".panel-conn-acts", ".panel-pwd + .panel-conn-row", ".panel-pwd"} {
		if !strings.Contains(panelCSS, want) {
			t.Errorf("/app.css tray panel section missing %q", want)
		}
	}
	if strings.Contains(panelCSS, "scrollbar-gutter: stable") {
		t.Errorf("/app.css tray panel section should not set scrollbar-gutter: stable")
	}
	if strings.Contains(panelCSS, "#") {
		t.Errorf("tray panel CSS should use design tokens only, found '#' in:\n%s", panelCSS)
	}

	// Light tray panel surface must not override --pill to pure white (hides DEBUG badge & .segs track)
	panelSurfStart := strings.Index(appCSS, "/* ---- Tray Panel Surface")
	panelSurfEnd := strings.Index(appCSS[panelSurfStart:], "/* ---- Sidebar & Top Breadcrumb Bar")
	if panelSurfStart < 0 || panelSurfEnd < 0 {
		t.Fatalf("tray panel surface CSS section not found")
	}
	panelSurfCSS := appCSS[panelSurfStart : panelSurfStart+panelSurfEnd]
	if strings.Contains(panelSurfCSS, "--pill: #ffffff") {
		t.Errorf("light body.panel must not set --pill to #ffffff:\n%s", panelSurfCSS)
	}
}

func TestConnectionListAndDetailCardAssets(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:0"

	mgr, err := tunnel.NewManager(cfgPath, cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Shutdown()

	h := NewHandler(mgr, &stubHost{}, "0.2.0-test")

	fetch := func(path string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status %d", path, rec.Code)
		}
		return rec.Body.String()
	}

	uiJS := fetch("/ui.js")
	for _, want := range []string{"chevLeft", "modalClass", "dialogClass", "onClose"} {
		if !strings.Contains(uiJS, want) {
			t.Errorf("/ui.js missing %q", want)
		}
	}

	appJS := fetch("/app.js")
	connStart := strings.Index(appJS, "function renderConnection()")
	connEnd := strings.Index(appJS, "// 3. Rules View")
	if connStart < 0 || connEnd <= connStart {
		t.Fatalf("renderConnection block markers missing")
	}
	connSrc := appJS[connStart:connEnd]
	for _, want := range []string{"conn-row", `data-act="pwd"`, `data-act="switch"`, "row-chev", "ICONS.chevRight"} {
		if !strings.Contains(connSrc, want) {
			t.Errorf("renderConnection missing %q", want)
		}
	}
	for _, forbidden := range []string{`data-act="edit"`, `data-act="dup"`, `data-act="del"`} {
		if strings.Contains(connSrc, forbidden) {
			t.Errorf("renderConnection should not expose %q in list row", forbidden)
		}
	}

	detailStart := strings.Index(appJS, "function openProfileEditorModal(")
	detailEnd := strings.Index(appJS, "// ---- Helper: Bind Segmented Controls ----")
	if detailStart < 0 || detailEnd <= detailStart {
		t.Fatalf("openProfileEditorModal block markers missing")
	}
	detailSrc := appJS[detailStart:detailEnd]
	for _, want := range []string{"detail-modal", "profile-dialog", "peBack", "peSwitch", "peDelete", "peDuplicate", "peCancel", "peSave"} {
		if !strings.Contains(detailSrc, want) {
			t.Errorf("openProfileEditorModal missing %q", want)
		}
	}
	if strings.Contains(detailSrc, "peSaveConn") {
		t.Errorf("openProfileEditorModal should not contain old peSaveConn button")
	}

	appCSS := fetch("/app.css")
	for _, want := range []string{
		".row.conn-row",
		".row-chev",
		".modal.detail-modal",
		"top: var(--top-h);",
		".dialog.profile-dialog",
		".profile-head",
		".detail-form",
		".detail-field .segs { align-self: flex-start; }",
		".profile-foot",
	} {
		if !strings.Contains(appCSS, want) {
			t.Errorf("/app.css missing %q", want)
		}
	}

	// Ensure newly added connection row and detail card CSS blocks contain no hardcoded '#' colors.
	rowStart := strings.Index(appCSS, "/* ---- Connection Profile Rows ---- */")
	rowEnd := strings.Index(appCSS, "/* ---- Rules Table ---- */")
	if rowStart < 0 || rowEnd <= rowStart {
		t.Fatalf("connection row CSS markers missing")
	}
	if strings.Contains(appCSS[rowStart:rowEnd], "#") {
		t.Errorf("connection row CSS should use design tokens only, found '#'")
	}

	detailCSSStart := strings.Index(appCSS, ".modal.detail-modal")
	detailCSSEnd := strings.Index(appCSS, ".ehead {")
	if detailCSSStart < 0 || detailCSSEnd <= detailCSSStart {
		t.Fatalf("detail modal CSS markers missing")
	}
	if strings.Contains(appCSS[detailCSSStart:detailCSSEnd], "#") {
		t.Errorf("detail modal CSS should use design tokens only, found '#'")
	}
}

func TestQuickPasswordModalAssets(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:0"

	mgr, err := tunnel.NewManager(cfgPath, cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Shutdown()

	h := NewHandler(mgr, &stubHost{}, "0.2.0-test")

	fetch := func(path string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status %d", path, rec.Code)
		}
		return rec.Body.String()
	}

	appJS := fetch("/app.js")
	qpStart := strings.Index(appJS, "function openQuickPasswordModal(")
	qpEnd := strings.Index(appJS, "function openProfileEditorModal(")
	if qpStart < 0 || qpEnd <= qpStart {
		t.Fatalf("openQuickPasswordModal block markers missing")
	}
	qpSrc := appJS[qpStart:qpEnd]
	for _, want := range []string{
		"更新 {name} 密码",
		"更新 VPN 密码",
		"qp-head",
		"qp-body",
		"qp-tools",
		"qpClose",
		"qpPaste",
		"qpInput",
		"qpEye",
		"qpReconn",
		"qpCancel",
		"qpSubmit",
	} {
		if !strings.Contains(qpSrc, want) {
			t.Errorf("openQuickPasswordModal missing %q", want)
		}
	}
	for _, forbidden := range []string{
		"快速更新 VPN 密码",
		"适用于每日轮换",
		"目标配置",
		"qpProfPick",
		"当前启用",
		"未填服务器",
		">新密码<",
	} {
		if strings.Contains(qpSrc, forbidden) {
			t.Errorf("openQuickPasswordModal should not contain %q", forbidden)
		}
	}

	i18nJS := fetch("/i18n.js")
	for _, want := range []string{"'更新 {name} 密码'", "'更新 VPN 密码'"} {
		if !strings.Contains(i18nJS, want) {
			t.Errorf("/i18n.js missing %q", want)
		}
	}

	appCSS := fetch("/app.css")
	qpCSSStart := strings.Index(appCSS, "/* ---- Quick Password Modal ---- */")
	qpCSSEnd := strings.Index(appCSS, "/* ---- Custom Popover Menu (Magpie .pop) ---- */")
	if qpCSSStart < 0 || qpCSSEnd <= qpCSSStart {
		t.Fatalf("quick password modal CSS markers missing")
	}
	qpCSS := appCSS[qpCSSStart:qpCSSEnd]
	for _, want := range []string{".ehead.qp-head h2", ".ebody.qp-body", ".qp-tools"} {
		if !strings.Contains(qpCSS, want) {
			t.Errorf("/app.css missing %q", want)
		}
	}
	if strings.Contains(qpCSS, "#") {
		t.Errorf("quick password modal CSS should use design tokens only, found '#'")
	}
}

func TestCrossPlatformLoginItemsAndQuitShortcut(t *testing.T) {
	if u, err := resolveAllowedURLFor("login_items", "darwin"); err != nil || !strings.HasPrefix(u, "x-apple.systempreferences:") {
		t.Fatalf("darwin login_items = (%q, %v)", u, err)
	}
	if u, err := resolveAllowedURLFor("login_items", "windows"); err != nil || u != "ms-settings:startupapps" {
		t.Fatalf("windows login_items = (%q, %v)", u, err)
	}
	if _, err := resolveAllowedURLFor("login_items", "linux"); err == nil {
		t.Fatalf("expected error for linux login_items")
	}

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:0"

	mgr, err := tunnel.NewManager(cfgPath, cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Shutdown()

	h := NewHandler(mgr, &stubHost{}, "0.2.0-test")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/app.js", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /app.js: status %d", rec.Code)
	}
	src := rec.Body.String()
	for _, want := range []string{
		"(isMac || state.meta.os === 'windows')",
		"(state.meta.os === 'darwin' ? (e.metaKey && !e.ctrlKey) : (e.ctrlKey && !e.metaKey))",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("/app.js missing cross-platform parity snippet %q", want)
		}
	}
}

func TestMaskAccountsEndpointPasswordTimeRemovalAndDarkSwitchTokens(t *testing.T) {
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
	h := NewHandler(mgr, host, "1.2.0-test")

	// 1. Method & payload validation on /api/ui/mask-accounts.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/ui/mask-accounts", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /api/ui/mask-accounts: expected 405, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ui/mask-accounts", bytes.NewBufferString("{bad")))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("POST invalid JSON /api/ui/mask-accounts: expected 400, got %d", rec.Code)
	}

	// 2. Toggle on -> persists to config, broadcasts SyncPrefs, and does not spam logs.
	mgr.LogBuffer().Clear()
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ui/mask-accounts", bytes.NewBufferString(`{"on":true}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/ui/mask-accounts on=true failed: %d %s", rec.Code, rec.Body.String())
	}
	if !mgr.Config().MaskAccounts {
		t.Fatalf("expected mgr.Config().MaskAccounts=true")
	}
	diskCfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("Load persisted config: %v", err)
	}
	if !diskCfg.MaskAccounts {
		t.Fatalf("expected disk config MaskAccounts=true")
	}
	host.mu.Lock()
	gotMask, gotCalls := host.syncedMask, host.syncCalls
	host.mu.Unlock()
	if !gotMask || gotCalls != 1 {
		t.Fatalf("expected SyncPrefs called once with MaskAccounts=true, got mask=%v calls=%d", gotMask, gotCalls)
	}
	if entries := mgr.LogBuffer().Entries(0); len(entries) != 0 {
		t.Fatalf("expected SetMaskAccounts not to emit log noise, got %d entries", len(entries))
	}

	// Toggle off -> persists & broadcasts.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ui/mask-accounts", bytes.NewBufferString(`{"on":false}`)))
	if rec.Code != http.StatusOK || mgr.Config().MaskAccounts {
		t.Fatalf("POST /api/ui/mask-accounts on=false failed: code=%d mask=%v", rec.Code, mgr.Config().MaskAccounts)
	}
	host.mu.Lock()
	gotMaskOff, gotCalls2 := host.syncedMask, host.syncCalls
	host.mu.Unlock()
	if gotMaskOff || gotCalls2 != 2 {
		t.Fatalf("expected SyncPrefs called second time with MaskAccounts=false, got mask=%v calls=%d", gotMaskOff, gotCalls2)
	}

	// 3. Frontend asset contracts: global mask button, password freshness removal, dark switch tokens.
	fetch := func(path string) string {
		t.Helper()
		r := httptest.NewRecorder()
		h.ServeHTTP(r, httptest.NewRequest(http.MethodGet, path, nil))
		if r.Code != http.StatusOK {
			t.Fatalf("GET %s: status %d", path, r.Code)
		}
		return r.Body.String()
	}

	appJS := fetch("/app.js")
	uiJS := fetch("/ui.js")
	i18nJS := fetch("/i18n.js")
	appCSS := fetch("/app.css")

	if strings.Contains(appJS, "passwordFreshness") || strings.Contains(uiJS, "passwordFreshness") {
		t.Errorf("passwordFreshness should be removed from frontend UI")
	}
	for _, want := range []string{
		`data-act="toggle-mask-acct"`,
		"/api/ui/mask-accounts",
		"renderMaskedAccountHTML",
		"renderTextWithMaskedAccounts",
		"redactAccountsText",
		"acct-input-masked",
	} {
		if !strings.Contains(appJS, want) {
			t.Errorf("/app.js missing %q", want)
		}
	}
	for _, want := range []string{"'账号打码': 'Mask accounts'", "'账号已打码': 'Accounts masked'"} {
		if !strings.Contains(i18nJS, want) {
			t.Errorf("/i18n.js missing %q", want)
		}
	}

	swStart := strings.Index(appCSS, "/* Toggle Switch (Magpie .lib-switch) */")
	swEnd := strings.Index(appCSS, "/* Text Inputs & Search Filter */")
	if swStart < 0 || swEnd <= swStart {
		t.Fatalf(".lib-switch CSS block markers missing")
	}
	swCSS := appCSS[swStart:swEnd]
	for _, want := range []string{"var(--sw-off)", "var(--sw-knob)", "var(--sw-on)", "var(--sw-knob-on)"} {
		if !strings.Contains(swCSS, want) {
			t.Errorf(".lib-switch CSS missing token %q", want)
		}
	}
	if strings.Contains(swCSS, "#") || strings.Contains(swCSS, "var(--accent)") {
		t.Errorf(".lib-switch CSS must not hardcode '#' colors or low-contrast dark var(--accent), got:\n%s", swCSS)
	}
	for _, want := range []string{".acct-blur", ".field-in.acct-input-masked:not(:focus)"} {
		if !strings.Contains(appCSS, want) {
			t.Errorf("/app.css missing account masking selector %q", want)
		}
	}
}
