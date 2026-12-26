package tunnel

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"vane/internal/applog"
	"vane/internal/config"
	"vane/internal/netif"
	"vane/internal/proxy"
	"vane/internal/rules"
	"vane/internal/sysproxy"
)

const (
	StateDisconnected = "disconnected"
	StateConnecting   = "connecting"
	StateConnected    = "connected"
	StateError        = "error"
)

var (
	driversMu sync.RWMutex
	drivers   = make(map[string]Driver)
)

// RegisterDriver registers a VPN protocol driver in the global registry.
// Built-in drivers (ikev2, anyconnect) register themselves via init() when imported.
func RegisterDriver(d Driver) {
	if d == nil {
		panic("tunnel: nil driver")
	}
	key := strings.ToLower(strings.TrimSpace(d.Protocol()))
	if key == "" {
		panic("tunnel: driver protocol cannot be empty")
	}
	driversMu.Lock()
	drivers[key] = d
	driversMu.Unlock()
}

// LookupDriver returns a registered driver by protocol identifier.
func LookupDriver(protocol string) (Driver, bool) {
	key := strings.ToLower(strings.TrimSpace(protocol))
	if key == "" {
		key = config.ProtocolIKEv2
	}
	driversMu.RLock()
	d, ok := drivers[key]
	driversMu.RUnlock()
	return d, ok
}

// LogEntry is a single log record surfaced to the GUI.
type LogEntry struct {
	ID        int64  `json:"id"`
	Timestamp string `json:"timestamp"`
	Level     string `json:"level"`
	Message   string `json:"message"`
}

// ConnectionStatus describes the live state of a single configured VPN profile.
type ConnectionStatus struct {
	ProfileID         string   `json:"profile_id"`
	Name              string   `json:"name"`
	Protocol          string   `json:"protocol"`
	Server            string   `json:"server"`
	State             string   `json:"state"`
	LastError         string   `json:"last_error,omitempty"`
	LocalIP           string   `json:"local_ip,omitempty"`
	TunnelDNS         []string `json:"tunnel_dns,omitempty"`
	CipherSuite       string   `json:"cipher_suite,omitempty"`
	OutboundInterface string   `json:"outbound_interface,omitempty"`
	ConnectedAt       string   `json:"connected_at,omitempty"`
}

// StatusSnapshot describes the live tunnel & proxy state.
type StatusSnapshot struct {
	State             string             `json:"state"`
	LastError         string             `json:"last_error,omitempty"`
	ActiveProfileID   string             `json:"active_profile_id,omitempty"`
	ActiveProfileName string             `json:"active_profile_name,omitempty"`
	ActiveProtocol    string             `json:"active_protocol,omitempty"`
	ActiveServer      string             `json:"active_server,omitempty"`
	PasswordUpdatedAt string             `json:"password_updated_at,omitempty"`
	LocalIP           string             `json:"local_ip,omitempty"`
	LocalIP6          string             `json:"local_ip6,omitempty"`
	TunnelDNS         []string           `json:"tunnel_dns,omitempty"`
	CipherSuite       string             `json:"cipher_suite,omitempty"`
	ESPSuite          string             `json:"esp_suite,omitempty"`
	ServerSubnets     []string           `json:"server_subnets,omitempty"`
	ServerDNSDomains  []string           `json:"server_dns_domains,omitempty"`
	ServerTSr         []string           `json:"server_tsr,omitempty"`
	ServerCPAttrs     []string           `json:"server_cp_attrs,omitempty"`
	ConnectedAt       string             `json:"connected_at,omitempty"`
	RoutingMode       string             `json:"routing_mode"`
	OutboundInterface string             `json:"outbound_interface"`
	SystemProxyActive bool               `json:"system_proxy_active"`
	SystemProxyError  string             `json:"system_proxy_error,omitempty"`
	Connections       []ConnectionStatus `json:"connections"`
	Proxy             proxy.Stats        `json:"proxy"`
	RuleHits          []uint64           `json:"rule_hits,omitempty"`
}

// LogBuffer captures slog records in a thread-safe ring buffer.
type LogBuffer struct {
	mu      sync.Mutex
	entries []LogEntry
	max     int
	nextID  int64
	level   *slog.LevelVar
	stdout  slog.Handler
}

func NewLogBuffer(maxEntries int, verbose bool) *LogBuffer {
	lvl := new(slog.LevelVar)
	if verbose {
		lvl.Set(slog.LevelDebug)
	} else {
		lvl.Set(slog.LevelInfo)
	}
	return &LogBuffer{
		entries: make([]LogEntry, 0, maxEntries),
		max:     maxEntries,
		level:   lvl,
		stdout:  slog.NewTextHandler(applog.Output(), &slog.HandlerOptions{Level: lvl}),
	}
}

func (b *LogBuffer) SetVerbose(v bool) {
	if v {
		b.level.Set(slog.LevelDebug)
	} else {
		b.level.Set(slog.LevelInfo)
	}
}

func (b *LogBuffer) Enabled(ctx context.Context, level slog.Level) bool {
	return level >= b.level.Level()
}

func (b *LogBuffer) Handle(ctx context.Context, r slog.Record) error {
	_ = b.stdout.Handle(ctx, r)

	var sb strings.Builder
	sb.WriteString(r.Message)
	r.Attrs(func(a slog.Attr) bool {
		sb.WriteString(" ")
		sb.WriteString(a.Key)
		sb.WriteString("=")
		sb.WriteString(a.Value.String())
		return true
	})

	b.mu.Lock()
	b.nextID++
	entry := LogEntry{
		ID:        b.nextID,
		Timestamp: r.Time.Format("15:04:05"),
		Level:     r.Level.String(),
		Message:   sb.String(),
	}
	if len(b.entries) >= b.max {
		copy(b.entries, b.entries[1:])
		b.entries[len(b.entries)-1] = entry
	} else {
		b.entries = append(b.entries, entry)
	}
	b.mu.Unlock()
	return nil
}

func (b *LogBuffer) WithAttrs(attrs []slog.Attr) slog.Handler { return b }
func (b *LogBuffer) WithGroup(name string) slog.Handler       { return b }

