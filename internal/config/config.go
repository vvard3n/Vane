package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"vane/internal/appdir"
	"vane/internal/fonts"
)

const (
	ProtocolIKEv2      = "ikev2"
	ProtocolAnyConnect = "anyconnect"

	DefaultAnyConnectUserAgent = "AnyConnect Darwin_ARM64 5.1.0"

	AuthModeEAP = "eap"
	AuthModePSK = "psk"

	RoutingModeVPNOnly    = "vpn_only"
	RoutingModeSplitRules = "split_rules"
	RoutingModeGlobal     = "global"

	TrayRateOff       = "off"
	TrayRateConnected = "connected"
	TrayRateAlways    = "always"

	ThemeSystem = "system"
	ThemeLight  = "light"
	ThemeDark   = "dark"

	DockWhenOpen = "when_open"
	DockAlways   = "always"
	DockNever    = "never"

	TrayClickPanel  = "panel"
	TrayClickWindow = "window"

	LangSystem = "system"
	LangZH     = "zh"
	LangEN     = "en"

	WhatsNewBefore = "before"
	WhatsNewAfter  = "after"
	WhatsNewOff    = "off"
)

// Rule represents a single split-tunneling rule.
// Supported types: DOMAIN, DOMAIN-SUFFIX, DOMAIN-KEYWORD, IP-CIDR, IP-CIDR6, RULE-SET.
type Rule struct {
	Type    string `json:"type"`
	Value   string `json:"value"`
	Policy  string `json:"policy,omitempty"`
	Comment string `json:"comment,omitempty"`
	Enabled bool   `json:"enabled"`
}

// VPNProfile represents a single named VPN connection profile.
type VPNProfile struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	Protocol           string `json:"protocol,omitempty"` // "ikev2" (default) or "anyconnect"
	Enabled            bool   `json:"enabled,omitempty"`
	Server             string `json:"server"`
	RemoteID           string `json:"remote_id"`
	LocalID            string `json:"local_id"`
	AuthMode           string `json:"auth_mode"` // "eap" (macOS Username) or "psk"
	AuthGroup          string `json:"auth_group,omitempty"`
	Username           string `json:"username"`
	Password           string `json:"password"`
	PSK                string `json:"psk"`
	Cookie             string `json:"cookie,omitempty"`
	InsecureSkipVerify bool   `json:"insecure_skip_verify,omitempty"`
	UserAgent          string `json:"user_agent,omitempty"`
	CACertPath         string `json:"ca_cert_path"`
	MTU                uint32 `json:"mtu"`
	RequestIPv6        bool   `json:"request_ipv6"`
	OutboundInterface  string `json:"outbound_interface"`
	DNSOverride        string `json:"dns_override"`
	AutoReconnect      bool   `json:"auto_reconnect"`
	FallbackDirect     bool   `json:"fallback_direct,omitempty"`
	PasswordUpdatedAt  string `json:"password_updated_at,omitempty"`
}

// Normalize cleans and fills defaults for a single VPN profile.
func (p *VPNProfile) Normalize() {
	p.ID = strings.TrimSpace(p.ID)
	if p.ID == "" {
		p.ID = newProfileID()
	}
	p.Name = strings.TrimSpace(p.Name)
	p.Protocol = strings.ToLower(strings.TrimSpace(p.Protocol))
	if p.Protocol != ProtocolAnyConnect {
		p.Protocol = ProtocolIKEv2
	}
	p.Server = strings.TrimSpace(p.Server)
	p.RemoteID = strings.TrimSpace(p.RemoteID)
	p.LocalID = strings.TrimSpace(p.LocalID)
	p.AuthGroup = strings.TrimSpace(p.AuthGroup)
	p.Username = strings.TrimSpace(p.Username)
	p.Cookie = strings.TrimSpace(p.Cookie)
	p.UserAgent = strings.TrimSpace(p.UserAgent)
	p.CACertPath = strings.TrimSpace(p.CACertPath)
	p.OutboundInterface = strings.TrimSpace(p.OutboundInterface)
	p.DNSOverride = strings.TrimSpace(p.DNSOverride)

	if p.Name == "" {
		if p.Server != "" {
			p.Name = p.Server
		} else {
			p.Name = "默认配置"
		}
	}
	if p.AuthMode != AuthModePSK {
		p.AuthMode = AuthModeEAP
	}
	if p.MTU == 0 {
		p.MTU = 1400
	}
}

