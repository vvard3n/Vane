package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"vane/internal/config"
	"vane/internal/tunnel"
)

func TestControlAPI(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:0"

	mgr, err := tunnel.NewManager(cfgPath, cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Shutdown()

	const tok = "secret-token-123"
	srv := NewServer(mgr, tok)

	// 1. Unauthorized request must fail
	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}

	// 2. Authorized status request
	req = httptest.NewRequest(http.MethodGet, "/api/status", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 status, got %d: %s", rec.Code, rec.Body.String())
	}

	// 3. Update config and verify proxy snippet generation
	updated := cfg
	updated.ListenAddr = "127.0.0.1:10899"
	updated.Rules = []config.Rule{
		{Type: "DOMAIN-SUFFIX", Value: "corp.example.com", Enabled: true},
		{Type: "IP-CIDR", Value: "10.99.0.0/16", Enabled: true},
	}
	body, _ := json.Marshal(updated)
	req = httptest.NewRequest(http.MethodPut, "/api/config", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 PUT /api/config, got %d: %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/proxy-config", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 GET /api/proxy-config, got %d", rec.Code)
	}
	var snip struct {
		Snippet     string `json:"snippet"`
		YAMLSnippet string `json:"yaml_snippet"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &snip); err != nil {
		t.Fatalf("decode proxy snippet: %v", err)
	}
	if !strings.Contains(snip.Snippet, "Vane = socks5, 127.0.0.1, 10899") ||
		!strings.Contains(snip.Snippet, "[Proxy Group]") ||
		!strings.Contains(snip.Snippet, "Vane-Mode = select, Vane, DIRECT") ||
		!strings.Contains(snip.Snippet, "DOMAIN-SUFFIX, corp.example.com, Vane-Mode") ||
		!strings.Contains(snip.Snippet, "IP-CIDR, 10.99.0.0/16, Vane-Mode, no-resolve") {
		t.Fatalf("unexpected proxy snippet:\n%s", snip.Snippet)
	}
	for _, want := range []string{
		"proxies:",
		"name: Vane",
		"type: socks5",
		"server: 127.0.0.1",
		"port: 10899",
		"udp: false",
		"proxy-groups:",
		"name: Vane-Mode",
		"type: select",
		"- DOMAIN-SUFFIX,corp.example.com,Vane-Mode",
		"- IP-CIDR,10.99.0.0/16,Vane-Mode,no-resolve",
	} {
		if !strings.Contains(snip.YAMLSnippet, want) {
			t.Fatalf("unexpected yaml proxy snippet (missing %q):\n%s", want, snip.YAMLSnippet)
		}
	}

	// 4. Multi-profile save, activate, and quick password update
	updated.Profiles = []config.VPNProfile{
		{ID: "p-office", Name: "公司主线", Server: "vpn1.example.com", AuthMode: config.AuthModeEAP, Username: "alice", Password: "old"},
		{ID: "p-backup", Name: "备用线路", Server: "vpn2.example.com", AuthMode: config.AuthModeEAP, Username: "bob", Password: "p2"},
	}
	updated.ActiveProfileID = "p-office"
	body, _ = json.Marshal(updated)
	req = httptest.NewRequest(http.MethodPut, "/api/config", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 PUT multi-profile config, got %d: %s", rec.Code, rec.Body.String())
	}

	// Activate backup profile (without dialing)
	req = httptest.NewRequest(http.MethodPost, "/api/profiles/activate", strings.NewReader(`{"id":"p-backup","reconnect":false}`))
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 activate profile, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := mgr.Config(); got.ActiveProfileID != "p-backup" || got.Server != "vpn2.example.com" {
		t.Fatalf("expected active profile p-backup/vpn2.example.com, got %q/%q", got.ActiveProfileID, got.Server)
	}

	// Quick password update on active profile
	req = httptest.NewRequest(http.MethodPost, "/api/profiles/password", strings.NewReader(`{"password":"daily-new-pass","reconnect":false}`))
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 update password, got %d: %s", rec.Code, rec.Body.String())
	}
	gotCfg := mgr.Config()
	if gotCfg.Password != "daily-new-pass" || gotCfg.ActiveProfile().Password != "daily-new-pass" || gotCfg.ActiveProfile().PasswordUpdatedAt == "" {
		t.Fatalf("password update did not sync cleanly: active=%+v", gotCfg.ActiveProfile())
	}

	// 5. AnyConnect profile save and activate round-trip
	updated.Profiles = append(updated.Profiles, config.VPNProfile{
		ID:                 "p-ac",
		Name:               "AnyConnect 网关",
		Protocol:           config.ProtocolAnyConnect,
		Server:             "ac.example.com:443",
		AuthGroup:          "Engineering",
		Cookie:             "webvpn-tok",
		InsecureSkipVerify: true,
	})
	body, _ = json.Marshal(updated)
	req = httptest.NewRequest(http.MethodPut, "/api/config", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 PUT AnyConnect profile, got %d: %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/api/profiles/activate", strings.NewReader(`{"id":"p-ac","reconnect":false}`))
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 activate AnyConnect profile, got %d: %s", rec.Code, rec.Body.String())
	}
	acCfg := mgr.Config()
	if acCfg.ActiveProfileID != "p-ac" || acCfg.Protocol != config.ProtocolAnyConnect || acCfg.AuthGroup != "Engineering" || !acCfg.InsecureSkipVerify {
		t.Fatalf("unexpected active AnyConnect config: %+v", acCfg.ActiveProfile())
	}

	// 6. Per-profile connect/disconnect method checks and unknown profile error.
	req = httptest.NewRequest(http.MethodGet, "/api/profiles/connect", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 on GET /api/profiles/connect, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/profiles/disconnect", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 on GET /api/profiles/disconnect, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/profiles/disconnect", strings.NewReader(`{"id":"does-not-exist"}`))
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 disconnecting unknown profile, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestRuleSetsAPI(t *testing.T) {
	rsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("DOMAIN-SUFFIX,api-tiger.test\n"))
	}))
	defer rsSrv.Close()

	rsURL := rsSrv.URL + "/tiger.list"
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:0"
	cfg.Rules = []config.Rule{
		{Type: "RULE-SET", Value: rsURL, Comment: "Tiger", Enabled: true},
	}

	mgr, err := tunnel.NewManager(cfgPath, cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Shutdown()
	mgr.SetRuleSetHTTPClient(rsSrv.Client())

	const tok = "tok-rs"
	srv := NewServer(mgr, tok)

	// Method check
	req := httptest.NewRequest(http.MethodPost, "/api/rulesets", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 on POST /api/rulesets, got %d", rec.Code)
	}

	// Non-whitelisted URL must return 400
	req = httptest.NewRequest(http.MethodPost, "/api/rulesets/refresh", strings.NewReader(`{"url":"https://unconfigured.example.com/x.list","force":true}`))
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unconfigured rule-set URL, got %d: %s", rec.Code, rec.Body.String())
	}

	// Valid refresh succeeds
	req = httptest.NewRequest(http.MethodPost, "/api/rulesets/refresh", strings.NewReader(`{"url":"`+rsURL+`"}`))
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on refresh, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"rule_count":1`) {
		t.Fatalf("expected rule_count:1 in response, got %s", rec.Body.String())
	}

	// GET /api/rulesets returns loaded status
	req = httptest.NewRequest(http.MethodGet, "/api/rulesets", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), rsURL) {
		t.Fatalf("unexpected GET /api/rulesets: %d %s", rec.Code, rec.Body.String())
	}
}

func TestRuleHitsResetAPI(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:0"
	cfg.Rules = []config.Rule{
		{Type: "DOMAIN-KEYWORD", Value: "corp", Enabled: true},
	}

	mgr, err := tunnel.NewManager(cfgPath, cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Shutdown()

	mgr.Decide("git.corp.local")
	if hits := mgr.Status().RuleHits; len(hits) != 1 || hits[0] != 1 {
		t.Fatalf("expected initial hit count [1], got %v", hits)
	}

	const tok = "tok-hits"
	srv := NewServer(mgr, tok)

	// GET must return 405
	req := httptest.NewRequest(http.MethodGet, "/api/rules/hits/reset", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 on GET /api/rules/hits/reset, got %d", rec.Code)
	}

	// POST resets hit counters and returns updated status snapshot
	req = httptest.NewRequest(http.MethodPost, "/api/rules/hits/reset", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on POST /api/rules/hits/reset, got %d: %s", rec.Code, rec.Body.String())
	}
	var st tunnel.StatusSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("unmarshal status: %v", err)
	}
	if len(st.RuleHits) != 1 || st.RuleHits[0] != 0 {
		t.Fatalf("expected reset rule_hits [0], got %v", st.RuleHits)
	}
}
