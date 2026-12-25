package sysproxy

import (
	"errors"
	"slices"
	"testing"
)

type mockBackend struct {
	applyCalls  []Target
	updateCalls []struct {
		services []string
		target   Target
	}
	restoreCalls []Snapshot

	applyErr   error
	updateErr  error
	restoreErr error
	snap       Snapshot
}

func (m *mockBackend) Apply(target Target) (Snapshot, error) {
	m.applyCalls = append(m.applyCalls, cloneTarget(target))
	if m.applyErr != nil {
		return Snapshot{}, m.applyErr
	}
	return m.snap, nil
}

func (m *mockBackend) Update(services []string, target Target) error {
	m.updateCalls = append(m.updateCalls, struct {
		services []string
		target   Target
	}{services: append([]string(nil), services...), target: cloneTarget(target)})
	return m.updateErr
}

func (m *mockBackend) Restore(snap Snapshot) error {
	m.restoreCalls = append(m.restoreCalls, snap)
	return m.restoreErr
}

func TestBuildTargetAndBypassList(t *testing.T) {
	tgt, err := BuildTarget("0.0.0.0:10808", "https://vpn.corp.example.com:443/path")
	if err != nil {
		t.Fatalf("BuildTarget: %v", err)
	}
	if tgt.Host != "127.0.0.1" || tgt.Port != "10808" {
		t.Fatalf("unexpected target host:port = %s:%s", tgt.Host, tgt.Port)
	}
	if !slices.Contains(tgt.Bypass, "vpn.corp.example.com") {
		t.Fatalf("expected VPN host in bypass list, got %v", tgt.Bypass)
	}
	for _, forbidden := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"} {
		if slices.Contains(tgt.Bypass, forbidden) {
			t.Fatalf("bypass list must NOT include private CIDR %s: %v", forbidden, tgt.Bypass)
		}
	}

	tgtEmpty, err := BuildTarget(":10808", "1.2.3.4:500")
	if err != nil {
		t.Fatalf("BuildTarget(:10808): %v", err)
	}
	if tgtEmpty.Host != "127.0.0.1" || !slices.Contains(tgtEmpty.Bypass, "1.2.3.4") {
		t.Fatalf("unexpected target for :10808: %+v", tgtEmpty)
	}

	tgtV6, err := BuildTarget("[::]:10808", "vpn.corp.example.com")
	if err != nil {
		t.Fatalf("BuildTarget([::]): %v", err)
	}
	if tgtV6.Host != "127.0.0.1" {
		t.Fatalf("expected [::] mapped to 127.0.0.1, got %q", tgtV6.Host)
	}
	// Duplicate host check (case-insensitive localhost).
	list := BuildBypassList("LOCALHOST:443")
	count := 0
	for _, item := range list {
		if item == "localhost" || item == "LOCALHOST" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected deduplicated localhost in bypass list, got %v", list)
	}

	if _, err := BuildTarget("invalid", ""); err == nil {
		t.Fatalf("expected error for invalid listen address")
	}
}

