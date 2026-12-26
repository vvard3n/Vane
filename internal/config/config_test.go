package config

import (
	"os"
	"path/filepath"
	"strings"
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

func TestDefaultConfigPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", "")

	got, err := DefaultConfigPath()
	if err != nil {
		t.Fatalf("DefaultConfigPath: %v", err)
	}
	want := filepath.Join(home, ".config", "vane", "config.json")
	if got != want {
		t.Fatalf("DefaultConfigPath() = %q, want %q", got, want)
	}

	xdg := filepath.Join(t.TempDir(), "custom-xdg")
	t.Setenv("XDG_CONFIG_HOME", xdg)
	got, err = DefaultConfigPath()
	if err != nil {
		t.Fatalf("DefaultConfigPath with XDG_CONFIG_HOME: %v", err)
	}
	want = filepath.Join(xdg, "vane", "config.json")
	if got != want {
		t.Fatalf("DefaultConfigPath() with XDG_CONFIG_HOME = %q, want %q", got, want)
	}
}

func TestMigrateLegacyConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))

	legacyDir, err := os.UserConfigDir()
	if err != nil {
		t.Fatalf("os.UserConfigDir: %v", err)
	}
	legacyVane := filepath.Join(legacyDir, "Vane")
	if err := os.MkdirAll(filepath.Join(legacyVane, "rulesets"), 0o700); err != nil {
		t.Fatalf("mkdir legacy: %v", err)
	}
	legacyData := []byte(`{"server":"legacy.example.com","listen_addr":"127.0.0.1:10808"}`)
	if err := os.WriteFile(filepath.Join(legacyVane, "config.json"), legacyData, 0o600); err != nil {
		t.Fatalf("write legacy config: %v", err)
	}
	if err := os.WriteFile(filepath.Join(legacyVane, "rulesets", "test.list"), []byte("DOMAIN,a.com\n"), 0o600); err != nil {
		t.Fatalf("write legacy ruleset: %v", err)
	}

	newPath := filepath.Join(home, ".config", "vane", "config.json")
	from, migrated, err := MigrateLegacyConfig(newPath)
	if err != nil {
		t.Fatalf("MigrateLegacyConfig: %v", err)
	}
	if !migrated || from != legacyVane {
		t.Fatalf("expected migrated=true from=%q, got migrated=%v from=%q", legacyVane, migrated, from)
	}
	gotData, err := os.ReadFile(newPath)
	if err != nil || string(gotData) != string(legacyData) {
		t.Fatalf("migrated config mismatch: err=%v data=%q", err, string(gotData))
	}
	if rs, err := os.ReadFile(filepath.Join(home, ".config", "vane", "rulesets", "test.list")); err != nil || string(rs) != "DOMAIN,a.com\n" {
		t.Fatalf("migrated ruleset mismatch: err=%v data=%q", err, string(rs))
	}
	// Legacy file must remain intact.
	if _, err := os.Stat(filepath.Join(legacyVane, "config.json")); err != nil {
		t.Fatalf("expected legacy config preserved, got %v", err)
	}

	// Second call skips because target already exists.
	_, migrated2, err := MigrateLegacyConfig(newPath)
	if err != nil || migrated2 {
		t.Fatalf("expected second migration skipped, got migrated=%v err=%v", migrated2, err)
	}
}

func TestUpdatePreferenceDefaultsAndRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"server":"vpn.example.com"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.IsUpdateAuto() || !cfg.IsUpdateAutoDownload() || !cfg.IsUpdateShowPill() || cfg.UpdateAutoRestart || cfg.EffectiveUpdateInterval() != 360 || cfg.EffectiveWhatsNewWhen() != WhatsNewBefore {
		t.Fatalf("unexpected update defaults: auto=%v dl=%v pill=%v restart=%v interval=%d wn=%q",
			cfg.IsUpdateAuto(), cfg.IsUpdateAutoDownload(), cfg.IsUpdateShowPill(), cfg.UpdateAutoRestart, cfg.EffectiveUpdateInterval(), cfg.EffectiveWhatsNewWhen())
	}

	f := false
	cfg.UpdateAuto = &f
	cfg.UpdateAutoDownload = &f
	cfg.UpdateShowPill = &f
	cfg.UpdateAutoRestart = true
	cfg.UpdateIntervalMin = 30
	cfg.WhatsNewWhen = WhatsNewAfter
	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load round-trip: %v", err)
	}
	if loaded.IsUpdateAuto() || loaded.IsUpdateAutoDownload() || loaded.IsUpdateShowPill() || !loaded.UpdateAutoRestart || loaded.EffectiveUpdateInterval() != 30 || loaded.EffectiveWhatsNewWhen() != WhatsNewAfter {
		t.Fatalf("round-trip mismatch: auto=%v dl=%v pill=%v restart=%v interval=%d wn=%q",
			loaded.IsUpdateAuto(), loaded.IsUpdateAutoDownload(), loaded.IsUpdateShowPill(), loaded.UpdateAutoRestart, loaded.EffectiveUpdateInterval(), loaded.EffectiveWhatsNewWhen())
	}

	// Invalid values normalize to defaults.
	loaded.UpdateIntervalMin = 99
	loaded.WhatsNewWhen = "invalid"
	loaded.Normalize()
	if loaded.EffectiveUpdateInterval() != 360 || loaded.EffectiveWhatsNewWhen() != WhatsNewBefore {
		t.Fatalf("expected invalid update prefs normalized, got interval=%d wn=%q", loaded.EffectiveUpdateInterval(), loaded.EffectiveWhatsNewWhen())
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

func TestProfileFallbackDirectDefaultAndRoundTrip(t *testing.T) {
	def := DefaultConfig()
	if def.FallbackDirect {
		t.Fatalf("expected default FallbackDirect=false")
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	legacyJSON := `{
		"profiles": [
			{"id": "a", "name": "Alpha", "server": "a.example.com"},
			{"id": "b", "name": "Beta", "server": "b.example.com"}
		],
		"active_profile_id": "a"
	}`
	if err := os.WriteFile(path, []byte(legacyJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load legacy: %v", err)
	}
	if cfg.Profiles[0].FallbackDirect || cfg.Profiles[1].FallbackDirect || cfg.FallbackDirect {
		t.Fatalf("expected FallbackDirect=false by default on legacy profiles")
	}

	// Each profile stores FallbackDirect independently; top-level mirrors active profile.
	cfg.Profiles[0].FallbackDirect = true
	cfg.Profiles[1].FallbackDirect = false
	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load round-trip: %v", err)
	}
	if !loaded.Profiles[0].FallbackDirect || loaded.Profiles[1].FallbackDirect || !loaded.FallbackDirect {
		t.Fatalf("unexpected FallbackDirect round-trip: p0=%v p1=%v top=%v",
			loaded.Profiles[0].FallbackDirect, loaded.Profiles[1].FallbackDirect, loaded.FallbackDirect)
	}

	if _, err := loaded.SetActiveProfile("b"); err != nil {
		t.Fatalf("SetActiveProfile: %v", err)
	}
	if loaded.FallbackDirect {
		t.Fatalf("expected top-level FallbackDirect synced to false for active profile b")
	}
}

func TestMaskAccountsDefaultAndRoundTrip(t *testing.T) {
	def := DefaultConfig()
	if def.MaskAccounts {
		t.Fatalf("expected default MaskAccounts=false")
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	legacyJSON := `{
		"profiles": [
			{"id": "a", "name": "Alpha", "server": "a.example.com", "username": "18680809595"}
		],
		"active_profile_id": "a"
	}`
	if err := os.WriteFile(path, []byte(legacyJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load legacy: %v", err)
	}
	if cfg.MaskAccounts {
		t.Fatalf("expected MaskAccounts=false when omitted in legacy config")
	}

	cfg.MaskAccounts = true
	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save with MaskAccounts=true: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat saved config: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected 0600 permissions, got %o", perm)
	}

	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load round-trip: %v", err)
	}
	if !loaded.MaskAccounts {
		t.Fatalf("expected MaskAccounts=true after round-trip")
	}

	loaded.MaskAccounts = false
	if err := Save(path, loaded); err != nil {
		t.Fatalf("Save with MaskAccounts=false: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if strings.Contains(string(raw), "mask_accounts") {
		t.Fatalf("expected mask_accounts omitted when false, got:\n%s", string(raw))
	}
}