// ValidateForConnect checks whether this profile has enough fields to dial its configured protocol.
func (p VPNProfile) ValidateForConnect() error {
	if strings.TrimSpace(p.Server) == "" {
		return errors.New("server address is required")
	}
	proto := strings.ToLower(strings.TrimSpace(p.Protocol))
	if proto == "" {
		proto = ProtocolIKEv2
	}
	switch proto {
	case ProtocolIKEv2:
		switch p.AuthMode {
		case AuthModeEAP:
			if p.Username == "" || p.Password == "" {
				return errors.New("username and password are required for Username (EAP) authentication")
			}
		case AuthModePSK:
			if p.PSK == "" {
				return errors.New("pre-shared key is required for PSK authentication")
			}
			if p.LocalID == "" {
				return errors.New("local ID is required for PSK authentication")
			}
		default:
			return fmt.Errorf("unsupported auth_mode %q", p.AuthMode)
		}
	case ProtocolAnyConnect:
		if strings.TrimSpace(p.Cookie) != "" {
			return nil
		}
		if p.Username == "" || p.Password == "" {
			return errors.New("username and password (or session cookie) are required for AnyConnect authentication")
		}
	default:
		return fmt.Errorf("unsupported protocol %q", p.Protocol)
	}
	return nil
}

func newProfileID() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("p-%d", time.Now().UnixNano())
	}
	return "p-" + hex.EncodeToString(b[:])
}

// Config is the persisted application configuration.
type Config struct {
	// Active VPN connection settings (synced from active profile; also kept for legacy migration)
	Protocol           string `json:"protocol,omitempty"`
	Server             string `json:"server"`
	RemoteID           string `json:"remote_id"`
	LocalID            string `json:"local_id"`
	AuthMode           string `json:"auth_mode"` // "eap" (macOS Username) or "psk"
	AuthGroup          string `json:"auth_group,omitempty"`
	Username           string `json:"username"`
	Password           string `json:"password"`
	PSK                string `json:"psk"`
	Cookie             string `json:"cookie,omitempty"`
	InsecureSkipVerify bool   `json:"insecure_skip_verify,omitempty"`
	UserAgent          string `json:"user_agent,omitempty"`
	CACertPath         string `json:"ca_cert_path"`
	MTU                uint32 `json:"mtu"`
	RequestIPv6        bool   `json:"request_ipv6"`

	// Multi-profile VPN connection list
	Profiles        []VPNProfile `json:"profiles"`
	ActiveProfileID string       `json:"active_profile_id"`

	// Network interface binding (for dual-NIC setups: e.g. Ethernet for VPN, Wi-Fi for direct)
	OutboundInterface string `json:"outbound_interface"` // "" = auto (system default), e.g. "en7"
	DirectInterface   string `json:"direct_interface"`   // "" = auto, optional interface for direct traffic in split mode

	// Local proxy & DNS settings
	ListenAddr     string `json:"listen_addr"`  // Mixed SOCKS5 + HTTP proxy, default "127.0.0.1:10808"
	DNSOverride    string `json:"dns_override"` // Optional in-tunnel DNS server (empty = use VPN pushed DNS)
	RoutingMode    string `json:"routing_mode"` // "vpn_only" (external proxy router), "split_rules" (built-in rules), or "global" (all via VPN + system proxy)
	AutoReconnect  bool   `json:"auto_reconnect"`
	FallbackDirect bool   `json:"fallback_direct,omitempty"`
	VerboseLog     bool   `json:"verbose_log"`

	// Split-tunnel rules (used when RoutingMode == "split_rules", also used to generate proxy rule snippet)
	Rules []Rule `json:"rules"`

	// Desktop UI & appearance preferences (Magpie quiet surface design system)
	Theme              string      `json:"theme,omitempty"`                // "system", "light", "dark"
	Accent             string      `json:"accent,omitempty"`               // "" (default indigo) or preset key
	HighContrast       bool        `json:"high_contrast,omitempty"`        // stronger hairlines and text contrast
	ReduceMotion       bool        `json:"reduce_motion,omitempty"`        // suppress slide/spring transitions
	TextSize           int         `json:"text_size,omitempty"`            // 100, 110, 115, 120, 125, 150
	Lang               string      `json:"lang,omitempty"`                 // "system", "zh", "en"
	UIFont             *fonts.Face `json:"ui_font,omitempty"`              // nil = system default
	ConfirmQuit        *bool       `json:"confirm_quit,omitempty"`         // default true: confirm before quitting
	ShowWindowOnStart  *bool       `json:"show_window_on_start,omitempty"` // default true: show main window on normal launch
	LightweightMode    *bool       `json:"lightweight_mode,omitempty"`     // default true: release hidden WebViews after ~1 min idle to reclaim memory
	ShowInDock         string      `json:"show_in_dock,omitempty"`         // "when_open", "always", "never"
	TrayClick          string      `json:"tray_click,omitempty"`           // "panel", "window"
	TrayRateMode       string      `json:"tray_rate_mode,omitempty"`       // "off", "connected", "always"
	UpdateSkipVersion  string      `json:"update_skip_version,omitempty"`  // version hidden from top-bar update pill
	UpdateSkipUntil    string      `json:"update_skip_until,omitempty"`    // RFC3339 expiry for update pill skip
	UpdateAuto         *bool       `json:"update_auto,omitempty"`          // default true: check for updates automatically
	UpdateIntervalMin  int         `json:"update_interval_min,omitempty"`  // 30, 60, 360 (default), 1440
	UpdateAutoDownload *bool       `json:"update_auto_download,omitempty"` // default true: download found updates automatically
	UpdateAutoRestart  bool        `json:"update_auto_restart,omitempty"`  // default false: restart automatically once downloaded & idle
	UpdateShowPill     *bool       `json:"update_show_pill,omitempty"`     // default true: show top-bar update pill
	WhatsNewWhen       string      `json:"whats_new_when,omitempty"`       // "before" (default), "after", "off"
	MaskAccounts       bool        `json:"mask_accounts,omitempty"`        // default false: blur/redact account usernames across views
}

