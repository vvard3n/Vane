package config

import (
	"os"
	"path/filepath"
	"testing"

	"vane/internal/fonts"
)

func TestLegacySingleProfileMigration(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")

	legacyJSON := `{
  "server": "mynet.example.com",
  "remote_id": "mynet.example.com",
  "auth_mode": "eap",
  "username": "alice",
  "password": "secret-password",
  "outbound_interface": "en0",
  "listen_addr": "127.0.0.1:10808",
  "routing_mode": "vpn_only",
  "auto_reconnect": true,
  "rules": []
}`
	if err := os.WriteFile(path, []byte(legacyJSON), 0o600); err != nil {
		t.Fatalf("write legacy config: %v", err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.Profiles) != 1 {
		t.Fatalf("expected 1 migrated profile, got %d", len(cfg.Profiles))
	}
	p := cfg.ActiveProfile()
	if p.Protocol != ProtocolIKEv2 {
		t.Fatalf("expected migrated protocol %q, got %q", ProtocolIKEv2, p.Protocol)
	}
	if p.Server != "mynet.example.com" || p.Username != "alice" || p.Password != "secret-password" || p.OutboundInterface != "en0" {
		t.Fatalf("unexpected migrated profile: %+v", p)
	}
	if cfg.ActiveProfileID != p.ID {
		t.Fatalf("active_profile_id mismatch: %q vs %q", cfg.ActiveProfileID, p.ID)
	}
	if cfg.Theme != ThemeSystem || cfg.TextSize != 100 || !cfg.IsLightweightMode() || cfg.ShowInDock != DockWhenOpen || cfg.TrayClick != TrayClickPanel || cfg.TrayRateMode != TrayRateConnected {
		t.Fatalf("unexpected UI defaults on migrated config: theme=%q size=%d lw=%v dock=%q tray=%q rate=%q",
			cfg.Theme, cfg.TextSize, cfg.IsLightweightMode(), cfg.ShowInDock, cfg.TrayClick, cfg.TrayRateMode)
	}
}

func TestRoutingModeGlobalAndTrayRateMode(t *testing.T) {
	// DefaultConfig sets TrayRateMode to connected.
	def := DefaultConfig()
	if def.TrayRateMode != TrayRateConnected {
		t.Fatalf("expected default TrayRateMode=%q, got %q", TrayRateConnected, def.TrayRateMode)
	}
	if def.RoutingMode != RoutingModeVPNOnly {
		t.Fatalf("expected default RoutingMode=%q, got %q", RoutingModeVPNOnly, def.RoutingMode)
	}

	// Normalize preserves valid values and falls back on invalid ones.
	cfg := DefaultConfig()
	cfg.RoutingMode = RoutingModeGlobal
	cfg.TrayRateMode = TrayRateAlways
	cfg.Normalize()
	if cfg.RoutingMode != RoutingModeGlobal || cfg.TrayRateMode != TrayRateAlways {
		t.Fatalf("expected valid values preserved, got routing=%q rate=%q", cfg.RoutingMode, cfg.TrayRateMode)
	}

	cfg.TrayRateMode = TrayRateOff
	cfg.Normalize()
	if cfg.TrayRateMode != TrayRateOff {
		t.Fatalf("expected TrayRateOff preserved, got %q", cfg.TrayRateMode)
	}

	cfg.RoutingMode = "invalid_mode"
	cfg.TrayRateMode = "invalid_rate"
	cfg.Normalize()
	if cfg.RoutingMode != RoutingModeVPNOnly || cfg.TrayRateMode != TrayRateConnected {
		t.Fatalf("expected invalid values normalized to defaults, got routing=%q rate=%q", cfg.RoutingMode, cfg.TrayRateMode)
	}

	// Save and Load round-trip.
	path := filepath.Join(t.TempDir(), "config.json")
	cfg.RoutingMode = RoutingModeGlobal
	cfg.TrayRateMode = TrayRateOff
	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.RoutingMode != RoutingModeGlobal || loaded.TrayRateMode != TrayRateOff {
		t.Fatalf("round-trip mismatch: routing=%q rate=%q", loaded.RoutingMode, loaded.TrayRateMode)
	}
}

func TestResolveConfigPathMigratesLegacy(t *testing.T) {
	// Case 1: Only legacy exists -> copied to Vane/config.json with 0600, legacy kept intact.
	base1 := t.TempDir()
	legacyDir := filepath.Join(base1, "IKEv2Bridge")
	if err := os.MkdirAll(legacyDir, 0o700); err != nil {
		t.Fatalf("mkdir legacy: %v", err)
	}
	legacyPath := filepath.Join(legacyDir, "config.json")
	legacyData := []byte(`{"server":"legacy.example.com"}`)
	if err := os.WriteFile(legacyPath, legacyData, 0o600); err != nil {
		t.Fatalf("write legacy: %v", err)
	}

	got, err := resolveConfigPath(base1)
	if err != nil {
		t.Fatalf("resolveConfigPath(base1): %v", err)
	}
	want := filepath.Join(base1, "Vane", "config.json")
	if got != want {
		t.Fatalf("got path %q, want %q", got, want)
	}
	migratedData, err := os.ReadFile(want)
	if err != nil {
		t.Fatalf("read migrated: %v", err)
	}
	if string(migratedData) != string(legacyData) {
		t.Fatalf("migrated content mismatch: %q", string(migratedData))
	}
	info, err := os.Stat(want)
	if err != nil {
		t.Fatalf("stat migrated: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("migrated perm = %o, want 0600", perm)
	}
	if _, err := os.Stat(legacyPath); err != nil {
		t.Fatalf("expected legacy backup to remain: %v", err)
	}

	// Case 2: Both exist -> keep Vane/config.json untouched.
	newData := []byte(`{"server":"vane.example.com"}`)
	if err := os.WriteFile(want, newData, 0o600); err != nil {
		t.Fatalf("overwrite new config: %v", err)
	}
	got2, err := resolveConfigPath(base1)
	if err != nil {
		t.Fatalf("resolveConfigPath(base1 existing): %v", err)
	}
	if got2 != want {
		t.Fatalf("got path %q, want %q", got2, want)
	}
	checkData, err := os.ReadFile(want)
	if err != nil {
		t.Fatalf("read existing new config: %v", err)
	}
	if string(checkData) != string(newData) {
		t.Fatalf("existing new config was overwritten: %q", string(checkData))
	}

	// Case 3: Neither exists -> returns Vane/config.json without creating files.
	base3 := t.TempDir()
	got3, err := resolveConfigPath(base3)
	if err != nil {
		t.Fatalf("resolveConfigPath(base3): %v", err)
	}
	want3 := filepath.Join(base3, "Vane", "config.json")
	if got3 != want3 {
		t.Fatalf("got path %q, want %q", got3, want3)
	}
}

func TestAnyConnectProfileValidationAndRoundTrip(t *testing.T) {
	// Missing credentials and cookie must fail validation.
	p := VPNProfile{
		Name:     "Corp AnyConnect",
		Protocol: " AnyConnect ",
		Server:   " vpn.corp.example.com:443 ",
	}
	p.Normalize()
	if p.Protocol != ProtocolAnyConnect {
		t.Fatalf("expected normalized protocol %q, got %q", ProtocolAnyConnect, p.Protocol)
	}
	if p.Server != "vpn.corp.example.com:443" {
		t.Fatalf("expected trimmed server, got %q", p.Server)
	}
	if err := p.ValidateForConnect(); err == nil {
		t.Fatalf("expected validation error without credentials or cookie")
	}

	// Cookie mode passes without username/password.
	pCookie := p
	pCookie.Cookie = "webvpn=abc123"
	if err := pCookie.ValidateForConnect(); err != nil {
		t.Fatalf("expected cookie profile to validate, got %v", err)
	}

	// Username/password mode passes without cookie.
	pCred := p
	pCred.AuthGroup = "Engineering"
	pCred.Username = "alice"
	pCred.Password = "secret"
	pCred.InsecureSkipVerify = true
	pCred.UserAgent = "AnyConnect Test 1.0"
	if err := pCred.ValidateForConnect(); err != nil {
		t.Fatalf("expected credentials profile to validate, got %v", err)
	}

	// Unsupported protocol fails explicitly.
	pBad := VPNProfile{Protocol: "pptp", Server: "vpn.example.com"}
	if err := pBad.ValidateForConnect(); err == nil {
		t.Fatalf("expected validation error for unsupported protocol")
	}

	// Save and Load round-trip preserves AnyConnect fields.
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg := DefaultConfig()
	cfg.Profiles = []VPNProfile{pCred}
	cfg.ActiveProfileID = pCred.ID
	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	got := loaded.ActiveProfile()
	if got.Protocol != ProtocolAnyConnect || got.AuthGroup != "Engineering" || !got.InsecureSkipVerify || got.UserAgent != "AnyConnect Test 1.0" {
		t.Fatalf("unexpected round-tripped AnyConnect profile: %+v", got)
	}
	if loaded.Protocol != ProtocolAnyConnect || loaded.AuthGroup != "Engineering" {
		t.Fatalf("top-level synced fields mismatch: protocol=%q group=%q", loaded.Protocol, loaded.AuthGroup)
	}
}

func TestNewSettingsFieldsDefaultsAndRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")

	// Legacy config missing new fields gets expected defaults.
	if err := os.WriteFile(path, []byte(`{"server":"old.example.com"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load legacy: %v", err)
	}
	if cfg.Lang != LangSystem || cfg.UIFont != nil || !cfg.IsConfirmQuit() || !cfg.IsShowWindowOnStart() {
		t.Fatalf("unexpected defaults: lang=%q font=%+v confirm=%v show=%v",
			cfg.Lang, cfg.UIFont, cfg.IsConfirmQuit(), cfg.IsShowWindowOnStart())
	}

	// Explicit false booleans, TextSize 150, valid UIFont, and Lang persist across Save/Load.
	f := false
	cfg.Lang = LangEN
	cfg.TextSize = 150
	cfg.ConfirmQuit = &f
	cfg.ShowWindowOnStart = &f
	cfg.UIFont = &fonts.Face{Family: "Inter", Name: "Medium", Weight: 500, Style: "normal", Stretch: 100}
	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load round-trip: %v", err)
	}
	if loaded.Lang != LangEN || loaded.TextSize != 150 || loaded.IsConfirmQuit() || loaded.IsShowWindowOnStart() {
		t.Fatalf("round-trip mismatch: lang=%q size=%d confirm=%v show=%v",
			loaded.Lang, loaded.TextSize, loaded.IsConfirmQuit(), loaded.IsShowWindowOnStart())
	}
	if loaded.UIFont == nil || loaded.UIFont.Family != "Inter" || loaded.UIFont.Weight != 500 {
		t.Fatalf("UIFont round-trip mismatch: %+v", loaded.UIFont)
	}

	// Invalid UIFont and invalid Lang normalize cleanly.
	loaded.Lang = "jp"
	loaded.UIFont = &fonts.Face{Family: "", Name: "Bad", Weight: 9999, Style: "bad"}
	loaded.Normalize()
	if loaded.Lang != LangSystem || loaded.UIFont != nil {
		t.Fatalf("expected invalid fields cleared: lang=%q font=%+v", loaded.Lang, loaded.UIFont)
	}
}

func TestRulePolicyAndProfileEnabledNormalize(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")

	// Legacy config without enabled/policy loads cleanly.
	legacyJSON := `{
		"profiles": [
			{"id": "a", "name": "Alpha", "server": "a.example.com"},
			{"id": "b", "name": "Beta", "server": "b.example.com"}
		],
		"active_profile_id": "a",
		"rules": [
			{"type": "DOMAIN-SUFFIX", "value": "a.internal", "enabled": true}
		]
	}`
	if err := os.WriteFile(path, []byte(legacyJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load legacy: %v", err)
	}
	if cfg.Profiles[0].Enabled || cfg.Profiles[1].Enabled {
		t.Fatalf("expected Enabled=false by default on legacy profiles")
	}
	if cfg.Rules[0].Policy != "" {
		t.Fatalf("expected empty Policy by default, got %q", cfg.Rules[0].Policy)
	}

	// Valid policy kept, dangling policy cleared, whitespace trimmed, Enabled persisted.
	cfg.Profiles[1].Enabled = true
	cfg.Rules = []Rule{
		{Type: "DOMAIN-SUFFIX", Value: "b.internal", Policy: " b ", Enabled: true},
		{Type: "DOMAIN-SUFFIX", Value: "gone.internal", Policy: "missing", Enabled: true},
	}
	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load round-trip: %v", err)
	}
	if !loaded.Profiles[1].Enabled || loaded.Profiles[0].Enabled {
		t.Fatalf("unexpected Enabled flags: %v, %v", loaded.Profiles[0].Enabled, loaded.Profiles[1].Enabled)
	}
	if loaded.Rules[0].Policy != "b" {
		t.Fatalf("expected valid policy trimmed & preserved as %q, got %q", "b", loaded.Rules[0].Policy)
	}
	if loaded.Rules[1].Policy != "" {
		t.Fatalf("expected dangling policy cleared, got %q", loaded.Rules[1].Policy)
	}
}