func (b *LogBuffer) Entries(sinceID int64) []LogEntry {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]LogEntry, 0, len(b.entries))
	for _, e := range b.entries {
		if e.ID > sinceID {
			out = append(out, e)
		}
	}
	return out
}

func (b *LogBuffer) Clear() {
	b.mu.Lock()
	b.entries = b.entries[:0]
	b.mu.Unlock()
}

type session struct {
	profileID   string
	gen         uint64
	state       string
	lastErr     string
	proto       string
	client      Client
	dialCancel  context.CancelFunc
	connectedAt time.Time
}

func isSessionLive(s *session) bool {
	return s != nil && (s.state == StateConnecting || s.state == StateConnected || s.state == StateError)
}

// Manager coordinates config, multi-protocol multi-session tunnel lifecycle, split matcher, and mixed proxy.
type Manager struct {
	configPath string
	logBuf     *LogBuffer
	logger     *slog.Logger

	mu           sync.RWMutex
	cfg          config.Config
	matcher      *rules.Matcher
	ruleHitKeys  []string
	ruleHits     []*atomic.Uint64
	ruleSets     *rules.RuleSetStore
	sessions     map[string]*session
	nextGen      uint64
	proxySrv     *proxy.Server
	directDialer *netif.DirectDialer
	sysProxy     *sysproxy.Controller
	sysProxyOpMu sync.Mutex
	driverLookup func(protocol string) (Driver, bool)

	bgMu     sync.Mutex
	bgCancel context.CancelFunc
	bgWG     sync.WaitGroup
}

func NewManager(configPath string, cfg config.Config) (*Manager, error) {
	cfg.Normalize()
	logBuf := NewLogBuffer(500, cfg.VerboseLog)
	logger := slog.New(logBuf)

	m := &Manager{
		configPath:   configPath,
		logBuf:       logBuf,
		logger:       logger,
		cfg:          cfg,
		sessions:     make(map[string]*session),
		directDialer: netif.NewDirectBypassDialer(),
		sysProxy:     sysproxy.NewDefaultController(logger),
		driverLookup: LookupDriver,
	}
	cacheDir := filepath.Join(filepath.Dir(configPath), "rulesets")
	m.ruleSets = rules.NewRuleSetStore(cacheDir, m.newRuleSetHTTPClient())
	m.ruleSets.LoadFromDisk(collectRuleSetURLs(cfg.Rules, false))
	m.recompileRulesLocked()
	m.proxySrv = proxy.NewServer(m, logger)
	if err := m.proxySrv.Start(cfg.ListenAddr); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Manager) newRuleSetHTTPClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = func(req *http.Request) (*url.URL, error) {
		pu, err := http.ProxyFromEnvironment(req)
		if err != nil || pu == nil {
			return pu, err
		}
		if m.isOwnProxyURL(pu) {
			return nil, nil
		}
		return pu, nil
	}
	return &http.Client{
		Transport: tr,
		Timeout:   20 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("stopped after 10 redirects")
			}
			scheme := strings.ToLower(req.URL.Scheme)
			if scheme != "http" && scheme != "https" {
				return fmt.Errorf("unsupported redirect scheme %q", req.URL.Scheme)
			}
			return nil
		},
	}
}

func (m *Manager) isOwnProxyURL(pu *url.URL) bool {
	if pu == nil {
		return false
	}
	host := strings.ToLower(strings.Trim(pu.Hostname(), "[]"))
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return false
	}
	port := pu.Port()
	if port == "" {
		return false
	}
	m.mu.RLock()
	cfgAddr := m.cfg.ListenAddr
	srv := m.proxySrv
	m.mu.RUnlock()
	if _, p, err := net.SplitHostPort(cfgAddr); err == nil && p == port {
		return true
	}
	if srv != nil {
		if _, p, err := net.SplitHostPort(srv.Stats().ListenAddr); err == nil && p == port {
			return true
		}
	}
	return false
}

// SetRuleSetHTTPClient overrides the HTTP client used to fetch remote RULE-SET lists.
func (m *Manager) SetRuleSetHTTPClient(c *http.Client) {
	if c == nil {
		c = m.newRuleSetHTTPClient()
	}
	m.ruleSets.SetHTTPClient(c)
}

func collectRuleSetURLs(list []config.Rule, enabledOnly bool) []string {
	var out []string
	seen := make(map[string]struct{})
	for _, r := range list {
		if enabledOnly && !r.Enabled {
			continue
		}
		if strings.ToUpper(strings.TrimSpace(r.Type)) != "RULE-SET" {
			continue
		}
		u := strings.TrimSpace(r.Value)
		if u == "" {
			continue
		}
		if _, ok := seen[u]; ok {
			continue
		}
		seen[u] = struct{}{}
		out = append(out, u)
	}
	return out
}

func (m *Manager) Logger() *slog.Logger  { return m.logger }
func (m *Manager) LogBuffer() *LogBuffer { return m.logBuf }
func (m *Manager) ConfigPath() string    { return m.configPath }

func (m *Manager) cloneConfigLocked() config.Config {
	cp := m.cfg
	cp.Rules = append([]config.Rule(nil), m.cfg.Rules...)
	cp.Profiles = append([]config.VPNProfile(nil), m.cfg.Profiles...)
	return cp
}

func (m *Manager) Config() config.Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cloneConfigLocked()
}

func (m *Manager) UpdateConfig(next config.Config) error {
	next.Normalize()
	if err := config.Save(m.configPath, next); err != nil {
		return err
	}

	m.ruleSets.LoadFromDisk(collectRuleSetURLs(next.Rules, false))

	m.mu.Lock()
	oldListen := m.cfg.ListenAddr
	oldDirectIF := m.cfg.DirectInterface
	m.cfg = next
	m.logBuf.SetVerbose(next.VerboseLog)
	m.recompileRulesLocked()

	var staleIDs []string
	for id := range m.sessions {
		if next.FindProfileIndex(id) < 0 {
			staleIDs = append(staleIDs, id)
		}
	}
	m.mu.Unlock()

	for _, id := range staleIDs {
		m.closeSession(id)
	}
	if oldDirectIF != next.DirectInterface && m.directDialer != nil {
		m.directDialer.InvalidateCache()
	}

	if oldListen != next.ListenAddr {
		if err := m.proxySrv.Restart(next.ListenAddr); err != nil {
			m.logger.Error("failed to restart proxy on new listen address", "addr", next.ListenAddr, "err", err)
			return err
		}
	}
	active := next.ActiveProfile()
	m.logger.Info("configuration saved", "profile", active.Name, "protocol", active.Protocol, "routing_mode", next.RoutingMode, "listen", next.ListenAddr, "outbound_if", next.OutboundInterface)
	m.syncSystemProxy()
	return nil
}

