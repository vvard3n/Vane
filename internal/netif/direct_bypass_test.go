package netif

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestIsFakeIPAndUsableDNS(t *testing.T) {
	fakeCases := []struct {
		ip   string
		want bool
	}{
		{"198.18.0.1", true},
		{"198.18.0.2", true},
		{"198.19.255.255", true},
		{"::ffff:198.18.1.2", true},
		{"198.17.255.255", false},
		{"198.20.0.0", false},
		{"100.64.0.1", false},
		{"192.168.50.253", false},
		{"2001:db8::1", false},
	}
	for _, tc := range fakeCases {
		addr := netip.MustParseAddr(tc.ip)
		if got := IsFakeIP(addr); got != tc.want {
			t.Errorf("IsFakeIP(%q) = %v, want %v", tc.ip, got, tc.want)
		}
	}

	dnsCases := []struct {
		ip   string
		want bool
	}{
		{"192.168.50.253", true},
		{"223.5.5.5", true},
		{"2400:3200::1", true},
		{"fe80::1%en0", true},
		{"fe80::1", false},
		{"127.0.0.1", false},
		{"127.0.0.53", false},
		{"::1", false},
		{"0.0.0.0", false},
		{"198.18.0.2", false},
		{"198.19.1.1", false},
		{"224.0.0.1", false},
	}
	for _, tc := range dnsCases {
		addr := netip.MustParseAddr(tc.ip)
		if got := IsUsableUpstreamDNS(addr); got != tc.want {
			t.Errorf("IsUsableUpstreamDNS(%q) = %v, want %v", tc.ip, got, tc.want)
		}
	}
}

func TestParseScutilNWIAndScopedDNS(t *testing.T) {
	nwiSample := `Network information

IPv4 network interface information
  utun12 : flags      : 0x7 (IPv4,IPv6,DNS)
           address    : 198.18.0.1
           VPN server : 254.1.1.1
           reach      : 0x00000003 (Reachable,Transient Connection)
     en0 : flags      : 0x7 (IPv4,IPv6,DNS)
           address    : 192.168.50.10
           reach      : 0x00000002 (Reachable)

   REACH : flags 0x00000003 (Reachable,Transient Connection)

Network interfaces: utun12 en0
`
	ifOrder := parseScutilNWI(nwiSample)
	if len(ifOrder) != 2 || ifOrder[0] != "utun12" || ifOrder[1] != "en0" {
		t.Fatalf("unexpected parseScutilNWI result: %v", ifOrder)
	}

	dnsSample := `DNS configuration

resolver #1
  nameserver[0] : 198.18.0.2
  if_index : 42 (utun12)
  flags    : Request A records, Request AAAA records
  reach    : 0x00000002 (Reachable)

resolver #2
  domain   : local
  options  : mdns
  timeout  : 5

resolver #3
  domain   : corp.internal
  nameserver[0] : 10.99.0.53

DNS configuration (for scoped queries)

resolver #1
  nameserver[0] : 192.168.50.253
  nameserver[1] : fe80::1
  if_index : 6 (en0)` + "\r\n" + `
  flags    : Scoped, Request A records, Request AAAA records

resolver #2
  nameserver[0] : 198.18.0.2
  if_index : 42 (utun12)
  flags    : Scoped, Request A records, Request AAAA records

resolver #3
  nameserver[0] : 10.0.1.1
  if_index : 11 (en7)
  flags    : Scoped, Request A records, Request AAAA records
`
	got := parseScutilScopedDNS(dnsSample, "en0")
	if len(got) != 3 {
		t.Fatalf("expected 3 clean DNS servers, got %v", got)
	}
	if got[0] != netip.MustParseAddr("192.168.50.253") {
		t.Fatalf("expected primary en0 DNS 192.168.50.253 first, got %v", got)
	}
	if got[1] != netip.MustParseAddr("fe80::1%en0") {
		t.Fatalf("expected zoned link-local DNS fe80::1%%en0 second, got %v", got)
	}
	if got[2] != netip.MustParseAddr("10.0.1.1") {
		t.Fatalf("expected secondary physical DNS 10.0.1.1 third, got %v", got)
	}
}

