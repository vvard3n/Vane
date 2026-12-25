//go:build darwin

package sysproxy

import (
	"slices"
	"testing"
)

func TestParseNetworkServiceOrder(t *testing.T) {
	sample := []byte(`An asterisk (*) denotes that a network service is disabled.
(*) PPPoE
(Hardware Port: Wi-Fi, Device: en1)

(1) Ethernet
(Hardware Port: Ethernet, Device: en0)

(2) Wi-Fi
(Hardware Port: Wi-Fi, Device: en1)

(3) Thunderbolt Bridge
(Hardware Port: Thunderbolt Bridge, Device: bridge0)

(4) CorpVPN
(Hardware Port: com.example.corpvpn, Device: )

(5) MeshVPN
(Hardware Port: com.example.meshvpn, Device: )
`)
	got := parseNetworkServiceOrder(sample)
	want := []serviceEntry{
		{Service: "Ethernet", Device: "en0"},
		{Service: "Wi-Fi", Device: "en1"},
		{Service: "Thunderbolt Bridge", Device: "bridge0"},
		{Service: "CorpVPN", Device: ""},
		{Service: "MeshVPN", Device: ""},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("parseNetworkServiceOrder mismatch:\n got: %+v\nwant: %+v", got, want)
	}
}

func TestParseProxyStateAndBypass(t *testing.T) {
	onRaw := []byte(`Enabled: Yes
Server: 127.0.0.1
Port: 8234
Authenticated Proxy Enabled: 0
`)
	ep := parseProxyState(onRaw)
	if !ep.Enabled || ep.Server != "127.0.0.1" || ep.Port != "8234" {
		t.Fatalf("unexpected enabled proxy state: %+v", ep)
	}

	offRaw := []byte(`Enabled: No
Server: 
Port: 0
Authenticated Proxy Enabled: 0
`)
	epOff := parseProxyState(offRaw)
	if epOff.Enabled || epOff.Server != "" || epOff.Port != "0" {
		t.Fatalf("unexpected disabled proxy state: %+v", epOff)
	}

	bypassRaw := []byte(`127.0.0.0/8
localhost
*.local
`)
	domains := parseBypassDomains(bypassRaw)
	want := []string{"127.0.0.0/8", "localhost", "*.local"}
	if !slices.Equal(domains, want) {
		t.Fatalf("parseBypassDomains mismatch: got %v want %v", domains, want)
	}

	emptyBypass := []byte("There aren't any Bypass Domains set on Wi-Fi.\n")
	if got := parseBypassDomains(emptyBypass); got != nil {
		t.Fatalf("expected nil for empty bypass domains, got %v", got)
	}
}