func boolPtr(v bool) *bool { return &v }

// IsLightweightMode returns whether lightweight mode is enabled (defaults to true).
func (c Config) IsLightweightMode() bool {
	if c.LightweightMode == nil {
		return true
	}
	return *c.LightweightMode
}

// IsConfirmQuit returns whether quitting asks for confirmation (defaults to true).
func (c Config) IsConfirmQuit() bool {
	if c.ConfirmQuit == nil {
		return true
	}
	return *c.ConfirmQuit
}

// IsShowWindowOnStart returns whether normal launches show the main window (defaults to true).
func (c Config) IsShowWindowOnStart() bool {
	if c.ShowWindowOnStart == nil {
		return true
	}
	return *c.ShowWindowOnStart
}

// IsUpdateAuto returns whether automatic background update checks are enabled (defaults to true).
func (c Config) IsUpdateAuto() bool {
	if c.UpdateAuto == nil {
		return true
	}
	return *c.UpdateAuto
}

// IsUpdateAutoDownload returns whether found updates are downloaded automatically (defaults to true).
func (c Config) IsUpdateAutoDownload() bool {
	if c.UpdateAutoDownload == nil {
		return true
	}
	return *c.UpdateAutoDownload
}

// IsUpdateShowPill returns whether the top-bar update pill is enabled (defaults to true).
func (c Config) IsUpdateShowPill() bool {
	if c.UpdateShowPill == nil {
		return true
	}
	return *c.UpdateShowPill
}

// EffectiveUpdateInterval returns the normalized update check interval in minutes (default 360).
func (c Config) EffectiveUpdateInterval() int {
	switch c.UpdateIntervalMin {
	case 30, 60, 360, 1440:
		return c.UpdateIntervalMin
	default:
		return 360
	}
}

// EffectiveWhatsNewWhen returns when release notes are shown automatically (default "before").
func (c Config) EffectiveWhatsNewWhen() string {
	switch c.WhatsNewWhen {
	case WhatsNewAfter, WhatsNewOff:
		return c.WhatsNewWhen
	default:
		return WhatsNewBefore
	}
}

// DefaultConfig returns a sensible default configuration.
// Profiles is intentionally left nil so Load() can migrate legacy single-profile configs seamlessly.
func DefaultConfig() Config {
	return Config{
		Protocol:           ProtocolIKEv2,
		AuthMode:           AuthModeEAP,
		MTU:                1400,
		RequestIPv6:        false,
		ListenAddr:         "127.0.0.1:10808",
		RoutingMode:        RoutingModeVPNOnly,
		AutoReconnect:      true,
		Theme:              ThemeSystem,
		TextSize:           100,
		Lang:               LangSystem,
		ConfirmQuit:        boolPtr(true),
		ShowWindowOnStart:  boolPtr(true),
		LightweightMode:    boolPtr(true),
		ShowInDock:         DockWhenOpen,
		TrayClick:          TrayClickPanel,
		TrayRateMode:       TrayRateConnected,
		UpdateAuto:         boolPtr(true),
		UpdateIntervalMin:  360,
		UpdateAutoDownload: boolPtr(true),
		UpdateAutoRestart:  false,
		UpdateShowPill:     boolPtr(true),
		WhatsNewWhen:       WhatsNewBefore,
		Rules: []Rule{
			{Type: "DOMAIN-SUFFIX", Value: "corp.internal", Comment: "Example internal domain", Enabled: false},
			{Type: "IP-CIDR", Value: "10.0.0.0/8", Comment: "Example private subnet", Enabled: false},
		},
	}
}