func TestParseLinuxRouteAndResolvConf(t *testing.T) {
	procRoute := strings.Join([]string{
		"Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\tMTU\tWindow\tIRTT",
		"tun0\t00000000\t010012C6\t0003\t0\t0\t10\t00000000\t0\t0\t0",
		"wlan0\t00000000\t0132A8C0\t0003\t0\t0\t600\t00000000\t0\t0\t0",
		"eth0\t00000000\t0101A8C0\t0003\t0\t0\t100\t00000000\t0\t0\t0",
		"eth0\t0001A8C0\t00000000\t0001\t0\t0\t100\t00FFFFFF\t0\t0\t0",
	}, "\n")

	ifaces := parseLinuxProcNetRoute(procRoute)
	if len(ifaces) != 2 || ifaces[0] != "eth0" || ifaces[1] != "wlan0" {
		t.Fatalf("expected [eth0 wlan0] ordered by metric excluding tun0, got %v", ifaces)
	}

	resolv := `
# systemd-resolved & virtual fake-IP mixed sample
nameserver 127.0.0.53
nameserver 198.18.0.2 ; virtual DNS
nameserver 192.168.1.1 # router
nameserver 223.5.5.5
nameserver 192.168.1.1
`
	dns := parseResolvConf(resolv)
	if len(dns) != 2 || dns[0] != netip.MustParseAddr("192.168.1.1") || dns[1] != netip.MustParseAddr("223.5.5.5") {
		t.Fatalf("unexpected parseResolvConf result: %v", dns)
	}
}

func TestIsVirtualWindowsAdapter(t *testing.T) {
	cases := []struct {
		ifType uint32
		name   string
		desc   string
		want   bool
	}{
		{24, "Loopback", "Software Loopback Interface 1", true},
		{131, "VPN", "WAN Miniport (IKEv2)", true},
		{53, "Meta", "Wintun Userspace Tunnel", true},
		{53, "wg0", "WireGuard Tunnel", true},
		{6, "vEthernet (WSL)", "Hyper-V Virtual Ethernet Adapter", true},
		{6, "TUN", "Userspace TUN Adapter", true},
		{71, "Wi-Fi", "Intel(R) Wi-Fi 6 AX200 160MHz", false},
		{6, "Ethernet", "Realtek PCIe GbE Family Controller", false},
	}
	for _, tc := range cases {
		if got := isVirtualWindowsAdapter(tc.ifType, tc.name, tc.desc); got != tc.want {
			t.Errorf("isVirtualWindowsAdapter(%d, %q, %q) = %v, want %v", tc.ifType, tc.name, tc.desc, got, tc.want)
		}
	}
}

// startMockDNSServer launches a local UDP DNS server mapping domain -> IPv4 (or NXDOMAIN if not present).
func startMockDNSServer(t *testing.T, records map[string]netip.Addr, queryCount *atomic.Int32) (netip.Addr, string) {
	t.Helper()
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("ListenPacket: %v", err)
	}
	t.Cleanup(func() { _ = pc.Close() })

	go func() {
		buf := make([]byte, 512)
		for {
			n, clientAddr, rerr := pc.ReadFrom(buf)
			if rerr != nil {
				return
			}
			if queryCount != nil {
				queryCount.Add(1)
			}
			resp, ok := buildMockDNSResponse(buf[:n], records)
			if ok {
				_, _ = pc.WriteTo(resp, clientAddr)
			}
		}
	}()

	host, port, err := net.SplitHostPort(pc.LocalAddr().String())
	if err != nil {
		t.Fatalf("SplitHostPort: %v", err)
	}
	return netip.MustParseAddr(host), port
}

