package tunnel

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"vane/internal/config"
	"vane/internal/sysproxy"
)

type stubDriver struct {
	proto  string
	name   string
	dialFn func(ctx context.Context, opts DialOptions) (Client, error)
}

func (d *stubDriver) Protocol() string    { return d.proto }
func (d *stubDriver) DisplayName() string { return d.name }
func (d *stubDriver) Dial(ctx context.Context, opts DialOptions) (Client, error) {
	return d.dialFn(ctx, opts)
}

type stubClient struct {
	info         Info
	closed       atomic.Bool
	disconnected atomic.Bool
	dialFn       func(ctx context.Context, network, addr string) (net.Conn, error)
}

func (c *stubClient) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	return c.dialFn(ctx, network, addr)
}

func (c *stubClient) Resolver(string) *net.Resolver { return net.DefaultResolver }
func (c *stubClient) Info() Info                    { return c.info }
func (c *stubClient) Connected() bool               { return !c.closed.Load() && !c.disconnected.Load() }
func (c *stubClient) Close() error                  { c.closed.Store(true); return nil }

type stubSysProxyBackend struct {
	applyCount   atomic.Int32
	updateCount  atomic.Int32
	restoreCount atomic.Int32
}

func (b *stubSysProxyBackend) Apply(sysproxy.Target) (sysproxy.Snapshot, error) {
	b.applyCount.Add(1)
	return sysproxy.Snapshot{
		Services: []sysproxy.ServiceSnapshot{{Service: "Wi-Fi"}},
	}, nil
}

func (b *stubSysProxyBackend) Update([]string, sysproxy.Target) error {
	b.updateCount.Add(1)
	return nil
}

func (b *stubSysProxyBackend) Restore(sysproxy.Snapshot) error {
	b.restoreCount.Add(1)
	return nil
}

func newStubClient(proto string) *stubClient {
	return &stubClient{
		info: Info{
			Protocol:    proto,
			LocalIP:     netip.MustParseAddr("10.99.0.10"),
			DNS:         []netip.Addr{netip.MustParseAddr("10.99.0.1")},
			Subnets:     []netip.Prefix{netip.MustParsePrefix("10.99.0.0/16")},
			DNSDomains:  []string{"corp.internal"},
			CipherSuite: "TLS 1.3 · TLS_AES_128_GCM_SHA256",
		},
		dialFn: func(ctx context.Context, network, addr string) (net.Conn, error) {
			c1, c2 := net.Pipe()
			go func() {
				defer func() { _ = c2.Close() }()
				_, _ = io.Copy(c2, c2)
			}()
			return c1, nil
		},
	}
}