// ActivateProfile changes the default VPN profile and optionally starts connecting it without disconnecting others.
func (m *Manager) ActivateProfile(profileID string, reconnect bool) error {
	m.mu.Lock()
	next := m.cloneConfigLocked()
	prof, err := next.SetActiveProfile(profileID)
	if err != nil {
		m.mu.Unlock()
		return err
	}
	m.mu.Unlock()

	if err := config.Save(m.configPath, next); err != nil {
		return err
	}

	m.mu.Lock()
	m.cfg = next
	m.mu.Unlock()

	m.logger.Info("default profile switched", "id", prof.ID, "name", prof.Name, "protocol", prof.Protocol, "server", prof.Server)

	if reconnect {
		return m.ConnectProfile(prof.ID, false)
	}
	return nil
}

// UpdatePassword updates the password for profileID (or the active/default profile if empty)
// and optionally reconnects that profile's session if it is live.
func (m *Manager) UpdatePassword(profileID, password string, reconnect bool) error {
	m.mu.Lock()
	next := m.cloneConfigLocked()
	prof, isActive, err := next.UpdateProfilePassword(profileID, password)
	if err != nil {
		m.mu.Unlock()
		return err
	}
	hasLiveSession := isSessionLive(m.sessions[prof.ID])
	m.mu.Unlock()

	if err := config.Save(m.configPath, next); err != nil {
		return err
	}

	m.mu.Lock()
	m.cfg = next
	m.mu.Unlock()

	m.logger.Info("profile password updated", "id", prof.ID, "name", prof.Name, "active", isActive, "reconnect", reconnect)

	if reconnect && hasLiveSession {
		return m.ConnectProfile(prof.ID, true)
	}
	return nil
}

// SetMaskAccounts persists the global account-masking UI preference without touching tunnels or spamming config logs.
func (m *Manager) SetMaskAccounts(on bool) error {
	m.mu.Lock()
	next := m.cloneConfigLocked()
	next.MaskAccounts = on
	m.mu.Unlock()

	if err := config.Save(m.configPath, next); err != nil {
		return err
	}

	m.mu.Lock()
	m.cfg.MaskAccounts = on
	m.mu.Unlock()
	return nil
}

func ruleHitKey(r config.Rule) string {
	return strings.ToUpper(strings.TrimSpace(r.Type)) + "\x00" + strings.TrimSpace(r.Value)
}

func (m *Manager) recompileRulesLocked() {
	prev := make(map[string][]uint64, len(m.ruleHitKeys))
	for i, k := range m.ruleHitKeys {
		if i < len(m.ruleHits) && m.ruleHits[i] != nil {
			prev[k] = append(prev[k], m.ruleHits[i].Load())
		}
	}

	newKeys := make([]string, len(m.cfg.Rules))
	newHits := make([]*atomic.Uint64, len(m.cfg.Rules))
	for i, r := range m.cfg.Rules {
		k := ruleHitKey(r)
		c := &atomic.Uint64{}
		if q := prev[k]; len(q) > 0 {
			c.Store(q[0])
			prev[k] = q[1:]
		}
		newKeys[i] = k
		newHits[i] = c
	}
	m.ruleHitKeys = newKeys
	m.ruleHits = newHits

	var sets map[string]*rules.RuleSet
	if m.ruleSets != nil {
		sets = m.ruleSets.Snapshot()
	}
	matcher, warns := rules.CompileWithSets(m.cfg.Rules, sets)
	m.matcher = matcher
	for _, w := range warns {
		m.logger.Warn("rule warning", "detail", w)
	}
}

// RuleSetStatuses returns fetch/cache status for all RULE-SET entries in the current config.
func (m *Manager) RuleSetStatuses() map[string]rules.RuleSetStatus {
	m.mu.RLock()
	urls := collectRuleSetURLs(m.cfg.Rules, false)
	m.mu.RUnlock()
	return m.ruleSets.Statuses(urls)
}

// RefreshRuleSets refreshes either a specific configured RULE-SET URL or all enabled RULE-SET URLs.
// When targetURL is non-empty, it must match a URL present in the current config (prevents arbitrary SSRF).
func (m *Manager) RefreshRuleSets(ctx context.Context, targetURL string, force bool) (map[string]rules.RuleSetStatus, map[string]string, error) {
	target := strings.TrimSpace(targetURL)

	m.mu.RLock()
	allURLs := collectRuleSetURLs(m.cfg.Rules, false)
	enabledURLs := collectRuleSetURLs(m.cfg.Rules, true)
	m.mu.RUnlock()

	var targets []string
	if target != "" {
		allowed := false
		for _, u := range allURLs {
			if u == target {
				allowed = true
				break
			}
		}
		if !allowed {
			return nil, nil, fmt.Errorf("rule-set URL %q is not in current configuration", target)
		}
		targets = []string{target}
	} else {
		if force {
			targets = enabledURLs
		} else {
			targets = m.ruleSets.NeedsRefresh(enabledURLs, 6*time.Hour)
		}
	}

	errMap := make(map[string]string)
	if len(targets) > 0 {
		errs := m.ruleSets.Refresh(ctx, targets, force)
		for u, err := range errs {
			if err != nil {
				errMap[u] = err.Error()
				m.logger.Warn("rule-set refresh failed", "url", u, "err", err)
			}
		}
		m.mu.Lock()
		m.recompileRulesLocked()
		m.mu.Unlock()
		if len(errs) < len(targets) {
			m.logger.Info("rule-sets refreshed", "updated", len(targets)-len(errs), "failed", len(errs))
		}
	}

	return m.ruleSets.Statuses(allURLs), errMap, nil
}