func buildMockDNSResponse(req []byte, records map[string]netip.Addr) ([]byte, bool) {
	if len(req) < 17 {
		return nil, false
	}
	var labels []string
	pos := 12
	for {
		if pos >= len(req) {
			return nil, false
		}
		l := int(req[pos])
		pos++
		if l == 0 {
			break
		}
		if pos+l > len(req) {
			return nil, false
		}
		labels = append(labels, strings.ToLower(string(req[pos:pos+l])))
		pos += l
	}
	if pos+4 > len(req) {
		return nil, false
	}
	qtype := binary.BigEndian.Uint16(req[pos : pos+2])
	question := req[12 : pos+4]
	qname := strings.Join(labels, ".")

	ip, found := records[qname]
	resp := make([]byte, 12, 12+len(question)+16)
	copy(resp[0:2], req[0:2])
	resp[2] = 0x81 // QR=1, RD=1
	if !found {
		resp[3] = 0x83 // RA=1, NXDOMAIN
		binary.BigEndian.PutUint16(resp[4:6], 1)
		resp = append(resp, question...)
		return resp, true
	}

	resp[3] = 0x80 // RA=1, NOERROR
	binary.BigEndian.PutUint16(resp[4:6], 1)
	if qtype == 1 && ip.Is4() { // TypeA
		binary.BigEndian.PutUint16(resp[6:8], 1)
		resp = append(resp, question...)
		ans := make([]byte, 16)
		ans[0], ans[1] = 0xc0, 0x0c // pointer to QNAME at offset 12
		binary.BigEndian.PutUint16(ans[2:4], 1)
		binary.BigEndian.PutUint16(ans[4:6], 1)
		binary.BigEndian.PutUint32(ans[6:10], 60)
		binary.BigEndian.PutUint16(ans[10:12], 4)
		ip4 := ip.As4()
		copy(ans[12:16], ip4[:])
		resp = append(resp, ans...)
		return resp, true
	}

	// NODATA for AAAA when record exists as IPv4.
	resp = append(resp, question...)
	return resp, true
}

func TestDirectDialerSelfLoopAndFakeIPGuards(t *testing.T) {
	// Local target TCP server (distinct from selfListenAddr).
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			c, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			_, _ = io.WriteString(c, "ok")
			_ = c.Close()
		}
	}()
	_, okPort, _ := net.SplitHostPort(ln.Addr().String())

	dd := NewDirectBypassDialer()
	dd.localAddrsFn = func() map[netip.Addr]struct{} {
		return map[netip.Addr]struct{}{
			netip.MustParseAddr("127.0.0.1"):     {},
			netip.MustParseAddr("192.168.50.10"): {},
		}
	}

	ctx := context.Background()

	// 1. Self-proxy loop guard blocks loopback, localhost, and wildcards matching own listener.
	for _, targetHost := range []string{"127.0.0.1", "localhost", "::1"} {
		if _, err := dd.DialContext(ctx, "", "127.0.0.1:10808", targetHost, "10808"); err == nil {
			t.Fatalf("expected self-loop guard to block %s:10808", targetHost)
		}
	}
	// When listener binds 0.0.0.0:10808, own LAN IP:10808 is also blocked.
	if _, err := dd.DialContext(ctx, "", "0.0.0.0:10808", "192.168.50.10", "10808"); err == nil {
		t.Fatalf("expected self-loop guard to block own LAN IP on wildcard listener")
	}

	// 2. Non-self loopback port dials cleanly without binding to physical NIC.
	conn, err := dd.DialContext(ctx, "", "127.0.0.1:10808", "127.0.0.1", okPort)
	if err != nil {
		t.Fatalf("expected non-self loopback dial to succeed, got: %v", err)
	}
	raw, _ := io.ReadAll(conn)
	_ = conn.Close()
	if string(raw) != "ok" {
		t.Fatalf("unexpected payload %q", string(raw))
	}

	// 3. Literal fake-IP (198.18.0.0/15) is refused immediately without dialing.
	var dialCalls atomic.Int32
	dd.dialBoundFn = func(ctx context.Context, ifaceName, network, addr string, timeout time.Duration) (net.Conn, error) {
		dialCalls.Add(1)
		return nil, net.ErrClosed
	}
	if _, err := dd.DialContext(ctx, "", "127.0.0.1:10808", "198.18.0.25", "443"); err == nil || !strings.Contains(err.Error(), "fake-IP") {
		t.Fatalf("expected fake-IP error, got %v", err)
	}
	if dialCalls.Load() != 0 {
		t.Fatalf("expected 0 bound dial calls for literal fake-IP, got %d", dialCalls.Load())
	}
}