// DefaultConfigPath returns ~/.config/vane/config.json (or $XDG_CONFIG_HOME/vane/config.json).
func DefaultConfigPath() (string, error) {
	dir, err := appdir.ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

// MigrateLegacyConfig copies config.json and rulesets/ from the legacy UserConfigDir/Vane
// directory to newConfigPath when newConfigPath does not yet exist. Existing legacy files
// are preserved untouched.
func MigrateLegacyConfig(newConfigPath string) (string, bool, error) {
	if _, err := os.Stat(newConfigPath); err == nil {
		return "", false, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", false, fmt.Errorf("stat target config: %w", err)
	}

	legacyDir, err := appdir.LegacyConfigDir()
	if err != nil || legacyDir == "" {
		return "", false, nil
	}
	oldConfigPath := filepath.Join(legacyDir, "config.json")
	oldInfo, err := os.Stat(oldConfigPath)
	if err != nil || oldInfo.IsDir() {
		return "", false, nil
	}

	newDir := filepath.Dir(newConfigPath)
	if newDirInfo, err := os.Stat(newDir); err == nil {
		if oldDirInfo, oerr := os.Stat(legacyDir); oerr == nil && os.SameFile(newDirInfo, oldDirInfo) {
			return "", false, nil
		}
	}

	if err := os.MkdirAll(newDir, 0o700); err != nil {
		return "", false, fmt.Errorf("mkdir new config dir: %w", err)
	}

	if err := copyFileAtomic(oldConfigPath, newConfigPath, 0o600); err != nil {
		return "", false, fmt.Errorf("migrate config.json: %w", err)
	}

	// Best-effort copy of rulesets/ cache directory.
	oldRulesets := filepath.Join(legacyDir, "rulesets")
	if entries, err := os.ReadDir(oldRulesets); err == nil {
		newRulesets := filepath.Join(newDir, "rulesets")
		if os.MkdirAll(newRulesets, 0o700) == nil {
			for _, e := range entries {
				if e.IsDir() {
					continue
				}
				src := filepath.Join(oldRulesets, e.Name())
				dst := filepath.Join(newRulesets, e.Name())
				if _, statErr := os.Stat(dst); errors.Is(statErr, os.ErrNotExist) {
					_ = copyFileAtomic(src, dst, 0o600)
				}
			}
		}
	}

	return legacyDir, true, nil
}

func copyFileAtomic(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// Normalize fills empty defaults, migrates legacy single-profile fields into Profiles, and syncs active fields.
func (c *Config) Normalize() {
	c.Protocol = strings.ToLower(strings.TrimSpace(c.Protocol))
	if c.Protocol != ProtocolAnyConnect {
		c.Protocol = ProtocolIKEv2
	}
	c.Server = strings.TrimSpace(c.Server)
	c.RemoteID = strings.TrimSpace(c.RemoteID)
	c.LocalID = strings.TrimSpace(c.LocalID)
	c.AuthGroup = strings.TrimSpace(c.AuthGroup)
	c.Username = strings.TrimSpace(c.Username)
	c.Cookie = strings.TrimSpace(c.Cookie)
	c.UserAgent = strings.TrimSpace(c.UserAgent)
	c.CACertPath = strings.TrimSpace(c.CACertPath)
	c.OutboundInterface = strings.TrimSpace(c.OutboundInterface)
	c.DirectInterface = strings.TrimSpace(c.DirectInterface)
	c.ListenAddr = strings.TrimSpace(c.ListenAddr)
	c.DNSOverride = strings.TrimSpace(c.DNSOverride)
	c.ActiveProfileID = strings.TrimSpace(c.ActiveProfileID)
	c.UpdateSkipVersion = strings.TrimSpace(c.UpdateSkipVersion)
	c.UpdateSkipUntil = strings.TrimSpace(c.UpdateSkipUntil)

	if c.AuthMode != AuthModePSK {
		c.AuthMode = AuthModeEAP
	}
	if c.ListenAddr == "" {
		c.ListenAddr = "127.0.0.1:10808"
	}
	switch c.RoutingMode {
	case RoutingModeSplitRules, RoutingModeGlobal:
	default:
		c.RoutingMode = RoutingModeVPNOnly
	}
	if c.MTU == 0 {
		c.MTU = 1400
	}
	if c.Rules == nil {
		c.Rules = []Rule{}
	}
	switch c.Theme {
	case ThemeLight, ThemeDark:
	default:
		c.Theme = ThemeSystem
	}
	switch c.TextSize {
	case 100, 110, 115, 120, 125, 150:
	default:
		c.TextSize = 100
	}
	switch c.Lang {
	case LangZH, LangEN:
	default:
		c.Lang = LangSystem
	}
	if c.UIFont != nil && fonts.Validate(c.UIFont) != nil {
		c.UIFont = nil
	}
	if c.ConfirmQuit == nil {
		c.ConfirmQuit = boolPtr(true)
	}
	if c.ShowWindowOnStart == nil {
		c.ShowWindowOnStart = boolPtr(true)
	}
	if c.LightweightMode == nil {
		c.LightweightMode = boolPtr(true)
	}
	switch c.ShowInDock {
	case DockAlways, DockNever:
	default:
		c.ShowInDock = DockWhenOpen
	}
	switch c.TrayClick {
	case TrayClickWindow:
	default:
		c.TrayClick = TrayClickPanel
	}
	switch c.TrayRateMode {
	case TrayRateOff, TrayRateAlways:
	default:
		c.TrayRateMode = TrayRateConnected
	}
	if c.UpdateAuto == nil {
		c.UpdateAuto = boolPtr(true)
	}
	c.UpdateIntervalMin = c.EffectiveUpdateInterval()
	if c.UpdateAutoDownload == nil {
		c.UpdateAutoDownload = boolPtr(true)
	}
	if c.UpdateShowPill == nil {
		c.UpdateShowPill = boolPtr(true)
	}
	c.WhatsNewWhen = c.EffectiveWhatsNewWhen()

	// Migrate legacy top-level single-profile config into Profiles when Profiles is empty.
	if len(c.Profiles) == 0 {
		name := "默认配置"
		if c.Server != "" {
			name = c.Server
		}
		p := VPNProfile{
			ID:                 "default",
			Name:               name,
			Protocol:           c.Protocol,
			Server:             c.Server,
			RemoteID:           c.RemoteID,
			LocalID:            c.LocalID,
			AuthMode:           c.AuthMode,
			AuthGroup:          c.AuthGroup,
			Username:           c.Username,
			Password:           c.Password,
			PSK:                c.PSK,
			Cookie:             c.Cookie,
			InsecureSkipVerify: c.InsecureSkipVerify,
			UserAgent:          c.UserAgent,
			CACertPath:         c.CACertPath,
			MTU:                c.MTU,
			RequestIPv6:        c.RequestIPv6,
			OutboundInterface:  c.OutboundInterface,
			DNSOverride:        c.DNSOverride,
			AutoReconnect:      c.AutoReconnect,
			FallbackDirect:     c.FallbackDirect,
		}
		p.Normalize()
		c.Profiles = []VPNProfile{p}
		c.ActiveProfileID = p.ID
	} else {
		seen := make(map[string]bool, len(c.Profiles))
		for i := range c.Profiles {
			c.Profiles[i].Normalize()
			if seen[c.Profiles[i].ID] {
				c.Profiles[i].ID = newProfileID()
			}
			seen[c.Profiles[i].ID] = true
		}
	}

	idx := c.FindProfileIndex(c.ActiveProfileID)
	if idx < 0 {
		idx = 0
		c.ActiveProfileID = c.Profiles[0].ID
	}
	for i := range c.Rules {
		c.Rules[i].Type = strings.ToUpper(strings.TrimSpace(c.Rules[i].Type))
		c.Rules[i].Value = strings.TrimSpace(c.Rules[i].Value)
		c.Rules[i].Comment = strings.TrimSpace(c.Rules[i].Comment)
		pol := strings.TrimSpace(c.Rules[i].Policy)
		if pol != "" && c.FindProfileIndex(pol) < 0 {
			pol = ""
		}
		c.Rules[i].Policy = pol
	}
	c.syncFromActiveLocked(c.Profiles[idx])
}

func (c *Config) syncFromActiveLocked(p VPNProfile) {
	c.Protocol = p.Protocol
	c.Server = p.Server
	c.RemoteID = p.RemoteID
	c.LocalID = p.LocalID
	c.AuthMode = p.AuthMode
	c.AuthGroup = p.AuthGroup
	c.Username = p.Username
	c.Password = p.Password
	c.PSK = p.PSK
	c.Cookie = p.Cookie
	c.InsecureSkipVerify = p.InsecureSkipVerify
	c.UserAgent = p.UserAgent
	c.CACertPath = p.CACertPath
	c.MTU = p.MTU
	c.RequestIPv6 = p.RequestIPv6
	c.OutboundInterface = p.OutboundInterface
	c.DNSOverride = p.DNSOverride
	c.AutoReconnect = p.AutoReconnect
	c.FallbackDirect = p.FallbackDirect
}

// FindProfileIndex returns the slice index of the profile with id, or -1 if not found.
func (c Config) FindProfileIndex(id string) int {
	for i := range c.Profiles {
		if c.Profiles[i].ID == id {
			return i
		}
	}
	return -1
}

// ActiveProfile returns the currently active VPNProfile.
func (c Config) ActiveProfile() VPNProfile {
	if idx := c.FindProfileIndex(c.ActiveProfileID); idx >= 0 {
		return c.Profiles[idx]
	}
	if len(c.Profiles) > 0 {
		return c.Profiles[0]
	}
	return VPNProfile{
		ID:                 "default",
		Name:               "默认配置",
		Protocol:           c.Protocol,
		Server:             c.Server,
		RemoteID:           c.RemoteID,
		LocalID:            c.LocalID,
		AuthMode:           c.AuthMode,
		AuthGroup:          c.AuthGroup,
		Username:           c.Username,
		Password:           c.Password,
		PSK:                c.PSK,
		Cookie:             c.Cookie,
		InsecureSkipVerify: c.InsecureSkipVerify,
		UserAgent:          c.UserAgent,
		CACertPath:         c.CACertPath,
		MTU:                c.MTU,
		RequestIPv6:        c.RequestIPv6,
		OutboundInterface:  c.OutboundInterface,
		DNSOverride:        c.DNSOverride,
		AutoReconnect:      c.AutoReconnect,
		FallbackDirect:     c.FallbackDirect,
	}
}

// SetActiveProfile switches the active profile by ID and syncs active fields.
func (c *Config) SetActiveProfile(id string) (VPNProfile, error) {
	idx := c.FindProfileIndex(id)
	if idx < 0 {
		return VPNProfile{}, fmt.Errorf("profile %q not found", id)
	}
	c.ActiveProfileID = c.Profiles[idx].ID
	c.syncFromActiveLocked(c.Profiles[idx])
	return c.Profiles[idx], nil
}

// UpdateProfilePassword updates a profile's password (or active profile if id == "") and records update time.
func (c *Config) UpdateProfilePassword(id, password string) (VPNProfile, bool, error) {
	if password == "" {
		return VPNProfile{}, false, errors.New("password cannot be empty")
	}
	targetID := strings.TrimSpace(id)
	if targetID == "" {
		targetID = c.ActiveProfileID
	}
	idx := c.FindProfileIndex(targetID)
	if idx < 0 {
		return VPNProfile{}, false, fmt.Errorf("profile %q not found", targetID)
	}
	c.Profiles[idx].Password = password
	c.Profiles[idx].PasswordUpdatedAt = time.Now().Format(time.RFC3339)
	isActive := c.Profiles[idx].ID == c.ActiveProfileID
	if isActive {
		c.syncFromActiveLocked(c.Profiles[idx])
	}
	return c.Profiles[idx], isActive, nil
}

// ValidateForConnect checks whether the active configuration has enough fields to dial its protocol.
func (c Config) ValidateForConnect() error {
	return c.ActiveProfile().ValidateForConnect()
}

// Load reads Config from path. If the file does not exist, DefaultConfig is returned without error.
func Load(path string) (Config, error) {
	cfg := DefaultConfig()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			cfg.Normalize()
			return cfg, nil
		}
		return cfg, fmt.Errorf("read config: %w", err)
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("parse config: %w", err)
	}
	cfg.Normalize()
	return cfg, nil
}

// Save writes Config to path atomically with 0600 permissions.
func Save(path string, cfg Config) error {
	cfg.Normalize()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("mkdir config dir: %w", err)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace config: %w", err)
	}
	return nil
}