// StartRuleSetAutoRefresh launches a single cancellable background loop that refreshes
// missing or stale enabled RULE-SET entries immediately and then on interval.
func (m *Manager) StartRuleSetAutoRefresh(interval time.Duration) {
	if interval <= 0 {
		return
	}
	m.bgMu.Lock()
	if m.bgCancel != nil {
		m.bgMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.bgCancel = cancel
	m.bgWG.Add(1)
	m.bgMu.Unlock()

	go func() {
		defer m.bgWG.Done()
		_, _, _ = m.RefreshRuleSets(ctx, "", false)

		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_, _, _ = m.RefreshRuleSets(ctx, "", false)
			}
		}
	}()
}

// ConnectProfile starts connecting the specified VPN profile asynchronously.
// When reconnect is true, any existing session for that profile is closed first.
func (m *Manager) ConnectProfile(id string, reconnect bool) error {
	targetID := strings.TrimSpace(id)
	if reconnect && targetID != "" {
		m.closeSession(targetID)
	}

	m.mu.Lock()
	next := m.cloneConfigLocked()
	idx := next.FindProfileIndex(targetID)
	if idx < 0 {
		m.mu.Unlock()
		return fmt.Errorf("profile %q not found", targetID)
	}
	prof := next.Profiles[idx]
	if err := prof.ValidateForConnect(); err != nil {
		m.mu.Unlock()
		return err
	}
	driver, ok := m.driverLookup(prof.Protocol)
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("no driver registered for protocol %q", prof.Protocol)
	}

	existing := m.sessions[prof.ID]
	if existing != nil && existing.state == StateConnecting {
		needSave := !next.Profiles[idx].Enabled
		if needSave {
			next.Profiles[idx].Enabled = true
		}
		m.mu.Unlock()
		if needSave {
			if err := config.Save(m.configPath, next); err != nil {
				return err
			}
			m.mu.Lock()
			m.cfg = next
			m.mu.Unlock()
		}
		return nil
	}
	if existing != nil && existing.state == StateConnected {
		needSave := !next.Profiles[idx].Enabled
		if needSave {
			next.Profiles[idx].Enabled = true
		}
		existingClient := existing.client
		deadGen := existing.gen
		m.mu.Unlock()
		if existingClient != nil && existingClient.Connected() {
			if needSave {
				if err := config.Save(m.configPath, next); err != nil {
					return err
				}
				m.mu.Lock()
				m.cfg = next
				m.mu.Unlock()
			}
			return nil
		}
		m.closeSessionGen(prof.ID, deadGen)
		m.mu.Lock()
		next = m.cloneConfigLocked()
		idx = next.FindProfileIndex(prof.ID)
		if idx < 0 {
			m.mu.Unlock()
			return fmt.Errorf("profile %q not found", prof.ID)
		}
		prof = next.Profiles[idx]
		if err := prof.ValidateForConnect(); err != nil {
			m.mu.Unlock()
			return err
		}
		driver, ok = m.driverLookup(prof.Protocol)
		if !ok {
			m.mu.Unlock()
			return fmt.Errorf("no driver registered for protocol %q", prof.Protocol)
		}
		if cur := m.sessions[prof.ID]; cur != nil && (cur.state == StateConnecting || cur.state == StateConnected) {
			m.mu.Unlock()
			return nil
		}
	}

	// Persist Enabled=true and promote to default if the current default has no live session.
	next.Profiles[idx].Enabled = true
	if next.ActiveProfileID != prof.ID && !isSessionLive(m.sessions[next.ActiveProfileID]) {
		_, _ = next.SetActiveProfile(prof.ID)
	}

	m.nextGen++
	gen := m.nextGen
	dialCtx, dialCancel := context.WithTimeout(context.Background(), 45*time.Second)
	s := &session{
		profileID:  prof.ID,
		gen:        gen,
		state:      StateConnecting,
		proto:      driver.Protocol(),
		dialCancel: dialCancel,
	}
	m.sessions[prof.ID] = s
	m.mu.Unlock()

	if err := config.Save(m.configPath, next); err != nil {
		dialCancel()
		m.mu.Lock()
		if cur := m.sessions[prof.ID]; cur != nil && cur.gen == gen {
			delete(m.sessions, prof.ID)
		}
		m.mu.Unlock()
		return err
	}

	m.mu.Lock()
	m.cfg = next
	m.mu.Unlock()

	go m.dialAsync(prof.ID, gen, dialCtx, dialCancel, driver, prof)
	return nil
}