func TestControllerLifecyclePreservesInitialSnapshot(t *testing.T) {
	initial := Snapshot{
		Services: []ServiceSnapshot{
			{
				Service:   "Wi-Fi",
				Web:       ProxyEndpoint{Enabled: true, Server: "127.0.0.1", Port: "8234"},
				SecureWeb: ProxyEndpoint{Enabled: true, Server: "127.0.0.1", Port: "8234"},
				Socks:     ProxyEndpoint{Enabled: true, Server: "127.0.0.1", Port: "8235"},
				Bypass:    []string{"localhost", "*.local"},
			},
		},
	}
	mock := &mockBackend{snap: initial}
	ctrl := NewController(mock, nil)

	t1 := Target{Host: "127.0.0.1", Port: "10808", Bypass: []string{"127.0.0.1", "vpn.example.com"}}
	if err := ctrl.Enable(t1); err != nil {
		t.Fatalf("Enable(t1): %v", err)
	}
	active, lastErr := ctrl.State()
	if !active || lastErr != "" {
		t.Fatalf("expected active=true err='', got %v %q", active, lastErr)
	}

	// Idempotent enable with identical target does not re-apply.
	if err := ctrl.Enable(t1); err != nil {
		t.Fatalf("Enable(t1) repeat: %v", err)
	}
	if len(mock.applyCalls) != 1 || len(mock.updateCalls) != 0 {
		t.Fatalf("expected 1 apply and 0 updates, got apply=%d update=%d", len(mock.applyCalls), len(mock.updateCalls))
	}

	// Target change calls Update while keeping the original snapshot intact.
	t2 := Target{Host: "127.0.0.1", Port: "10809", Bypass: []string{"127.0.0.1", "vpn2.example.com"}}
	if err := ctrl.Enable(t2); err != nil {
		t.Fatalf("Enable(t2): %v", err)
	}
	if len(mock.applyCalls) != 1 || len(mock.updateCalls) != 1 {
		t.Fatalf("expected 1 apply and 1 update, got apply=%d update=%d", len(mock.applyCalls), len(mock.updateCalls))
	}
	if !slices.Equal(mock.updateCalls[0].services, []string{"Wi-Fi"}) || mock.updateCalls[0].target.Port != "10809" {
		t.Fatalf("unexpected update call: %+v", mock.updateCalls[0])
	}

	// Disable restores the exact initial snapshot.
	if err := ctrl.Disable(); err != nil {
		t.Fatalf("Disable: %v", err)
	}
	active, lastErr = ctrl.State()
	if active || lastErr != "" {
		t.Fatalf("expected active=false err='', got %v %q", active, lastErr)
	}
	if len(mock.restoreCalls) != 1 || mock.restoreCalls[0].Services[0].Web.Port != "8234" {
		t.Fatalf("expected initial snapshot restored, got %+v", mock.restoreCalls)
	}

	// Repeating Disable is a no-op.
	if err := ctrl.Disable(); err != nil {
		t.Fatalf("Disable repeat: %v", err)
	}
	if len(mock.restoreCalls) != 1 {
		t.Fatalf("expected no extra restore call, got %d", len(mock.restoreCalls))
	}
}

func TestControllerRecordsErrors(t *testing.T) {
	mock := &mockBackend{applyErr: errors.New("boom")}
	ctrl := NewController(mock, nil)

	err := ctrl.Enable(Target{Host: "127.0.0.1", Port: "10808"})
	if err == nil {
		t.Fatalf("expected error from Apply")
	}
	active, lastErr := ctrl.State()
	if active || lastErr != "boom" {
		t.Fatalf("expected active=false lastErr='boom', got %v %q", active, lastErr)
	}

	// Subsequent Disable clears lastErr even when inactive.
	if err := ctrl.Disable(); err != nil {
		t.Fatalf("Disable: %v", err)
	}
	_, lastErr = ctrl.State()
	if lastErr != "" {
		t.Fatalf("expected cleared lastErr, got %q", lastErr)
	}
}

func TestCrossPlatformBypassAndProxyFormatting(t *testing.T) {
	if got := formatWindowsProxyServer("127.0.0.1", "10808"); got != "127.0.0.1:10808" {
		t.Fatalf("formatWindowsProxyServer = %q", got)
	}
	if got := formatWindowsProxyServer("::1", "10808"); got != "[::1]:10808" {
		t.Fatalf("formatWindowsProxyServer IPv6 = %q", got)
	}

	bypass := BuildBypassList("vpn.corp.example.com")
	winBypass := formatWindowsBypass(bypass)
	if winBypass != "127.0.0.1;localhost;::1;*.local;169.254.*;timestamp.apple.com;vpn.corp.example.com" {
		t.Fatalf("unexpected formatWindowsBypass: %q", winBypass)
	}

	gnome := formatGSettingsIgnoreHosts([]string{"127.0.0.1", "169.254/16", `a'b\c`})
	wantGnome := `['127.0.0.1', '169.254.0.0/16', 'a\'b\\c']`
	if gnome != wantGnome {
		t.Fatalf("formatGSettingsIgnoreHosts = %q, want %q", gnome, wantGnome)
	}

	if got := unquoteGSettingsString(" 'manual'\n"); got != "manual" {
		t.Fatalf("unquoteGSettingsString = %q, want manual", got)
	}
	if got := unquoteGSettingsString(`'a\'b\\c'`); got != `a'b\c` {
		t.Fatalf("unquoteGSettingsString escaped = %q", got)
	}

	kde := formatKDENoProxy([]string{"127.0.0.1", "169.254/16", "vpn.corp.example.com"})
	if kde != "127.0.0.1,169.254.0.0/16,vpn.corp.example.com" {
		t.Fatalf("formatKDENoProxy = %q", kde)
	}
}
