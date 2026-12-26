package netif

import (
	"context"
	"testing"
	"time"
)

func TestResolvePacketTarget(t *testing.T) {
	cases := []struct {
		network  string
		addr     string
		wantNet  string
		wantAddr string
		wantV6   bool
	}{
		{"udp", "1.1.1.1:500", "udp4", "0.0.0.0:0", false},
		{"udp", "[2001:db8::1]:500", "udp6", "[::]:0", true},
		{"udp", "invalid-no-port", "udp4", "0.0.0.0:0", false},
	}
	for _, tc := range cases {
		gotNet, gotAddr, gotV6 := resolvePacketTarget(tc.network, tc.addr)
		if gotNet != tc.wantNet || gotAddr != tc.wantAddr || gotV6 != tc.wantV6 {
			t.Errorf("resolvePacketTarget(%q, %q) = (%q, %q, %v), want (%q, %q, %v)",
				tc.network, tc.addr, gotNet, gotAddr, gotV6, tc.wantNet, tc.wantAddr, tc.wantV6)
		}
	}
}

func TestEncodeWindowsUnicastIF(t *testing.T) {
	if got := encodeWindowsIPv4UnicastIF(0x00000007); got != [4]byte{0, 0, 0, 7} {
		t.Errorf("encodeWindowsIPv4UnicastIF(7) = %v, want [0 0 0 7]", got)
	}
	if got := encodeWindowsIPv4UnicastIF(0x01020304); got != [4]byte{1, 2, 3, 4} {
		t.Errorf("encodeWindowsIPv4UnicastIF(0x01020304) = %v, want [1 2 3 4]", got)
	}
	if got := encodeWindowsIPv6UnicastIF(0x01020304); got != [4]byte{4, 3, 2, 1} {
		t.Errorf("encodeWindowsIPv6UnicastIF(0x01020304) = %v, want [4 3 2 1]", got)
	}
}

func TestIsIgnoredVirtualInterface(t *testing.T) {
	cases := []struct {
		goos string
		name string
		want bool
	}{
		{"darwin", "awdl0", true},
		{"darwin", "utun3", true},
		{"darwin", "en0", false},
		{"darwin", "docker0", false},
		{"linux", "veth1234", true},
		{"linux", "docker0", true},
		{"linux", "br-abcd", true},
		{"linux", "virbr0", true},
		{"linux", "cni0", true},
		{"linux", "flannel.1", true},
		{"linux", "tun0", true},
		{"linux", "tap0", true},
		{"linux", "wg0", true},
		{"linux", "tailscale0", true},
		{"linux", "eth0", false},
		{"linux", "wlan0", false},
		{"windows", "utun0", true},
		{"windows", "Ethernet", false},
		{"windows", "Wi-Fi", false},
	}
	for _, tc := range cases {
		if got := isIgnoredVirtualInterface(tc.goos, tc.name); got != tc.want {
			t.Errorf("isIgnoredVirtualInterface(%q, %q) = %v, want %v", tc.goos, tc.name, got, tc.want)
		}
	}
}

func TestDialerRejectsMissingInterface(t *testing.T) {
	const missing = "vane-nonexistent-if99"
	if _, err := NewDirectDialer(missing, time.Second); err == nil {
		t.Fatalf("expected NewDirectDialer(%q) to fail", missing)
	}
	bd := &BoundPacketDialer{InterfaceName: missing}
	if _, err := bd.DialPacket(context.Background(), "udp", "1.1.1.1:500"); err == nil {
		t.Fatalf("expected BoundPacketDialer.DialPacket(%q) to fail", missing)
	}
}