// Connect initiates asynchronous connections for all enabled profiles,
// or the default profile if none are explicitly enabled.
func (m *Manager) Connect() error {
	m.mu.RLock()
	var ids []string
	for _, p := range m.cfg.Profiles {
		if p.Enabled {
			ids = append(ids, p.ID)
		}
	}
	if len(ids) == 0 {
		ids = append(ids, m.cfg.ActiveProfile().ID)
	}
	m.mu.RUnlock()

	var errs []error
	for _, id := range ids {
		if err := m.ConnectProfile(id, false); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (m *Manager) dialAsync(profileID string, gen uint64, dialCtx context.Context, dialCancel context.CancelFunc, driver Driver, prof config.VPNProfile) {
	defer dialCancel()

	ifLabel := prof.OutboundInterface
	if ifLabel == "" {
		ifLabel = "auto"
	}
	m.logger.Info("connecting tunnel", "profile", prof.Name, "protocol", driver.DisplayName(), "server", prof.Server, "interface", ifLabel)

	opts := DialOptions{
		Profile: prof,
		Logger:  m.logger,
		DialTCP: func(ctx context.Context, network, addr string) (net.Conn, error) {
			d, err := netif.NewDirectDialer(prof.OutboundInterface, 20*time.Second)
			if err != nil {
				return nil, err
			}
			return d.DialContext(ctx, network, addr)
		},
		DialPacket: func(ctx context.Context, network, addr string) (net.PacketConn, error) {
			bd := &netif.BoundPacketDialer{InterfaceName: prof.OutboundInterface}
			return bd.DialPacket(ctx, network, addr)
		},
	}

	client, err := driver.Dial(dialCtx, opts)
	if err != nil {
		m.setDialError(profileID, gen, prof.Name, driver.DisplayName(), err)
		return
	}

	m.mu.Lock()
	s := m.sessions[profileID]
	if s == nil || s.gen != gen {
		m.mu.Unlock()
		_ = client.Close()
		return
	}
	s.client = client
	s.proto = driver.Protocol()
	s.dialCancel = nil
	s.state = StateConnected
	s.lastErr = ""
	s.connectedAt = time.Now()
	m.mu.Unlock()

	info := client.Info()
	m.logger.Info("tunnel connected",
		"profile", prof.Name,
		"protocol", driver.DisplayName(),
		"local_ip", formatAddr(info.LocalIP),
		"dns", formatAddrs(info.DNS),
		"subnets", formatPrefixes(info.Subnets),
		"dns_domains", strings.Join(info.DNSDomains, ","),
		"tsr", strings.Join(info.RemoteTS, ","),
		"attrs", strings.Join(info.RawAttrs, "; "),
		"suite", info.CipherSuite,
		"interface", ifLabel,
	)
	m.syncSystemProxy()
}

func (m *Manager) setDialError(profileID string, gen uint64, profileName, protoName string, err error) {
	m.mu.Lock()
	s := m.sessions[profileID]
	if s == nil || s.gen != gen {
		m.mu.Unlock()
		return
	}
	s.dialCancel = nil
	if errors.Is(err, context.Canceled) {
		delete(m.sessions, profileID)
	} else {
		s.state = StateError
		s.lastErr = err.Error()
		m.logger.Error("tunnel connection failed", "profile", profileName, "protocol", protoName, "err", err)
	}
	m.mu.Unlock()
}

func (m *Manager) closeSession(profileID string) {
	m.closeSessionGen(profileID, 0)
}

func (m *Manager) closeSessionGen(profileID string, onlyGen uint64) {
	m.mu.Lock()
	s := m.sessions[profileID]
	if s == nil || (onlyGen != 0 && s.gen != onlyGen) {
		m.mu.Unlock()
		return
	}
	delete(m.sessions, profileID)
	cancel := s.dialCancel
	client := s.client
	proto := s.proto
	profName := profileID
	if idx := m.cfg.FindProfileIndex(profileID); idx >= 0 {
		profName = m.cfg.Profiles[idx].Name
	}
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if client != nil {
		m.logger.Info("disconnecting tunnel", "profile", profName, "protocol", proto)
		_ = client.Close()
		m.logger.Info("tunnel disconnected", "profile", profName, "protocol", proto)
	}
	m.syncSystemProxy()
}

// DisconnectProfile disables the specified profile's persisted toggle and closes its session.
func (m *Manager) DisconnectProfile(id string) error {
	targetID := strings.TrimSpace(id)
	m.mu.Lock()
	next := m.cloneConfigLocked()
	idx := next.FindProfileIndex(targetID)
	if idx < 0 {
		m.mu.Unlock()
		return fmt.Errorf("profile %q not found", targetID)
	}
	next.Profiles[idx].Enabled = false
	if next.ActiveProfileID == targetID {
		for _, p := range next.Profiles {
			if p.ID != targetID && isSessionLive(m.sessions[p.ID]) {
				_, _ = next.SetActiveProfile(p.ID)
				break
			}
		}
	}
	m.mu.Unlock()

	if err := config.Save(m.configPath, next); err != nil {
		return err
	}

	m.mu.Lock()
	m.cfg = next
	m.mu.Unlock()

	m.closeSession(targetID)
	return nil
}

// Disconnect closes all active tunnels and cancels any in-flight dials
// without clearing profiles' persisted Enabled state.
func (m *Manager) Disconnect() {
	m.mu.Lock()
	type closing struct {
		id     string
		name   string
		proto  string
		cancel context.CancelFunc
		client Client
	}
	items := make([]closing, 0, len(m.sessions))
	for id, s := range m.sessions {
		name := id
		if idx := m.cfg.FindProfileIndex(id); idx >= 0 {
			name = m.cfg.Profiles[idx].Name
		}
		items = append(items, closing{
			id:     id,
			name:   name,
			proto:  s.proto,
			cancel: s.dialCancel,
			client: s.client,
		})
	}
	m.sessions = make(map[string]*session)
	m.mu.Unlock()

	for _, it := range items {
		if it.cancel != nil {
			it.cancel()
		}
		if it.client != nil {
			m.logger.Info("disconnecting tunnel", "profile", it.name, "protocol", it.proto)
			_ = it.client.Close()
			m.logger.Info("tunnel disconnected", "profile", it.name, "protocol", it.proto)
		}
	}
	m.syncSystemProxy()
}

// ResetStats clears cumulative proxy counters and request history.
func (m *Manager) ResetStats() {
	m.proxySrv.ResetStats()
}

// ResetRuleHits clears all per-rule match hit counters.
func (m *Manager) ResetRuleHits() {
	m.mu.RLock()
	hits := m.ruleHits
	m.mu.RUnlock()
	for _, c := range hits {
		if c != nil {
			c.Store(0)
		}
	}
}

// Shutdown cleanly stops background refreshes, all tunnels, restores system proxy, and stops the proxy server.
func (m *Manager) Shutdown() {
	m.bgMu.Lock()
	cancel := m.bgCancel
	m.bgCancel = nil
	m.bgMu.Unlock()
	if cancel != nil {
		cancel()
	}
	m.bgWG.Wait()

	m.Disconnect()
	m.syncSystemProxy()
	m.proxySrv.Stop()
}

// syncSystemProxy reconciles OS system proxy takeover with current tunnel state and routing mode.
// Must never be called while holding m.mu.
func (m *Manager) syncSystemProxy() {
	m.sysProxyOpMu.Lock()
	defer m.sysProxyOpMu.Unlock()

	if m.sysProxy == nil {
		return
	}

	m.mu.RLock()
	connected := false
	for _, s := range m.sessions {
		if s.state == StateConnected {
			connected = true
			break
		}
	}
	mode := m.cfg.RoutingMode
	server := m.cfg.ActiveProfile().Server
	listenAddr := m.cfg.ListenAddr
	m.mu.RUnlock()

	if connected && (mode == config.RoutingModeSplitRules || mode == config.RoutingModeGlobal) {
		if liveAddr := m.proxySrv.Stats().ListenAddr; liveAddr != "" {
			listenAddr = liveAddr
		}
		target, err := sysproxy.BuildTarget(listenAddr, server)
		if err != nil {
			m.logger.Warn("build system proxy target failed", "err", err)
			return
		}
		if err := m.sysProxy.Enable(target); err != nil {
			m.logger.Warn("enable system proxy failed", "mode", mode, "err", err)
		}
		return
	}

	if err := m.sysProxy.Disable(); err != nil {
		m.logger.Warn("restore system proxy failed", "err", err)
	}
}

// Status returns a snapshot of current state, per-connection statuses, and proxy counters.
func (m *Manager) Status() StatusSnapshot {
	m.mu.RLock()
	active := m.cfg.ActiveProfile()
	profiles := append([]config.VPNProfile(nil), m.cfg.Profiles...)
	type sessSnap struct {
		id            string
		name          string
		state         string
		lastErr       string
		proto         string
		autoReconnect bool
		client        Client
		connectedAt   time.Time
	}
	conns := make([]ConnectionStatus, 0, len(profiles))
	snaps := make([]sessSnap, 0, len(profiles))
	for _, p := range profiles {
		s := m.sessions[p.ID]
		cs := ConnectionStatus{
			ProfileID:         p.ID,
			Name:              p.Name,
			Protocol:          p.Protocol,
			Server:            p.Server,
			State:             StateDisconnected,
			OutboundInterface: p.OutboundInterface,
		}
		var snap sessSnap
		snap.id = p.ID
		snap.name = p.Name
		snap.state = StateDisconnected
		snap.proto = p.Protocol
		snap.autoReconnect = p.AutoReconnect
		if s != nil {
			cs.State = s.state
			cs.LastError = s.lastErr
			if s.proto != "" {
				cs.Protocol = s.proto
				snap.proto = s.proto
			}
			if !s.connectedAt.IsZero() {
				cs.ConnectedAt = s.connectedAt.Format(time.RFC3339)
			}
			snap.state = s.state
			snap.lastErr = s.lastErr
			snap.client = s.client
			snap.connectedAt = s.connectedAt
		}
		conns = append(conns, cs)
		snaps = append(snaps, snap)
	}

	ruleHits := make([]uint64, len(m.ruleHits))
	for i, c := range m.ruleHits {
		if c != nil {
			ruleHits[i] = c.Load()
		}
	}

	st := StatusSnapshot{
		ActiveProfileID:   active.ID,
		ActiveProfileName: active.Name,
		ActiveProtocol:    active.Protocol,
		ActiveServer:      active.Server,
		PasswordUpdatedAt: active.PasswordUpdatedAt,
		RoutingMode:       m.cfg.RoutingMode,
		OutboundInterface: m.cfg.OutboundInterface,
		Connections:       conns,
		Proxy:             m.proxySrv.Stats(),
		RuleHits:          ruleHits,
	}
	if m.sysProxy != nil {
		st.SystemProxyActive, st.SystemProxyError = m.sysProxy.State()
	}
	m.mu.RUnlock()

	// Reconcile live client connectivity and query client.Info() outside m.mu.
	hasConnected := false
	hasConnecting := false
	hasError := false
	firstErr := ""
	defaultErr := ""

	for i := range snaps {
		if snaps[i].state == StateConnected && (snaps[i].client == nil || !snaps[i].client.Connected()) {
			st.Connections[i].ConnectedAt = ""
			snaps[i].connectedAt = time.Time{}
			if snaps[i].autoReconnect {
				snaps[i].state = StateConnecting
				st.Connections[i].State = StateConnecting
			} else {
				snaps[i].state = StateDisconnected
				st.Connections[i].State = StateDisconnected
			}
		}

		switch snaps[i].state {
		case StateConnected:
			hasConnected = true
		case StateConnecting:
			hasConnecting = true
		case StateError:
			hasError = true
			if snaps[i].id == active.ID {
				defaultErr = snaps[i].lastErr
			} else if firstErr == "" {
				firstErr = snaps[i].name + ": " + snaps[i].lastErr
			}
		}

		if snaps[i].client != nil && snaps[i].state == StateConnected {
			info := snaps[i].client.Info()
			if info.LocalIP.IsValid() {
				st.Connections[i].LocalIP = info.LocalIP.String()
			}
			if info.Protocol != "" {
				st.Connections[i].Protocol = info.Protocol
			}
			st.Connections[i].CipherSuite = info.CipherSuite
			for _, d := range info.DNS {
				st.Connections[i].TunnelDNS = append(st.Connections[i].TunnelDNS, d.String())
			}
			for _, d := range info.DNS6 {
				st.Connections[i].TunnelDNS = append(st.Connections[i].TunnelDNS, d.String())
			}
		}
	}

	// Primary session for aggregate detail fields: default if connected, else first connected in config order.
	var primary *sessSnap
	for i := range snaps {
		if snaps[i].id == active.ID && snaps[i].state == StateConnected {
			primary = &snaps[i]
			break
		}
	}
	if primary == nil {
		for i := range snaps {
			if snaps[i].state == StateConnected {
				primary = &snaps[i]
				break
			}
		}
	}

	aggState := StateDisconnected
	aggErr := ""
	switch {
	case hasConnected:
		aggState = StateConnected
	case hasConnecting:
		aggState = StateConnecting
	case hasError:
		aggState = StateError
		if defaultErr != "" {
			aggErr = defaultErr
		} else {
			aggErr = firstErr
		}
	}
	st.State = aggState
	st.LastError = aggErr

	if primary != nil && primary.proto != "" {
		st.ActiveProtocol = primary.proto
	} else {
		for i := range snaps {
			if snaps[i].id == active.ID && snaps[i].proto != "" && snaps[i].state == StateConnecting {
				st.ActiveProtocol = snaps[i].proto
				break
			}
		}
	}

	if primary != nil && primary.client != nil {
		info := primary.client.Info()
		if info.Protocol != "" {
			st.ActiveProtocol = info.Protocol
		}
		if info.LocalIP.IsValid() {
			st.LocalIP = info.LocalIP.String()
		}
		if info.LocalIP6.IsValid() {
			st.LocalIP6 = info.LocalIP6.String()
		}
		for _, d := range info.DNS {
			st.TunnelDNS = append(st.TunnelDNS, d.String())
		}
		for _, d := range info.DNS6 {
			st.TunnelDNS = append(st.TunnelDNS, d.String())
		}
		for _, p := range info.Subnets {
			st.ServerSubnets = append(st.ServerSubnets, p.String())
		}
		st.CipherSuite = info.CipherSuite
		st.ESPSuite = info.CipherSuite
		st.ServerDNSDomains = info.DNSDomains
		st.ServerTSr = info.RemoteTS
		st.ServerCPAttrs = info.RawAttrs
	}
	if primary != nil && !primary.connectedAt.IsZero() {
		st.ConnectedAt = primary.connectedAt.Format(time.RFC3339)
	}
	return st
}

// ProxySnippet returns ready-to-paste [Proxy], [Proxy Group], and [Rule] configuration for upstream proxy clients.
func (m *Manager) ProxySnippet() string {
	m.mu.RLock()
	cfg := m.cfg
	m.mu.RUnlock()

	host, port, err := net.SplitHostPort(cfg.ListenAddr)
	if err != nil {
		host = "127.0.0.1"
		port = "10808"
	}

	var sb strings.Builder
	sb.WriteString("[Proxy]\n")
	sb.WriteString(fmt.Sprintf("Vane = socks5, %s, %s\n\n", host, port))
	sb.WriteString("[Proxy Group]\n")
	sb.WriteString("# 在上游代理客户端切换 Vane / DIRECT，即可在隧道内网与公网直连间即时切换，无需修改规则\n")
	sb.WriteString("Vane-Mode = select, Vane, DIRECT\n\n")
	sb.WriteString("[Rule]\n")
	hasEnabledRule := false
	for _, r := range cfg.Rules {
		if !r.Enabled || strings.TrimSpace(r.Value) == "" {
			continue
		}
		hasEnabledRule = true
		typ := strings.ToUpper(strings.TrimSpace(r.Type))
		val := strings.TrimSpace(r.Value)
		if typ == "IP-CIDR" || typ == "IP-CIDR6" {
			sb.WriteString(fmt.Sprintf("%s, %s, Vane-Mode, no-resolve\n", typ, val))
		} else {
			sb.WriteString(fmt.Sprintf("%s, %s, Vane-Mode\n", typ, val))
		}
	}
	if !hasEnabledRule {
		sb.WriteString("# 在「规则」页添加规则后，这里会自动生成对应的上游代理规则片段\n")
		sb.WriteString("DOMAIN-SUFFIX, example.internal, Vane-Mode\n")
		sb.WriteString("IP-CIDR, 10.0.0.0/8, Vane-Mode, no-resolve\n")
	}
	return sb.String()
}

// ProxySnippetYAML returns ready-to-paste YAML configuration with a selectable Vane-Mode group.
func (m *Manager) ProxySnippetYAML() string {
	m.mu.RLock()
	cfg := m.cfg
	m.mu.RUnlock()

	host, portStr, err := net.SplitHostPort(cfg.ListenAddr)
	portNum := 10808
	if err != nil {
		host = "127.0.0.1"
	} else if p, perr := strconv.Atoi(portStr); perr == nil && p >= 0 {
		portNum = p
	}
	serverVal := host
	if strings.Contains(host, ":") {
		serverVal = strconv.Quote(host)
	}

	type yamlProvider struct {
		name string
		url  string
	}
	var providers []yamlProvider
	providerByURL := make(map[string]string)
	usedNames := make(map[string]bool)
	var ruleLines []string

	for _, r := range cfg.Rules {
		if !r.Enabled || strings.TrimSpace(r.Value) == "" {
			continue
		}
		typ := strings.ToUpper(strings.TrimSpace(r.Type))
		val := strings.TrimSpace(r.Value)
		switch typ {
		case "RULE-SET":
			name, ok := providerByURL[val]
			if !ok {
				name = yamlRuleProviderName(val, r.Comment, usedNames)
				providerByURL[val] = name
				providers = append(providers, yamlProvider{name: name, url: val})
			}
			ruleLines = append(ruleLines, fmt.Sprintf("  - RULE-SET,%s,Vane-Mode\n", name))
		case "IP-CIDR", "IP-CIDR6":
			ruleLines = append(ruleLines, fmt.Sprintf("  - %s,%s,Vane-Mode,no-resolve\n", typ, val))
		default:
			ruleLines = append(ruleLines, fmt.Sprintf("  - %s,%s,Vane-Mode\n", typ, val))
		}
	}

	var sb strings.Builder
	sb.WriteString("proxies:\n")
	sb.WriteString("  - name: Vane\n")
	sb.WriteString("    type: socks5\n")
	sb.WriteString(fmt.Sprintf("    server: %s\n", serverVal))
	sb.WriteString(fmt.Sprintf("    port: %d\n", portNum))
	sb.WriteString("    udp: false\n\n")

	sb.WriteString("proxy-groups:\n")
	sb.WriteString("  # 在上游代理客户端切换 Vane / DIRECT，即可在隧道内网与公网直连间即时切换，无需修改规则\n")
	sb.WriteString("  - name: Vane-Mode\n")
	sb.WriteString("    type: select\n")
	sb.WriteString("    proxies:\n")
	sb.WriteString("      - Vane\n")
	sb.WriteString("      - DIRECT\n\n")

	if len(providers) > 0 {
		sb.WriteString("rule-providers:\n")
		for _, p := range providers {
			sb.WriteString(fmt.Sprintf("  %s:\n", p.name))
			sb.WriteString("    type: http\n")
			sb.WriteString("    behavior: classical\n")
			sb.WriteString(fmt.Sprintf("    url: %s\n", strconv.Quote(p.url)))
			sb.WriteString(fmt.Sprintf("    path: ./ruleset/%s.yaml\n", p.name))
			sb.WriteString("    interval: 21600\n")
		}
		sb.WriteString("\n")
	}

	sb.WriteString("rules:\n")
	if len(ruleLines) == 0 {
		sb.WriteString("  # 在「规则」页添加规则后，这里会自动生成对应的上游代理规则片段\n")
		sb.WriteString("  - DOMAIN-SUFFIX,example.internal,Vane-Mode\n")
		sb.WriteString("  - IP-CIDR,10.0.0.0/8,Vane-Mode,no-resolve\n")
	} else {
		for _, line := range ruleLines {
			sb.WriteString(line)
		}
	}
	return sb.String()
}

func yamlRuleProviderName(rawURL, comment string, used map[string]bool) string {
	label := rules.RuleSetLabel(rawURL, comment)
	lower := strings.ToLower(label)
	for _, ext := range []string{".yaml", ".yml", ".list", ".txt", ".conf"} {
		if strings.HasSuffix(lower, ext) {
			label = label[:len(label)-len(ext)]
			break
		}
	}
	var sb strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(label) {
		isAlnum := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if isAlnum || r == '_' {
			sb.WriteRune(r)
			prevDash = false
		} else if !prevDash {
			sb.WriteByte('-')
			prevDash = true
		}
	}
	base := strings.Trim(sb.String(), "-")
	if base == "" {
		base = "vane-ruleset"
	}
	name := base
	for i := 2; used[name]; i++ {
		name = fmt.Sprintf("%s-%d", base, i)
	}
	used[name] = true
	return name
}

// --- proxy.Router implementation ---

func (m *Manager) resolveProfileLocked(policy string) (id, name string, fallbackDirect bool) {
	pol := strings.TrimSpace(policy)
	if pol != "" {
		if idx := m.cfg.FindProfileIndex(pol); idx >= 0 {
			p := m.cfg.Profiles[idx]
			return p.ID, p.Name, p.FallbackDirect
		}
	}
	def := m.cfg.ActiveProfile()
	return def.ID, def.Name, def.FallbackDirect
}

func (m *Manager) Decide(host string) proxy.RouteDecision {
	m.mu.RLock()
	mode := m.cfg.RoutingMode
	matcher := m.matcher
	hits := m.ruleHits
	res, matched := matcher.Match(host)
	if matched && res.RuleIndex >= 0 && res.RuleIndex < len(hits) && hits[res.RuleIndex] != nil {
		hits[res.RuleIndex].Add(1)
	}

	var targetID, targetName, origReason string
	var fallbackDirect bool
	useVPN := false
	if matched {
		useVPN = true
		targetID, targetName, fallbackDirect = m.resolveProfileLocked(res.Policy)
		origReason = res.Rule
	} else if mode == config.RoutingModeVPNOnly {
		useVPN = true
		def := m.cfg.ActiveProfile()
		targetID, targetName, fallbackDirect = def.ID, def.Name, def.FallbackDirect
		origReason = "mode:vpn_only"
	} else if mode == config.RoutingModeGlobal {
		useVPN = true
		def := m.cfg.ActiveProfile()
		targetID, targetName, fallbackDirect = def.ID, def.Name, def.FallbackDirect
		origReason = "mode:global"
	}

	var sessState string
	var sessClient Client
	if useVPN {
		if s := m.sessions[targetID]; s != nil {
			sessState = s.state
			sessClient = s.client
		}
	}
	m.mu.RUnlock()

	if !useVPN {
		return proxy.RouteDecision{UseVPN: false, Reason: "default:direct"}
	}

	online := sessState == StateConnected && sessClient != nil && sessClient.Connected()
	if !online && fallbackDirect {
		return proxy.RouteDecision{
			UseVPN: false,
			Reason: "fallback:direct (" + origReason + ")",
		}
	}
	return proxy.RouteDecision{
		UseVPN:    true,
		ProfileID: targetID,
		Via:       targetName,
		Reason:    origReason,
	}
}

func (m *Manager) DialVPN(ctx context.Context, profileID, host, port string) (net.Conn, error) {
	m.mu.RLock()
	targetID := strings.TrimSpace(profileID)
	if targetID == "" {
		targetID = m.cfg.ActiveProfile().ID
	}
	profName := targetID
	dnsOverride := m.cfg.DNSOverride
	if idx := m.cfg.FindProfileIndex(targetID); idx >= 0 {
		profName = m.cfg.Profiles[idx].Name
		dnsOverride = m.cfg.Profiles[idx].DNSOverride
	}
	s := m.sessions[targetID]
	var client Client
	if s != nil {
		client = s.client
	}
	m.mu.RUnlock()

	if client == nil || !client.Connected() {
		return nil, fmt.Errorf("VPN connection %q is not connected", profName)
	}

	targetHost := host
	if _, err := netip.ParseAddr(host); err != nil {
		// Resolve domain inside the target VPN tunnel so internal/private DNS names work cleanly.
		resolver := client.Resolver(dnsOverride)
		ips, rerr := resolver.LookupNetIP(ctx, "ip4", host)
		if rerr != nil || len(ips) == 0 {
			ips, rerr = resolver.LookupNetIP(ctx, "ip", host)
			if rerr != nil {
				return nil, fmt.Errorf("tunnel DNS resolve %q: %w", host, rerr)
			}
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("tunnel DNS resolve %q: no addresses", host)
		}
		targetHost = ips[0].Unmap().String()
	}

	return client.DialContext(ctx, "tcp", net.JoinHostPort(targetHost, port))
}

func (m *Manager) DialDirect(ctx context.Context, host, port string) (net.Conn, error) {
	m.mu.RLock()
	directIF := m.cfg.DirectInterface
	listenAddr := m.cfg.ListenAddr
	srv := m.proxySrv
	dd := m.directDialer
	m.mu.RUnlock()

	if srv != nil {
		if live := srv.Stats().ListenAddr; live != "" {
			listenAddr = live
		}
	}
	if dd == nil {
		dd = netif.NewDirectBypassDialer()
	}
	return dd.DialContext(ctx, directIF, listenAddr, host, port)
}

func formatAddr(a netip.Addr) string {
	if !a.IsValid() {
		return ""
	}
	return a.String()
}

func formatAddrs(addrs []netip.Addr) string {
	out := make([]string, 0, len(addrs))
	for _, a := range addrs {
		out = append(out, a.String())
	}
	return strings.Join(out, ",")
}

func formatPrefixes(pfxs []netip.Prefix) string {
	out := make([]string, 0, len(pfxs))
	for _, p := range pfxs {
		out = append(out, p.String())
	}
	return strings.Join(out, ",")
}