func TestManagerMultiProtocolDispatchAndLifecycle(t *testing.T) {
	var dialedProto atomic.Value
	fakeClient := newStubClient(config.ProtocolAnyConnect)

	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:0"
	cfg.Profiles = []config.VPNProfile{
		{
			ID:       "ac-1",
			Name:     "AnyConnect Test",
			Protocol: config.ProtocolAnyConnect,
			Server:   "vpn.test.local:443",
			Cookie:   "session-cookie-123",
		},
	}
	cfg.ActiveProfileID = "ac-1"

	mgr, err := NewManager(filepath.Join(t.TempDir(), "config.json"), cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Shutdown()
	spMock := &stubSysProxyBackend{}
	mgr.sysProxy = sysproxy.NewController(spMock, nil)

	mgr.driverLookup = func(protocol string) (Driver, bool) {
		if protocol == config.ProtocolAnyConnect {
			return &stubDriver{
				proto: config.ProtocolAnyConnect,
				name:  "AnyConnect",
				dialFn: func(ctx context.Context, opts DialOptions) (Client, error) {
					dialedProto.Store(opts.Profile.Protocol)
					if opts.DialTCP == nil || opts.DialPacket == nil {
						t.Errorf("expected both DialTCP and DialPacket to be provided")
					}
					return fakeClient, nil
				},
			}, true
		}
		return nil, false
	}

	if err := mgr.Connect(); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.Status().State == StateConnected {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	st := mgr.Status()
	if st.State != StateConnected {
		t.Fatalf("expected connected state, got %q (err=%q)", st.State, st.LastError)
	}
	if st.ActiveProtocol != config.ProtocolAnyConnect {
		t.Fatalf("expected active protocol %q, got %q", config.ProtocolAnyConnect, st.ActiveProtocol)
	}
	if st.LocalIP != "10.99.0.10" || st.CipherSuite != "TLS 1.3 · TLS_AES_128_GCM_SHA256" || st.ESPSuite != st.CipherSuite {
		t.Fatalf("unexpected status snapshot: %+v", st)
	}
	if dialedProto.Load() != config.ProtocolAnyConnect {
		t.Fatalf("unexpected dialed protocol: %v", dialedProto.Load())
	}

	// DialVPN with literal IP delegates to active Client.
	conn, err := mgr.DialVPN(context.Background(), "ac-1", "10.99.0.2", "80")
	if err != nil {
		t.Fatalf("DialVPN: %v", err)
	}
	msg := "ping"
	if _, err := conn.Write([]byte(msg)); err != nil {
		t.Fatalf("write: %v", err)
	}
	buf := make([]byte, len(msg))
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatalf("read: %v", err)
	}
	_ = conn.Close()
	if string(buf) != msg {
		t.Fatalf("unexpected echo: %q", string(buf))
	}

	// Disconnect closes the client cleanly.
	mgr.Disconnect()
	if !fakeClient.closed.Load() {
		t.Fatalf("expected fakeClient.Close() to be called on Disconnect")
	}
	if mgr.Status().State != StateDisconnected {
		t.Fatalf("expected disconnected state, got %q", mgr.Status().State)
	}
}

func TestManagerCancelInFlightDial(t *testing.T) {
	started := make(chan struct{})
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:0"
	cfg.Profiles = []config.VPNProfile{
		{
			ID:       "slow-1",
			Name:     "Slow",
			Protocol: config.ProtocolAnyConnect,
			Server:   "vpn.slow.local",
			Cookie:   "tok",
		},
	}
	cfg.ActiveProfileID = "slow-1"

	mgr, err := NewManager(filepath.Join(t.TempDir(), "config.json"), cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Shutdown()
	spMock := &stubSysProxyBackend{}
	mgr.sysProxy = sysproxy.NewController(spMock, nil)

	mgr.driverLookup = func(protocol string) (Driver, bool) {
		return &stubDriver{
			proto: protocol,
			name:  "SlowProto",
			dialFn: func(ctx context.Context, opts DialOptions) (Client, error) {
				close(started)
				<-ctx.Done()
				return nil, ctx.Err()
			},
		}, true
	}

	if err := mgr.Connect(); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	<-started
	mgr.Disconnect()

	time.Sleep(30 * time.Millisecond)
	st := mgr.Status()
	if st.State != StateDisconnected || st.LastError != "" {
		t.Fatalf("expected clean disconnected state after cancel, got state=%q err=%q", st.State, st.LastError)
	}
}

func TestManagerRoutingAndSystemProxyTakeover(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:0"
	cfg.RoutingMode = config.RoutingModeVPNOnly
	cfg.Rules = []config.Rule{
		{Type: "DOMAIN-SUFFIX", Value: "corp.internal", Enabled: true},
	}
	cfg.Profiles = []config.VPNProfile{
		{
			ID:       "p-1",
			Name:     "Test",
			Protocol: config.ProtocolAnyConnect,
			Server:   "vpn.test.local:443",
			Cookie:   "tok",
		},
	}
	cfg.ActiveProfileID = "p-1"

	mgr, err := NewManager(filepath.Join(t.TempDir(), "config.json"), cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Shutdown()

	spMock := &stubSysProxyBackend{}
	mgr.sysProxy = sysproxy.NewController(spMock, nil)
	mgr.driverLookup = func(protocol string) (Driver, bool) {
		return &stubDriver{
			proto: protocol,
			name:  "Stub",
			dialFn: func(ctx context.Context, opts DialOptions) (Client, error) {
				return newStubClient(protocol), nil
			},
		}, true
	}

	// 1. vpn_only routing: everything goes VPN, system proxy is never touched.
	dec := mgr.Decide("public.example.com")
	if !dec.UseVPN || dec.Reason != "mode:vpn_only" {
		t.Fatalf("unexpected vpn_only decision: %+v", dec)
	}
	if err := mgr.Connect(); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && mgr.Status().State != StateConnected {
		time.Sleep(10 * time.Millisecond)
	}
	if st := mgr.Status(); st.State != StateConnected || st.SystemProxyActive {
		t.Fatalf("expected connected with SystemProxyActive=false in vpn_only, got %+v", st)
	}
	if spMock.applyCount.Load() != 0 {
		t.Fatalf("expected 0 sysproxy applies in vpn_only, got %d", spMock.applyCount.Load())
	}

	// 2. Switch to split_rules while connected -> system proxy enabled immediately, rules respected.
	c := mgr.Config()
	c.RoutingMode = config.RoutingModeSplitRules
	if err := mgr.UpdateConfig(c); err != nil {
		t.Fatalf("UpdateConfig(split_rules): %v", err)
	}
	if st := mgr.Status(); !st.SystemProxyActive {
		t.Fatalf("expected SystemProxyActive=true in split_rules while connected")
	}
	if dec := mgr.Decide("api.corp.internal"); !dec.UseVPN {
		t.Fatalf("expected corp.internal routed via VPN, got %+v", dec)
	}
	if dec := mgr.Decide("public.example.com"); dec.UseVPN {
		t.Fatalf("expected public.example.com routed direct, got %+v", dec)
	}

	// 3. Switch to global while connected -> system proxy stays active, all traffic goes VPN.
	c = mgr.Config()
	c.RoutingMode = config.RoutingModeGlobal
	if err := mgr.UpdateConfig(c); err != nil {
		t.Fatalf("UpdateConfig(global): %v", err)
	}
	if dec := mgr.Decide("public.example.com"); !dec.UseVPN || dec.Reason != "mode:global" {
		t.Fatalf("expected public.example.com routed via VPN in global mode, got %+v", dec)
	}
	if spMock.applyCount.Load() != 1 || spMock.restoreCount.Load() != 0 {
		t.Fatalf("expected 1 apply and 0 restores across split->global, got apply=%d restore=%d",
			spMock.applyCount.Load(), spMock.restoreCount.Load())
	}

	// 4. Switch back to vpn_only -> system proxy restored immediately.
	c = mgr.Config()
	c.RoutingMode = config.RoutingModeVPNOnly
	if err := mgr.UpdateConfig(c); err != nil {
		t.Fatalf("UpdateConfig(vpn_only): %v", err)
	}
	if st := mgr.Status(); st.SystemProxyActive {
		t.Fatalf("expected SystemProxyActive=false after returning to vpn_only")
	}
	if spMock.restoreCount.Load() != 1 {
		t.Fatalf("expected 1 restore call, got %d", spMock.restoreCount.Load())
	}

	// 5. Disconnect restores system proxy when active in global mode.
	c = mgr.Config()
	c.RoutingMode = config.RoutingModeGlobal
	if err := mgr.UpdateConfig(c); err != nil {
		t.Fatalf("UpdateConfig(global 2): %v", err)
	}
	if st := mgr.Status(); !st.SystemProxyActive {
		t.Fatalf("expected SystemProxyActive=true before Disconnect")
	}
	mgr.Disconnect()
	if st := mgr.Status(); st.SystemProxyActive {
		t.Fatalf("expected SystemProxyActive=false after Disconnect")
	}
	if spMock.restoreCount.Load() != 2 {
		t.Fatalf("expected 2 restores total after Disconnect, got %d", spMock.restoreCount.Load())
	}
}

func newTaggedStubClient(proto, ip, tag string) *stubClient {
	return &stubClient{
		info: Info{
			Protocol:    proto,
			LocalIP:     netip.MustParseAddr(ip),
			DNS:         []netip.Addr{netip.MustParseAddr("10.0.0.1")},
			CipherSuite: "stub-" + tag,
		},
		dialFn: func(ctx context.Context, network, addr string) (net.Conn, error) {
			c1, c2 := net.Pipe()
			go func() {
				defer func() { _ = c2.Close() }()
				_, _ = io.WriteString(c2, tag)
			}()
			return c1, nil
		},
	}
}

func TestManagerMultiSessionRouting(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:0"
	cfg.RoutingMode = config.RoutingModeSplitRules
	cfg.Profiles = []config.VPNProfile{
		{
			ID:                "prof-a",
			Name:              "Corp-A",
			Protocol:          config.ProtocolIKEv2,
			Server:            "a.example.com",
			AuthMode:          config.AuthModeEAP,
			Username:          "alice",
			Password:          "pw",
			OutboundInterface: "en0",
		},
		{
			ID:                "prof-b",
			Name:              "Corp-B",
			Protocol:          config.ProtocolAnyConnect,
			Server:            "b.example.com:443",
			Cookie:            "tok-b",
			OutboundInterface: "en7",
		},
	}
	cfg.ActiveProfileID = "prof-a"
	cfg.Rules = []config.Rule{
		{Type: "DOMAIN-SUFFIX", Value: "a.internal", Policy: "prof-a", Enabled: true},
		{Type: "DOMAIN-SUFFIX", Value: "b.internal", Policy: "prof-b", Enabled: true},
	}

	mgr, err := NewManager(cfgPath, cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Shutdown()

	spMock := &stubSysProxyBackend{}
	mgr.sysProxy = sysproxy.NewController(spMock, nil)

	clientA := newTaggedStubClient(config.ProtocolIKEv2, "10.1.0.2", "A")
	clientB := newTaggedStubClient(config.ProtocolAnyConnect, "10.2.0.2", "B")
	mgr.driverLookup = func(protocol string) (Driver, bool) {
		return &stubDriver{
			proto: protocol,
			name:  protocol,
			dialFn: func(ctx context.Context, opts DialOptions) (Client, error) {
				if opts.Profile.ID == "prof-a" {
					return clientA, nil
				}
				return clientB, nil
			},
		}, true
	}

	// Connect both profiles concurrently.
	if err := mgr.ConnectProfile("prof-a", false); err != nil {
		t.Fatalf("ConnectProfile A: %v", err)
	}
	if err := mgr.ConnectProfile("prof-b", false); err != nil {
		t.Fatalf("ConnectProfile B: %v", err)
	}

	waitConnected := func(id string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			for _, cs := range mgr.Status().Connections {
				if cs.ProfileID == id && cs.State == StateConnected {
					return
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for profile %s connected: %+v", id, mgr.Status().Connections)
	}
	waitConnected("prof-a")
	waitConnected("prof-b")

	st := mgr.Status()
	if len(st.Connections) != 2 || st.Connections[0].LocalIP != "10.1.0.2" || st.Connections[1].LocalIP != "10.2.0.2" {
		t.Fatalf("unexpected Connections status: %+v", st.Connections)
	}
	c0, c1 := st.Connections[0], st.Connections[1]
	if c0.CipherSuite != "stub-A" || len(c0.TunnelDNS) != 1 || c0.TunnelDNS[0] != "10.0.0.1" || c0.OutboundInterface != "en0" || c0.ConnectedAt == "" {
		t.Fatalf("unexpected connection[0] details: %+v", c0)
	}
	if c1.CipherSuite != "stub-B" || len(c1.TunnelDNS) != 1 || c1.TunnelDNS[0] != "10.0.0.1" || c1.OutboundInterface != "en7" || c1.ConnectedAt == "" {
		t.Fatalf("unexpected connection[1] details: %+v", c1)
	}

	// Routing decisions target distinct profiles.
	decA := mgr.Decide("api.a.internal")
	if !decA.UseVPN || decA.ProfileID != "prof-a" || decA.Via != "Corp-A" {
		t.Fatalf("unexpected decA: %+v", decA)
	}
	decB := mgr.Decide("api.b.internal")
	if !decB.UseVPN || decB.ProfileID != "prof-b" || decB.Via != "Corp-B" {
		t.Fatalf("unexpected decB: %+v", decB)
	}
	if decDir := mgr.Decide("public.example.com"); decDir.UseVPN {
		t.Fatalf("expected direct for unmatched host in split_rules, got %+v", decDir)
	}

	// vpn_only mode still matches rules first, falls back to default for unmatched.
	c := mgr.Config()
	c.RoutingMode = config.RoutingModeVPNOnly
	if err := mgr.UpdateConfig(c); err != nil {
		t.Fatalf("UpdateConfig(vpn_only): %v", err)
	}
	if dec := mgr.Decide("api.b.internal"); !dec.UseVPN || dec.ProfileID != "prof-b" {
		t.Fatalf("expected vpn_only to honor rule to prof-b, got %+v", dec)
	}
	if dec := mgr.Decide("public.example.com"); !dec.UseVPN || dec.ProfileID != "prof-a" || dec.Reason != "mode:vpn_only" {
		t.Fatalf("expected vpn_only unmatched to hit default prof-a, got %+v", dec)
	}

	// DialVPN routes to the exact client.
	readTag := func(profileID string) string {
		t.Helper()
		conn, err := mgr.DialVPN(context.Background(), profileID, "10.0.0.5", "80")
		if err != nil {
			t.Fatalf("DialVPN(%s): %v", profileID, err)
		}
		defer conn.Close()
		b, err := io.ReadAll(conn)
		if err != nil {
			t.Fatalf("ReadAll(%s): %v", profileID, err)
		}
		return string(b)
	}
	if got := readTag("prof-a"); got != "A" {
		t.Fatalf("expected tag A, got %q", got)
	}
	if got := readTag("prof-b"); got != "B" {
		t.Fatalf("expected tag B, got %q", got)
	}

	// Disconnect A: A closes, B stays live, default migrates to B, A.Enabled persisted false.
	if err := mgr.DisconnectProfile("prof-a"); err != nil {
		t.Fatalf("DisconnectProfile A: %v", err)
	}
	if !clientA.closed.Load() {
		t.Fatalf("expected clientA to be closed")
	}
	if clientB.closed.Load() {
		t.Fatalf("expected clientB to stay open")
	}
	st = mgr.Status()
	if st.ActiveProfileID != "prof-b" {
		t.Fatalf("expected default migrated to prof-b, got %q", st.ActiveProfileID)
	}
	if st.State != StateConnected {
		t.Fatalf("expected aggregate state still connected, got %q", st.State)
	}

	// Fail-closed: dialing disconnected prof-a returns an error instead of falling back.
	if _, err := mgr.DialVPN(context.Background(), "prof-a", "10.0.0.5", "80"); err == nil {
		t.Fatalf("expected error when dialing disconnected prof-a")
	}

	loaded, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("Load config: %v", err)
	}
	if loaded.Profiles[0].Enabled || !loaded.Profiles[1].Enabled {
		t.Fatalf("unexpected persisted Enabled flags: A=%v B=%v", loaded.Profiles[0].Enabled, loaded.Profiles[1].Enabled)
	}

	// Global Disconnect closes B without clearing Enabled, then Connect restores only B.
	mgr.Disconnect()
	if !clientB.closed.Load() {
		t.Fatalf("expected clientB closed after global Disconnect")
	}
	clientA.closed.Store(false)
	clientB.closed.Store(false)
	if err := mgr.Connect(); err != nil {
		t.Fatalf("global Connect: %v", err)
	}
	waitConnected("prof-b")
	for _, cs := range mgr.Status().Connections {
		if cs.ProfileID == "prof-a" && cs.State != StateDisconnected {
			t.Fatalf("expected prof-a to remain disconnected on global Connect, got %q", cs.State)
		}
	}
}

func TestManagerRuleSetRoutingAndRefresh(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("DOMAIN-SUFFIX,tiger.internal\nIP-CIDR,10.88.0.0/16,no-resolve\n"))
	}))
	defer srv.Close()

	rsURL := srv.URL + "/tiger.list"
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:0"
	cfg.RoutingMode = config.RoutingModeSplitRules
	cfg.Profiles = []config.VPNProfile{
		{ID: "prof-a", Name: "Default", Server: "a.example.com", AuthMode: config.AuthModeEAP, Username: "u", Password: "p"},
		{ID: "prof-t", Name: "TigerVPN", Server: "t.example.com", AuthMode: config.AuthModeEAP, Username: "u", Password: "p"},
	}
	cfg.ActiveProfileID = "prof-a"
	cfg.Rules = []config.Rule{
		{Type: "RULE-SET", Value: rsURL, Policy: "prof-t", Comment: "Tiger Set", Enabled: true},
	}

	mgr, err := NewManager(cfgPath, cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	mgr.SetRuleSetHTTPClient(srv.Client())

	// Non-configured URL must be rejected.
	if _, _, err := mgr.RefreshRuleSets(context.Background(), "https://evil.example.com/list", true); err == nil {
		t.Fatalf("expected unconfigured rule-set URL to be rejected")
	}

	// Refresh configured rule-set and verify routing + snippet.
	statuses, errs, err := mgr.RefreshRuleSets(context.Background(), rsURL, true)
	if err != nil || len(errs) != 0 {
		t.Fatalf("RefreshRuleSets failed: err=%v errs=%v", err, errs)
	}
	if statuses[rsURL].RuleCount != 2 {
		t.Fatalf("expected 2 rules loaded, got %+v", statuses[rsURL])
	}

	dec := mgr.Decide("api.tiger.internal")
	if !dec.UseVPN || dec.ProfileID != "prof-t" || dec.Via != "TigerVPN" || !strings.Contains(dec.Reason, "Tiger Set") {
		t.Fatalf("unexpected Decide result for rule-set host: %+v", dec)
	}
	decIP := mgr.Decide("10.88.1.9")
	if !decIP.UseVPN || decIP.ProfileID != "prof-t" {
		t.Fatalf("unexpected Decide result for rule-set IP: %+v", decIP)
	}
	if mgr.Decide("public.example.com").UseVPN {
		t.Fatalf("expected unmatched host direct in split_rules")
	}

	snip := mgr.ProxySnippet()
	wantLine := "RULE-SET, " + rsURL + ", Vane-Mode"
	if !strings.Contains(snip, "[Proxy Group]") ||
		!strings.Contains(snip, "Vane-Mode = select, Vane, DIRECT") ||
		!strings.Contains(snip, wantLine) ||
		strings.Contains(snip, wantLine+", no-resolve") {
		t.Fatalf("unexpected ProxySnippet:\n%s", snip)
	}

	yamlSnip := mgr.ProxySnippetYAML()
	for _, want := range []string{
		"rule-providers:",
		"type: http",
		"behavior: classical",
		`url: "` + rsURL + `"`,
		"path: ./ruleset/",
		"- RULE-SET,",
	} {
		if !strings.Contains(yamlSnip, want) {
			t.Fatalf("unexpected ProxySnippetYAML (missing %q):\n%s", want, yamlSnip)
		}
	}
	if strings.Contains(yamlSnip, "RULE-SET,http") {
		t.Fatalf("YAML rules should reference provider name rather than raw URL:\n%s", yamlSnip)
	}

	mgr.StartRuleSetAutoRefresh(time.Hour)
	mgr.Shutdown()

	// New manager on the same configPath loads cached rule-set from disk offline.
	mgr2, err := NewManager(cfgPath, cfg)
	if err != nil {
		t.Fatalf("NewManager 2: %v", err)
	}
	defer mgr2.Shutdown()

	dec2 := mgr2.Decide("api.tiger.internal")
	if !dec2.UseVPN || dec2.ProfileID != "prof-t" {
		t.Fatalf("expected offline disk cache to match immediately, got %+v", dec2)
	}
}

func TestManagerRuleHitsPreserveAndReset(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:0"
	cfg.RoutingMode = config.RoutingModeSplitRules
	cfg.Rules = []config.Rule{
		{Type: "DOMAIN-KEYWORD", Value: "alpha", Enabled: true},
		{Type: "DOMAIN-SUFFIX", Value: "beta.internal", Enabled: true},
		{Type: "IP-CIDR", Value: "10.10.0.0/16", Enabled: true},
	}

	mgr, err := NewManager(cfgPath, cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Shutdown()

	mgr.Decide("alpha.test")
	mgr.Decide("sub.alpha.test")
	mgr.Decide("api.beta.internal")
	mgr.Decide("unmatched.example")

	st := mgr.Status()
	if len(st.RuleHits) != 3 || st.RuleHits[0] != 2 || st.RuleHits[1] != 1 || st.RuleHits[2] != 0 {
		t.Fatalf("unexpected RuleHits: %v", st.RuleHits)
	}

	// Editing a comment and deleting an unrelated rule keeps unchanged rules' hit counts.
	next := mgr.Config()
	next.Rules = []config.Rule{
		{Type: "DOMAIN-KEYWORD", Value: "alpha", Comment: "updated comment", Enabled: true},
		{Type: "DOMAIN-SUFFIX", Value: "beta.internal", Enabled: true},
		{Type: "DOMAIN", Value: "gamma.internal", Enabled: true},
	}
	if err := mgr.UpdateConfig(next); err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}
	st = mgr.Status()
	if len(st.RuleHits) != 3 || st.RuleHits[0] != 2 || st.RuleHits[1] != 1 || st.RuleHits[2] != 0 {
		t.Fatalf("expected RuleHits preserved after update, got %v", st.RuleHits)
	}

	// Reset zeroes all counters.
	mgr.ResetRuleHits()
	st = mgr.Status()
	if len(st.RuleHits) != 3 || st.RuleHits[0] != 0 || st.RuleHits[1] != 0 || st.RuleHits[2] != 0 {
		t.Fatalf("expected RuleHits reset to zero, got %v", st.RuleHits)
	}
}

func TestManagerProxySnippetDefaults(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:0"
	cfg.Rules = []config.Rule{
		{Type: "DOMAIN-SUFFIX", Value: "disabled.example", Enabled: false},
	}

	mgr, err := NewManager(cfgPath, cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Shutdown()

	snip := mgr.ProxySnippet()
	for _, want := range []string{
		"[Proxy]\nVane = socks5, 127.0.0.1, 0",
		"[Proxy Group]",
		"Vane-Mode = select, Vane, DIRECT",
		"[Rule]",
		"DOMAIN-SUFFIX, example.internal, Vane-Mode",
		"IP-CIDR, 10.0.0.0/8, Vane-Mode, no-resolve",
	} {
		if !strings.Contains(snip, want) {
			t.Fatalf("default snippet missing %q:\n%s", want, snip)
		}
	}
	if strings.Contains(snip, `"`) || strings.Contains(snip, "disabled.example") {
		t.Fatalf("default snippet should not contain quotes or disabled rules:\n%s", snip)
	}

	// Enabled mixed rules: only enabled emitted, IP-CIDR/IP-CIDR6 carry no-resolve, domain rules do not.
	next := mgr.Config()
	next.Rules = []config.Rule{
		{Type: "DOMAIN", Value: "abc.xyz", Enabled: true},
		{Type: "DOMAIN-SUFFIX", Value: "corp.internal", Enabled: true},
		{Type: "IP-CIDR", Value: "10.20.30.40/32", Enabled: true},
		{Type: "IP-CIDR6", Value: "fd00::/8", Enabled: true},
		{Type: "DOMAIN", Value: "off.internal", Enabled: false},
	}
	if err := mgr.UpdateConfig(next); err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}

	snip = mgr.ProxySnippet()
	for _, want := range []string{
		"Vane = socks5, 127.0.0.1, 0",
		"Vane-Mode = select, Vane, DIRECT",
		"DOMAIN, abc.xyz, Vane-Mode\n",
		"DOMAIN-SUFFIX, corp.internal, Vane-Mode\n",
		"IP-CIDR, 10.20.30.40/32, Vane-Mode, no-resolve\n",
		"IP-CIDR6, fd00::/8, Vane-Mode, no-resolve\n",
	} {
		if !strings.Contains(snip, want) {
			t.Fatalf("custom snippet missing %q:\n%s", want, snip)
		}
	}
	if strings.Contains(snip, `"`) || strings.Contains(snip, "off.internal") ||
		strings.Contains(snip, "DOMAIN, abc.xyz, Vane-Mode, no-resolve") ||
		strings.Contains(snip, "DOMAIN-SUFFIX, corp.internal, Vane-Mode, no-resolve") {
		t.Fatalf("unexpected content in custom snippet:\n%s", snip)
	}
}

func TestManagerProxySnippetYAML(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:0"
	cfg.Rules = []config.Rule{
		{Type: "DOMAIN-SUFFIX", Value: "disabled.example", Enabled: false},
	}

	mgr, err := NewManager(cfgPath, cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Shutdown()

	// 1. Default snippet without enabled rules.
	yamlSnip := mgr.ProxySnippetYAML()
	for _, want := range []string{
		"proxies:\n  - name: Vane\n    type: socks5\n    server: 127.0.0.1\n    port: 0\n    udp: false",
		"proxy-groups:",
		"- name: Vane-Mode",
		"type: select",
		"- Vane",
		"- DIRECT",
		"rules:",
		"- DOMAIN-SUFFIX,example.internal,Vane-Mode",
		"- IP-CIDR,10.0.0.0/8,Vane-Mode,no-resolve",
	} {
		if !strings.Contains(yamlSnip, want) {
			t.Fatalf("default YAML snippet missing %q:\n%s", want, yamlSnip)
		}
	}
	if strings.Contains(yamlSnip, "rule-providers:") || strings.Contains(yamlSnip, "disabled.example") {
		t.Fatalf("unexpected content in default YAML snippet:\n%s", yamlSnip)
	}

	// 2. Mixed rules with duplicate/non-ASCII RULE-SET comments and query URL.
	next := mgr.Config()
	rs1 := "https://example.com/list.yaml?token=abc&v=1"
	rs2 := "https://example.com/other.list?foo=bar"
	next.Rules = []config.Rule{
		{Type: "DOMAIN", Value: "abc.xyz", Enabled: true},
		{Type: "DOMAIN-SUFFIX", Value: "corp.internal", Enabled: true},
		{Type: "IP-CIDR", Value: "10.20.30.40/32", Enabled: true},
		{Type: "IP-CIDR6", Value: "fd00::/8", Enabled: true},
		{Type: "DOMAIN", Value: "off.internal", Enabled: false},
		{Type: "RULE-SET", Value: rs1, Comment: "内网集合", Enabled: true},
		{Type: "RULE-SET", Value: rs1, Comment: "内网集合重复", Enabled: true},
		{Type: "RULE-SET", Value: rs2, Comment: "公司内网!", Enabled: true},
	}
	if err := mgr.UpdateConfig(next); err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}
	yamlSnip = mgr.ProxySnippetYAML()
	for _, want := range []string{
		"rule-providers:",
		"  vane-ruleset:\n    type: http\n    behavior: classical\n    url: \"https://example.com/list.yaml?token=abc&v=1\"\n    path: ./ruleset/vane-ruleset.yaml\n    interval: 21600",
		"  vane-ruleset-2:\n    type: http\n    behavior: classical\n    url: \"https://example.com/other.list?foo=bar\"\n    path: ./ruleset/vane-ruleset-2.yaml\n    interval: 21600",
		"  - DOMAIN,abc.xyz,Vane-Mode\n",
		"  - DOMAIN-SUFFIX,corp.internal,Vane-Mode\n",
		"  - IP-CIDR,10.20.30.40/32,Vane-Mode,no-resolve\n",
		"  - IP-CIDR6,fd00::/8,Vane-Mode,no-resolve\n",
		"  - RULE-SET,vane-ruleset,Vane-Mode\n",
		"  - RULE-SET,vane-ruleset-2,Vane-Mode\n",
	} {
		if !strings.Contains(yamlSnip, want) {
			t.Fatalf("custom YAML snippet missing %q:\n%s", want, yamlSnip)
		}
	}
	if strings.Contains(yamlSnip, "off.internal") ||
		strings.Contains(yamlSnip, "DOMAIN,abc.xyz,Vane-Mode,no-resolve") ||
		strings.Contains(yamlSnip, "RULE-SET,http") {
		t.Fatalf("unexpected content in custom YAML snippet:\n%s", yamlSnip)
	}

	// 3. IPv6 listen address quotes server field cleanly.
	cfgPathV6 := filepath.Join(t.TempDir(), "config-v6.json")
	cfgV6 := config.DefaultConfig()
	cfgV6.ListenAddr = "[::1]:10808"
	mgrV6, err := NewManager(cfgPathV6, cfgV6)
	if err != nil {
		// Fallback to direct snippet check with config mutation if IPv6 loopback is unavailable.
		nextV6 := mgr.Config()
		nextV6.ListenAddr = "[::1]:10808"
		mgr.mu.Lock()
		mgr.cfg = nextV6
		mgr.mu.Unlock()
		yamlV6 := mgr.ProxySnippetYAML()
		if !strings.Contains(yamlV6, `server: "::1"`) || !strings.Contains(yamlV6, "port: 10808") {
			t.Fatalf("expected quoted IPv6 server and port 10808:\n%s", yamlV6)
		}
		return
	}
	defer mgrV6.Shutdown()
	yamlV6 := mgrV6.ProxySnippetYAML()
	if !strings.Contains(yamlV6, `server: "::1"`) || !strings.Contains(yamlV6, "port: 10808") {
		t.Fatalf("expected quoted IPv6 server and port 10808:\n%s", yamlV6)
	}
}

func TestFallbackDirectPerProfileAndStates(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:0"
	cfg.RoutingMode = config.RoutingModeSplitRules
	cfg.Profiles = []config.VPNProfile{
		{ID: "p-fb", Name: "FallbackOn", Protocol: config.ProtocolAnyConnect, Server: "a.local:443", Cookie: "tok-a", FallbackDirect: true, AutoReconnect: false},
		{ID: "p-strict", Name: "StrictOff", Protocol: config.ProtocolAnyConnect, Server: "b.local:443", Cookie: "tok-b", FallbackDirect: false, AutoReconnect: false},
		{ID: "p-live", Name: "LiveFallback", Protocol: config.ProtocolAnyConnect, Server: "c.local:443", Cookie: "tok-c", FallbackDirect: true, AutoReconnect: true},
	}
	cfg.ActiveProfileID = "p-fb"
	cfg.Rules = []config.Rule{
		{Type: "DOMAIN", Value: "fb.internal", Policy: "p-fb", Enabled: true},
		{Type: "DOMAIN", Value: "strict.internal", Policy: "p-strict", Enabled: true},
		{Type: "DOMAIN", Value: "live.internal", Policy: "p-live", Enabled: true},
	}

	mgr, err := NewManager(filepath.Join(t.TempDir(), "config.json"), cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Shutdown()

	// 1. Undialed: p-fb falls back, p-strict stays VPN (and DialVPN errors).
	d := mgr.Decide("fb.internal")
	if d.UseVPN || !strings.HasPrefix(d.Reason, "fallback:direct (") {
		t.Fatalf("undialed fallback profile: got %+v", d)
	}
	dStrict := mgr.Decide("strict.internal")
	if !dStrict.UseVPN || dStrict.ProfileID != "p-strict" {
		t.Fatalf("strict profile must not fall back: got %+v", dStrict)
	}
	if _, err := mgr.DialVPN(context.Background(), dStrict.ProfileID, "strict.internal", "443"); err == nil {
		t.Fatalf("expected DialVPN error when strict profile is disconnected")
	}

	// 2. Connecting state -> falls back when enabled.
	mgr.mu.Lock()
	mgr.sessions["p-fb"] = &session{profileID: "p-fb", gen: 1, state: StateConnecting, proto: config.ProtocolAnyConnect}
	mgr.mu.Unlock()
	if d := mgr.Decide("fb.internal"); d.UseVPN || !strings.HasPrefix(d.Reason, "fallback:direct (") {
		t.Fatalf("connecting fallback profile: got %+v", d)
	}

	// 3. Error state -> falls back when enabled.
	mgr.mu.Lock()
	mgr.sessions["p-fb"] = &session{profileID: "p-fb", gen: 2, state: StateError, lastErr: "auth expired", proto: config.ProtocolAnyConnect}
	mgr.mu.Unlock()
	if d := mgr.Decide("fb.internal"); d.UseVPN || !strings.HasPrefix(d.Reason, "fallback:direct (") {
		t.Fatalf("error fallback profile: got %+v", d)
	}

	// 4. Connected -> routes via VPN.
	liveClient := newStubClient(config.ProtocolAnyConnect)
	fbClient := newStubClient(config.ProtocolAnyConnect)
	mgr.mu.Lock()
	mgr.sessions["p-live"] = &session{profileID: "p-live", gen: 3, state: StateConnected, proto: config.ProtocolAnyConnect, client: liveClient, connectedAt: time.Now()}
	mgr.sessions["p-fb"] = &session{profileID: "p-fb", gen: 4, state: StateConnected, proto: config.ProtocolAnyConnect, client: fbClient, connectedAt: time.Now()}
	mgr.mu.Unlock()
	if d := mgr.Decide("fb.internal"); !d.UseVPN || d.ProfileID != "p-fb" {
		t.Fatalf("connected fallback profile must use VPN: got %+v", d)
	}
	if d := mgr.Decide("live.internal"); !d.UseVPN || d.ProfileID != "p-live" {
		t.Fatalf("connected live profile must use VPN: got %+v", d)
	}

	// 5. Passive disconnect (e.g. token expired): Status() reflects reality and Decide() falls back.
	fbClient.disconnected.Store(true)
	liveClient.disconnected.Store(true)
	if d := mgr.Decide("fb.internal"); d.UseVPN || !strings.HasPrefix(d.Reason, "fallback:direct (") {
		t.Fatalf("passively disconnected p-fb must fall back: got %+v", d)
	}
	if _, err := mgr.DialVPN(context.Background(), "p-fb", "10.0.0.1", "80"); err == nil {
		t.Fatalf("DialVPN must fail immediately for passively disconnected client")
	}
	st := mgr.Status()
	byID := make(map[string]ConnectionStatus, len(st.Connections))
	for _, cs := range st.Connections {
		byID[cs.ProfileID] = cs
	}
	if byID["p-fb"].State != StateDisconnected || byID["p-fb"].ConnectedAt != "" {
		t.Fatalf("expected p-fb state=disconnected and empty ConnectedAt, got %+v", byID["p-fb"])
	}
	if byID["p-live"].State != StateConnecting || byID["p-live"].ConnectedAt != "" {
		t.Fatalf("expected p-live (auto_reconnect=true) state=connecting and empty ConnectedAt, got %+v", byID["p-live"])
	}
	if st.State != StateConnecting {
		t.Fatalf("expected aggregate state=connecting, got %q", st.State)
	}
	if st.LocalIP != "" {
		t.Fatalf("expected empty aggregate LocalIP when no profile is connected, got %q", st.LocalIP)
	}

	// 6. ConnectProfile(id, false) cleans up the dead session and re-dials.
	freshClient := newStubClient(config.ProtocolAnyConnect)
	mgr.driverLookup = func(protocol string) (Driver, bool) {
		return &stubDriver{
			proto: protocol,
			name:  "AnyConnect",
			dialFn: func(ctx context.Context, opts DialOptions) (Client, error) {
				return freshClient, nil
			},
		}, true
	}
	if err := mgr.ConnectProfile("p-fb", false); err != nil {
		t.Fatalf("ConnectProfile after passive disconnect: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if d := mgr.Decide("fb.internal"); d.UseVPN && d.ProfileID == "p-fb" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if d := mgr.Decide("fb.internal"); !d.UseVPN || d.ProfileID != "p-fb" {
		t.Fatalf("expected p-fb routed back to VPN after reconnect, got %+v", d)
	}
	if !fbClient.closed.Load() {
		t.Fatalf("expected stale dead client closed when ConnectProfile replaced it")
	}

	// 7. vpn_only & global modes follow ActiveProfile().FallbackDirect.
	next := mgr.Config()
	next.RoutingMode = config.RoutingModeVPNOnly
	if err := mgr.UpdateConfig(next); err != nil {
		t.Fatalf("UpdateConfig vpn_only: %v", err)
	}
	freshClient.disconnected.Store(true)
	if d := mgr.Decide("unmatched.example.com"); d.UseVPN || d.Reason != "fallback:direct (mode:vpn_only)" {
		t.Fatalf("vpn_only fallback mismatch: got %+v", d)
	}
	next.RoutingMode = config.RoutingModeGlobal
	if err := mgr.UpdateConfig(next); err != nil {
		t.Fatalf("UpdateConfig global: %v", err)
	}
	if d := mgr.Decide("unmatched.example.com"); d.UseVPN || d.Reason != "fallback:direct (mode:global)" {
		t.Fatalf("global fallback mismatch: got %+v", d)
	}

	// Active profile without FallbackDirect stays fail-closed in vpn_only/global.
	if err := mgr.ActivateProfile("p-strict", false); err != nil {
		t.Fatalf("ActivateProfile: %v", err)
	}
	if d := mgr.Decide("unmatched.example.com"); !d.UseVPN || d.Reason != "mode:global" {
		t.Fatalf("global strict mismatch: got %+v", d)
	}
}

func TestConnectedRequestFailureDoesNotFallback(t *testing.T) {
	// Start a real local HTTP server to prove DialDirect is never called on connected VPN dial failure.
	var directHits atomic.Int32
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		directHits.Add(1)
		_, _ = io.WriteString(w, "direct-hit")
	}))
	defer targetSrv.Close()
	targetAddr := strings.TrimPrefix(targetSrv.URL, "http://")
	targetHost, targetPortStr, err := net.SplitHostPort(targetAddr)
	if err != nil {
		t.Fatalf("SplitHostPort: %v", err)
	}

	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:0"
	cfg.RoutingMode = config.RoutingModeVPNOnly
	cfg.Profiles = []config.VPNProfile{
		{ID: "p-on", Name: "ConnectedFB", Protocol: config.ProtocolAnyConnect, Server: "vpn.local:443", Cookie: "tok", FallbackDirect: true},
	}
	cfg.ActiveProfileID = "p-on"

	mgr, err := NewManager(filepath.Join(t.TempDir(), "config.json"), cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Shutdown()

	failingClient := &stubClient{
		info: Info{Protocol: config.ProtocolAnyConnect, LocalIP: netip.MustParseAddr("10.0.0.2")},
		dialFn: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return nil, errors.New("simulated remote tcp refused")
		},
	}
	mgr.mu.Lock()
	mgr.sessions["p-on"] = &session{profileID: "p-on", gen: 1, state: StateConnected, proto: config.ProtocolAnyConnect, client: failingClient, connectedAt: time.Now()}
	mgr.mu.Unlock()

	proxyAddr := mgr.Status().Proxy.ListenAddr

	// 1. SOCKS5 CONNECT must fail and never hit direct targetSrv.
	var portNum int
	for _, ch := range targetPortStr {
		portNum = portNum*10 + int(ch-'0')
	}
	c, err := net.DialTimeout("tcp", proxyAddr, 3*time.Second)
	if err != nil {
		t.Fatalf("dial proxy: %v", err)
	}
	defer func() { _ = c.Close() }()
	_, _ = c.Write([]byte{0x05, 0x01, 0x00})
	authResp := make([]byte, 2)
	if _, err := io.ReadFull(c, authResp); err != nil {
		t.Fatalf("socks5 auth read: %v", err)
	}
	ip4 := net.ParseIP(targetHost).To4()
	req := []byte{0x05, 0x01, 0x00, 0x01, ip4[0], ip4[1], ip4[2], ip4[3], byte(portNum >> 8), byte(portNum)}
	_, _ = c.Write(req)
	rep := make([]byte, 10)
	if _, err := io.ReadFull(c, rep); err != nil {
		t.Fatalf("socks5 reply read: %v", err)
	}
	if rep[1] == 0x00 {
		t.Fatalf("expected SOCKS5 error when connected VPN dial failed, got success")
	}

	// 2. HTTP CONNECT must return 502 and never hit direct targetSrv.
	c2, err := net.DialTimeout("tcp", proxyAddr, 3*time.Second)
	if err != nil {
		t.Fatalf("dial proxy HTTP: %v", err)
	}
	defer func() { _ = c2.Close() }()
	_, _ = io.WriteString(c2, "CONNECT "+targetAddr+" HTTP/1.1\r\nHost: "+targetAddr+"\r\n\r\n")
	br := bufio.NewReader(c2)
	statusLine, err := br.ReadString('\n')
	if err != nil {
		t.Fatalf("http connect reply read: %v", err)
	}
	if !strings.Contains(statusLine, "502") {
		t.Fatalf("expected 502 Bad Gateway when connected VPN dial failed, got %q", statusLine)
	}

	if directHits.Load() != 0 {
		t.Fatalf("expected 0 direct hits when VPN is connected and request fails, got %d", directHits.Load())
	}
}

func TestManagerDialDirectPreventsLoopAndAllowsLocalFallback(t *testing.T) {
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "fallback-ok")
	}))
	defer targetSrv.Close()

	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:0"
	cfg.RoutingMode = config.RoutingModeVPNOnly
	cfg.Profiles = []config.VPNProfile{
		{ID: "p-fb", Name: "DisconnectedFB", Protocol: config.ProtocolAnyConnect, Server: "vpn.local:443", Cookie: "tok", FallbackDirect: true},
	}
	cfg.ActiveProfileID = "p-fb"

	mgr, err := NewManager(filepath.Join(t.TempDir(), "config.json"), cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Shutdown()

	proxyAddr := mgr.Status().Proxy.ListenAddr

	// 1. Direct fallback to Vane's own proxy listener must fail immediately (no self-loop storm).
	cLoop, err := net.DialTimeout("tcp", proxyAddr, 3*time.Second)
	if err != nil {
		t.Fatalf("dial proxy: %v", err)
	}
	defer func() { _ = cLoop.Close() }()
	_, _ = io.WriteString(cLoop, "CONNECT "+proxyAddr+" HTTP/1.1\r\nHost: "+proxyAddr+"\r\n\r\n")
	lineLoop, err := bufio.NewReader(cLoop).ReadString('\n')
	if err != nil || !strings.Contains(lineLoop, "502") {
		t.Fatalf("expected 502 on self-proxy loop target, got line=%q err=%v", lineLoop, err)
	}

	// 2. Direct fallback to a fake-IP (198.18.0.0/15) must fail immediately without routing loop.
	cFake, err := net.DialTimeout("tcp", proxyAddr, 3*time.Second)
	if err != nil {
		t.Fatalf("dial proxy for fake-IP: %v", err)
	}
	defer func() { _ = cFake.Close() }()
	_, _ = io.WriteString(cFake, "CONNECT 198.18.0.88:443 HTTP/1.1\r\nHost: 198.18.0.88:443\r\n\r\n")
	lineFake, err := bufio.NewReader(cFake).ReadString('\n')
	if err != nil || !strings.Contains(lineFake, "502") {
		t.Fatalf("expected 502 on fake-IP direct target, got line=%q err=%v", lineFake, err)
	}

	// 3. Legitimate disconnected fallback to local HTTP server succeeds cleanly.
	proxyURL, err := url.Parse("http://" + proxyAddr)
	if err != nil {
		t.Fatalf("url.Parse: %v", err)
	}
	cli := &http.Client{
		Timeout:   3 * time.Second,
		Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)},
	}
	resp, err := cli.Get(targetSrv.URL + "/health")
	if err != nil {
		t.Fatalf("expected legitimate fallback direct request to succeed, got: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "fallback-ok" {
		t.Fatalf("unexpected fallback response: status=%d body=%q", resp.StatusCode, string(body))
	}
}