func TestDirectDialerCleanDNSResolutionAndCache(t *testing.T) {
	// Target TCP server representing the real remote endpoint.
	tcpLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen tcp: %v", err)
	}
	defer tcpLn.Close()
	go func() {
		for {
			c, aerr := tcpLn.Accept()
			if aerr != nil {
				return
			}
			_, _ = io.WriteString(c, "real-upstream")
			_ = c.Close()
		}
	}()
	realTargetAddr := tcpLn.Addr().String()

	// Two local UDP DNS servers on different IPs? Both bind 127.0.0.1:port; we route by fake DNS IP in dialBoundFn!
	var poisonedQueries, cleanQueries atomic.Int32
	_, poisonedPort := startMockDNSServer(t, map[string]netip.Addr{
		"dfs.teamshub.com":  netip.MustParseAddr("198.18.0.99"), // polluted fake-IP
		"lan.teamshub.com":  netip.MustParseAddr("198.18.0.98"), // polluted fake-IP
		"loop.teamshub.com": netip.MustParseAddr("198.18.0.97"), // polluted fake-IP
	}, &poisonedQueries)
	_, cleanPort := startMockDNSServer(t, map[string]netip.Addr{
		"dfs.teamshub.com":  netip.MustParseAddr("203.0.113.55"), // clean public IP
		"loop.teamshub.com": netip.MustParseAddr("127.0.0.1"),    // resolves to loopback
		"lan.teamshub.com":  netip.MustParseAddr("10.10.1.20"),   // resolves to on-link LAN subnet
	}, &cleanQueries)

	var probeCalls atomic.Int32
	var lastBoundTCPInterface string
	var lastBoundTCPAddr string

	dd := NewDirectBypassDialer()
	dd.dnsServerPort = "53"
	dd.fallbackDNS = []netip.Addr{netip.MustParseAddr("192.0.2.53")} // mapped to clean mock DNS
	dd.lookupSystemFn = func(ctx context.Context, host string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("198.18.0.77")}, nil
	}
	dd.probeFn = func(preferredIF string) DirectRoute {
		probeCalls.Add(1)
		return DirectRoute{
			InterfaceName: "en0",
			DNSServers:    []netip.Addr{netip.MustParseAddr("192.0.2.1")}, // mapped to poisoned mock DNS
		}
	}
	dd.onLinkFn = func(target netip.Addr) string {
		if netip.MustParsePrefix("10.10.1.0/24").Contains(target) {
			return "en7"
		}
		return ""
	}
	dd.dialBoundFn = func(ctx context.Context, ifaceName, network, addr string, timeout time.Duration) (net.Conn, error) {
		if strings.HasPrefix(network, "udp") {
			host, _, _ := net.SplitHostPort(addr)
			if host == "192.0.2.1" {
				return (&net.Dialer{Timeout: timeout}).DialContext(ctx, "udp4", "127.0.0.1:"+poisonedPort)
			}
			if host == "192.0.2.53" {
				return (&net.Dialer{Timeout: timeout}).DialContext(ctx, "udp4", "127.0.0.1:"+cleanPort)
			}
		}
		lastBoundTCPInterface = ifaceName
		lastBoundTCPAddr = addr
		return (&net.Dialer{Timeout: timeout}).DialContext(ctx, "tcp4", realTargetAddr)
	}

	ctx := context.Background()

	// 1. Primary DNS returns fake-IP 198.18.0.99 -> rejected; fallback DNS returns 203.0.113.55 -> dialed on en0!
	c1, err := dd.DialContext(ctx, "", "127.0.0.1:10808", "dfs.teamshub.com", "80")
	if err != nil {
		t.Fatalf("DialContext clean bypass failed: %v", err)
	}
	data, _ := io.ReadAll(c1)
	_ = c1.Close()
	if string(data) != "real-upstream" {
		t.Fatalf("unexpected upstream payload: %q", string(data))
	}
	if lastBoundTCPInterface != "en0" || lastBoundTCPAddr != "203.0.113.55:80" {
		t.Fatalf("expected bound dial on en0 to 203.0.113.55:80, got if=%q addr=%q", lastBoundTCPInterface, lastBoundTCPAddr)
	}
	if probeCalls.Load() != 1 {
		t.Fatalf("expected 1 probe call, got %d", probeCalls.Load())
	}

	// 2. Second dial reuses TTL route cache without re-probing; on-link subnet switches NIC to en7.
	c2, err := dd.DialContext(ctx, "", "127.0.0.1:10808", "lan.teamshub.com", "443")
	if err != nil {
		t.Fatalf("DialContext on-link LAN failed: %v", err)
	}
	_ = c2.Close()
	if probeCalls.Load() != 1 {
		t.Fatalf("expected cached route (probeCalls=1), got %d", probeCalls.Load())
	}
	if lastBoundTCPInterface != "en7" || lastBoundTCPAddr != "10.10.1.20:443" {
		t.Fatalf("expected on-link switch to en7 10.10.1.20:443, got if=%q addr=%q", lastBoundTCPInterface, lastBoundTCPAddr)
	}

	// 3. Domain resolving to 127.0.0.1 on own proxy port is still blocked by post-DNS self-loop guard.
	if _, err := dd.DialContext(ctx, "", "127.0.0.1:10808", "loop.teamshub.com", "10808"); err == nil || !strings.Contains(err.Error(), "own proxy listener") {
		t.Fatalf("expected post-DNS self-loop error, got %v", err)
	}

	// 4. Authoritative NXDOMAIN from native clean DNS stops immediately without querying fallbackDNS.
	dd.InvalidateCache()
	dd.probeFn = func(preferredIF string) DirectRoute {
		probeCalls.Add(1)
		return DirectRoute{
			InterfaceName: "en0",
			DNSServers:    []netip.Addr{netip.MustParseAddr("192.0.2.53")}, // clean DNS returning NXDOMAIN for nonexistent
		}
	}
	dd.fallbackDNS = []netip.Addr{netip.MustParseAddr("192.0.2.1")}
	poisonedBefore := poisonedQueries.Load()
	if _, err := dd.DialContext(ctx, "", "127.0.0.1:10808", "nonexistent.teamshub.com", "443"); err == nil {
		t.Fatalf("expected NXDOMAIN error for nonexistent host")
	}
	if poisonedQueries.Load() != poisonedBefore {
		t.Fatalf("expected fallback DNS not queried on authoritative NXDOMAIN")
	}

	// 5. If every DNS source (including system fallback) only returns fake-IPs, DialContext fails closed without dialing TCP.
	dd.InvalidateCache()
	dd.probeFn = func(preferredIF string) DirectRoute {
		return DirectRoute{
			InterfaceName: "en0",
			DNSServers:    []netip.Addr{netip.MustParseAddr("192.0.2.1")}, // fake-IP only
		}
	}
	dd.fallbackDNS = nil
	lastBoundTCPAddr = ""
	if _, err := dd.DialContext(ctx, "", "127.0.0.1:10808", "dfs.teamshub.com", "80"); err == nil || !strings.Contains(err.Error(), "fake-IP") {
		t.Fatalf("expected fail-closed fake-IP error when all resolvers are poisoned, got %v", err)
	}
	if lastBoundTCPAddr != "" {
		t.Fatalf("expected no TCP dial when only fake-IPs resolved, got %q", lastBoundTCPAddr)
	}
}
