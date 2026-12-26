package netif

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultDirectDialTimeout = 20 * time.Second
	defaultDirectDNSTimeout  = 2500 * time.Millisecond
	defaultRouteCacheTTL     = 15 * time.Second
)

var (
	// fakeIPv4Prefix is the RFC 2544 benchmark range (198.18.0.0/15) universally
	// used by virtual TUN / VIF proxies for fake-IP DNS mapping.
	fakeIPv4Prefix = netip.MustParsePrefix("198.18.0.0/15")

	defaultPublicFallbackDNS = []netip.Addr{
		netip.MustParseAddr("223.5.5.5"),
		netip.MustParseAddr("119.29.29.29"),
		netip.MustParseAddr("1.1.1.1"),
		netip.MustParseAddr("8.8.8.8"),
	}
)

// IsFakeIP reports whether addr falls within the virtual adapter fake-IP range (198.18.0.0/15).
func IsFakeIP(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	return fakeIPv4Prefix.Contains(addr.Unmap())
}

// IsUsableUpstreamDNS reports whether addr can be queried directly on a physical
// interface without hitting loopback stubs or virtual fake-IP DNS hijacks.
func IsUsableUpstreamDNS(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	u := addr.Unmap()
	if u.IsUnspecified() || u.IsLoopback() || u.IsMulticast() || IsFakeIP(u) {
		return false
	}
	if u.IsLinkLocalUnicast() && u.Zone() == "" {
		return false
	}
	return true
}

// DirectRoute holds a physical egress interface and its clean upstream DNS servers.
type DirectRoute struct {
	InterfaceName string
	DNSServers    []netip.Addr
}

func (r DirectRoute) clone() DirectRoute {
	out := DirectRoute{InterfaceName: r.InterfaceName}
	if len(r.DNSServers) > 0 {
		out.DNSServers = append([]netip.Addr(nil), r.DNSServers...)
	}
	return out
}

type cachedDirectRoute struct {
	route     DirectRoute
	expiresAt time.Time
	gen       uint64
}

// DirectDialer dials direct connections while bypassing virtual TUN/VIF adapters,
// fake-IP DNS hijacks (198.18.0.0/15), and self-proxy routing loops.
type DirectDialer struct {
	cacheTTL      time.Duration
	dnsTimeout    time.Duration
	dialTimeout   time.Duration
	dnsServerPort string
	fallbackDNS   []netip.Addr

	probeFn        func(preferredIF string) DirectRoute
	onLinkFn       func(target netip.Addr) string
	localAddrsFn   func() map[netip.Addr]struct{}
	dialBoundFn    func(ctx context.Context, ifaceName, network, addr string, timeout time.Duration) (net.Conn, error)
	lookupSystemFn func(ctx context.Context, host string) ([]netip.Addr, error)

	gen    atomic.Uint64
	mu     sync.RWMutex
	cached map[string]cachedDirectRoute
}

// NewDirectBypassDialer creates a DirectDialer with platform physical route probing and TTL caching.
func NewDirectBypassDialer() *DirectDialer {
	return &DirectDialer{
		cacheTTL:       defaultRouteCacheTTL,
		dnsTimeout:     defaultDirectDNSTimeout,
		dialTimeout:    defaultDirectDialTimeout,
		dnsServerPort:  "53",
		fallbackDNS:    append([]netip.Addr(nil), defaultPublicFallbackDNS...),
		probeFn:        probePlatformDirectRoute,
		onLinkFn:       findOnLinkPhysicalInterface,
		localAddrsFn:   collectLocalUnicastAddrs,
		dialBoundFn:    defaultBoundDial,
		lookupSystemFn: defaultSystemLookup,
		cached:         make(map[string]cachedDirectRoute),
	}
}

func defaultBoundDial(ctx context.Context, ifaceName, network, addr string, timeout time.Duration) (net.Conn, error) {
	d, err := NewDirectDialer(ifaceName, timeout)
	if err != nil {
		return nil, err
	}
	return d.DialContext(ctx, network, addr)
}

func defaultSystemLookup(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// InvalidateCache forces subsequent auto-probed direct dials to re-detect the physical route and DNS.
func (d *DirectDialer) InvalidateCache() {
	d.gen.Add(1)
	d.mu.Lock()
	clear(d.cached)
	d.mu.Unlock()
}

func (d *DirectDialer) invalidateGen(gen uint64) {
	if d.gen.CompareAndSwap(gen, gen+1) {
		d.mu.Lock()
		clear(d.cached)
		d.mu.Unlock()
	}
}

func (d *DirectDialer) getRoute(preferredIF string) (DirectRoute, uint64) {
	key := strings.TrimSpace(preferredIF)
	now := time.Now()
	curGen := d.gen.Load()

	d.mu.RLock()
	if entry, ok := d.cached[key]; ok && entry.gen == curGen && now.Before(entry.expiresAt) {
		cp := entry.route.clone()
		d.mu.RUnlock()
		return cp, entry.gen
	}
	d.mu.RUnlock()

	// Probe outside the lock so no blocking I/O or subprocess runs under mu.
	probed := d.probeFn(key)
	if key != "" {
		probed.InterfaceName = key
	}

	d.mu.Lock()
	if d.gen.Load() == curGen {
		d.cached[key] = cachedDirectRoute{
			route:     probed.clone(),
			expiresAt: time.Now().Add(d.cacheTTL),
			gen:       curGen,
		}
	}
	d.mu.Unlock()
	return probed, curGen
}

// DialContext dials tcp to host:port directly, preventing proxy self-loops and upstream VIF loops.
func (d *DirectDialer) DialContext(ctx context.Context, configuredIF, selfListenAddr, host, port string) (net.Conn, error) {
	cleanHost := strings.TrimSpace(strings.Trim(host, "[]"))
	cleanPort := strings.TrimSpace(port)
	cfgIF := strings.TrimSpace(configuredIF)

	if cleanHost == "" {
		return nil, errors.New("netif: direct dial target host is empty")
	}

	if d.isSelfProxyTarget(cleanHost, cleanPort, selfListenAddr) {
		return nil, fmt.Errorf("netif: refusing direct dial to own proxy listener %s", net.JoinHostPort(cleanHost, cleanPort))
	}

	// Loopback hostnames and literal loopback IPs must use the loopback stack unbound.
	if isLoopbackHostname(cleanHost) {
		return d.dialLoopback(ctx, cleanHost, cleanPort)
	}

	if addr, err := netip.ParseAddr(cleanHost); err == nil {
		u := addr.Unmap()
		if u.IsLoopback() {
			return d.dialLoopback(ctx, u.String(), cleanPort)
		}
		if IsFakeIP(u) {
			return nil, fmt.Errorf("netif: refusing direct dial to fake-IP %s (upstream VIF loop)", u)
		}
		route, gen := d.getRoute(cfgIF)
		targetIF := d.pickInterfaceForAddr(cfgIF, route.InterfaceName, u)
		conn, derr := d.dialBoundFn(ctx, targetIF, "tcp", net.JoinHostPort(u.String(), cleanPort), d.dialTimeout)
		if derr != nil && cfgIF == "" {
			d.invalidateGen(gen)
		}
		return conn, derr
	}

	// Domain target: resolve via clean physical-interface DNS so virtual fake-IP hijacks are bypassed.
	route, gen := d.getRoute(cfgIF)
	ips, err := d.resolveHostClean(ctx, route, cleanHost)
	if err != nil {
		if cfgIF == "" {
			d.invalidateGen(gen)
		}
		return nil, err
	}

	var lastErr error
	for _, ip := range ips {
		u := ip.Unmap()
		if d.isSelfProxyAddrTarget(u, cleanPort, selfListenAddr) {
			lastErr = fmt.Errorf("netif: refusing direct dial to own proxy listener %s", net.JoinHostPort(u.String(), cleanPort))
			continue
		}
		if u.IsLoopback() {
			conn, derr := d.dialLoopback(ctx, u.String(), cleanPort)
			if derr == nil {
				return conn, nil
			}
			lastErr = derr
			continue
		}
		targetIF := d.pickInterfaceForAddr(cfgIF, route.InterfaceName, u)
		conn, derr := d.dialBoundFn(ctx, targetIF, "tcp", net.JoinHostPort(u.String(), cleanPort), d.dialTimeout)
		if derr == nil {
			return conn, nil
		}
		lastErr = derr
	}

	if cfgIF == "" {
		d.invalidateGen(gen)
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("netif: no usable addresses resolved for %q", cleanHost)
	}
	return nil, lastErr
}

func (d *DirectDialer) dialLoopback(ctx context.Context, host, port string) (net.Conn, error) {
	nd := &net.Dialer{
		Timeout:   d.dialTimeout,
		KeepAlive: 30 * time.Second,
	}
	return nd.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
}

func (d *DirectDialer) pickInterfaceForAddr(cfgIF, autoIF string, target netip.Addr) string {
	if cfgIF != "" {
		return cfgIF
	}
	if d.onLinkFn != nil {
		if onLink := d.onLinkFn(target); onLink != "" {
			return onLink
		}
	}
	return autoIF
}

func (d *DirectDialer) resolveHostClean(ctx context.Context, route DirectRoute, host string) ([]netip.Addr, error) {
	var sawFakeIP bool
	var lastErr error

	if route.InterfaceName != "" {
		// 1. Try clean native/DHCP DNS servers discovered on the physical interface.
		if ips, authoritativeMiss, fakeOnly, err := d.queryDNSList(ctx, route.InterfaceName, route.DNSServers, host); len(ips) > 0 {
			return orderResolvedAddrs(ips), nil
		} else {
			if fakeOnly {
				sawFakeIP = true
			}
			if err != nil {
				lastErr = err
			}
			if authoritativeMiss {
				return nil, err
			}
		}

		// 2. Fall back to public DNS servers over the bound physical interface if native DNS was missing or unreachable.
		fallbackList := deduplicateDNS(d.fallbackDNS, route.DNSServers)
		if ips, _, fakeOnly, err := d.queryDNSList(ctx, route.InterfaceName, fallbackList, host); len(ips) > 0 {
			return orderResolvedAddrs(ips), nil
		} else {
			if fakeOnly {
				sawFakeIP = true
			}
			if err != nil && lastErr == nil {
				lastErr = err
			}
		}
	}

	// 3. Final fallback to OS resolver (e.g. /etc/hosts or unbound environment), strictly filtering out fake-IPs.
	if d.lookupSystemFn != nil {
		sysIPs, err := d.lookupSystemFn(ctx, host)
		if err == nil {
			clean, hadFake := filterOutFakeIPs(sysIPs)
			if hadFake {
				sawFakeIP = true
			}
			if len(clean) > 0 {
				return orderResolvedAddrs(clean), nil
			}
		} else if lastErr == nil {
			lastErr = err
		}
	}

	if sawFakeIP {
		return nil, fmt.Errorf("netif: DNS for %q resolved only to fake-IP (upstream VIF loop)", host)
	}
	if lastErr != nil {
		return nil, fmt.Errorf("netif: direct DNS resolve %q: %w", host, lastErr)
	}
	return nil, fmt.Errorf("netif: direct DNS resolve %q: no usable addresses", host)
}

func (d *DirectDialer) queryDNSList(ctx context.Context, ifaceName string, servers []netip.Addr, host string) (ips []netip.Addr, authoritativeMiss bool, sawFakeOnly bool, lastErr error) {
	port := d.dnsServerPort
	if port == "" {
		port = "53"
	}
	for _, srv := range servers {
		if ctx.Err() != nil {
			return nil, false, sawFakeOnly, ctx.Err()
		}
		serverAddr := net.JoinHostPort(srv.String(), port)
		resolver := &net.Resolver{
			PreferGo: true,
			Dial: func(qctx context.Context, network, _ string) (net.Conn, error) {
				return d.dialBoundFn(qctx, ifaceName, network, serverAddr, d.dnsTimeout)
			},
		}
		qctx, cancel := context.WithTimeout(ctx, d.dnsTimeout)
		res, err := resolver.LookupNetIP(qctx, "ip", host)
		cancel()
		if err != nil {
			lastErr = err
			var dnsErr *net.DNSError
			if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
				return nil, true, sawFakeOnly, err
			}
			continue
		}
		clean, hadFake := filterOutFakeIPs(res)
		if len(clean) > 0 {
			return clean, false, sawFakeOnly, nil
		}
		if hadFake {
			sawFakeOnly = true
		}
	}
	return nil, false, sawFakeOnly, lastErr
}

func filterOutFakeIPs(in []netip.Addr) (clean []netip.Addr, hadFake bool) {
	for _, a := range in {
		if !a.IsValid() {
			continue
		}
		u := a.Unmap()
		if IsFakeIP(u) {
			hadFake = true
			continue
		}
		clean = append(clean, u)
	}
	return clean, hadFake
}

func orderResolvedAddrs(in []netip.Addr) []netip.Addr {
	out := make([]netip.Addr, 0, len(in))
	seen := make(map[netip.Addr]struct{}, len(in))
	for _, a := range in {
		u := a.Unmap()
		if u.Is4() {
			if _, ok := seen[u]; !ok {
				seen[u] = struct{}{}
				out = append(out, u)
			}
		}
	}
	for _, a := range in {
		u := a.Unmap()
		if !u.Is4() {
			if _, ok := seen[u]; !ok {
				seen[u] = struct{}{}
				out = append(out, u)
			}
		}
	}
	return out
}

func deduplicateDNS(candidates, exclude []netip.Addr) []netip.Addr {
	skip := make(map[netip.Addr]struct{}, len(exclude))
	for _, e := range exclude {
		skip[e.Unmap()] = struct{}{}
	}
	var out []netip.Addr
	for _, c := range candidates {
		u := c.Unmap()
		if _, ok := skip[u]; ok {
			continue
		}
		skip[u] = struct{}{}
		out = append(out, c)
	}
	return out
}

func isLoopbackHostname(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	return h == "localhost" || strings.HasSuffix(h, ".localhost")
}

func (d *DirectDialer) isSelfProxyTarget(host, port, selfListenAddr string) bool {
	if selfListenAddr == "" || port == "" {
		return false
	}
	_, selfPort, err := net.SplitHostPort(selfListenAddr)
	if err != nil || selfPort == "" || selfPort != port {
		return false
	}
	if isLoopbackHostname(host) {
		return true
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	return d.isSelfProxyAddrTarget(addr.Unmap(), port, selfListenAddr)
}

func (d *DirectDialer) isSelfProxyAddrTarget(addr netip.Addr, port, selfListenAddr string) bool {
	if selfListenAddr == "" || port == "" || !addr.IsValid() {
		return false
	}
	selfHost, selfPort, err := net.SplitHostPort(selfListenAddr)
	if err != nil || selfPort == "" || selfPort != port {
		return false
	}
	u := addr.Unmap()
	if u.IsLoopback() || u.IsUnspecified() {
		return true
	}
	if selfAddr, perr := netip.ParseAddr(strings.Trim(selfHost, "[]")); perr == nil {
		su := selfAddr.Unmap()
		if su == u {
			return true
		}
		// If listener is bound only to loopback (e.g. 127.0.0.1:10808), dialing a LAN/public IP cannot hit it.
		if su.IsLoopback() {
			return false
		}
	}
	if d.localAddrsFn != nil {
		if locals := d.localAddrsFn(); len(locals) > 0 {
			_, isLocal := locals[u]
			return isLocal
		}
	}
	return false
}

// --- Interface inspection & cross-platform config parsers ---

func interfaceUsableSummary(addrs []net.Addr) (hasV4, hasV6, hasFakeIP bool) {
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok || ipNet.IP == nil {
			continue
		}
		addr, ok := netip.AddrFromSlice(ipNet.IP)
		if !ok {
			continue
		}
		u := addr.Unmap()
		if u.IsLoopback() || u.IsLinkLocalUnicast() || u.IsUnspecified() {
			continue
		}
		if IsFakeIP(u) {
			hasFakeIP = true
			continue
		}
		if u.Is4() {
			hasV4 = true
		} else {
			hasV6 = true
		}
	}
	return hasV4, hasV6, hasFakeIP
}

func isUsablePhysicalInterface(goos string, iface net.Interface) (hasV4, hasV6 bool, ok bool) {
	if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
		return false, false, false
	}
	if isIgnoredVirtualInterface(goos, iface.Name) {
		return false, false, false
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return false, false, false
	}
	v4, v6, hasFake := interfaceUsableSummary(addrs)
	if hasFake || (!v4 && !v6) {
		return false, false, false
	}
	return v4, v6, true
}

func pickFallbackPhysicalInterface(goos string) string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	var v6Fallback string
	for _, iface := range ifaces {
		v4, v6, ok := isUsablePhysicalInterface(goos, iface)
		if !ok {
			continue
		}
		if v4 {
			return iface.Name
		}
		if v6 && v6Fallback == "" {
			v6Fallback = iface.Name
		}
	}
	return v6Fallback
}

func findOnLinkPhysicalInterface(target netip.Addr) string {
	u := target.Unmap()
	if !u.IsValid() || u.IsLoopback() || IsFakeIP(u) {
		return ""
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, iface := range ifaces {
		if _, _, ok := isUsablePhysicalInterface(runtime.GOOS, iface); !ok {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok || ipNet.IP == nil {
				continue
			}
			if ipNet.Contains(net.IP(u.AsSlice())) {
				return iface.Name
			}
		}
	}
	return ""
}

func collectLocalUnicastAddrs() map[netip.Addr]struct{} {
	out := make(map[netip.Addr]struct{})
	ifaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok || ipNet.IP == nil {
				continue
			}
			if addr, ok := netip.AddrFromSlice(ipNet.IP); ok {
				out[addr.Unmap()] = struct{}{}
			}
		}
	}
	return out
}

// parseScutilNWI extracts ordered active interface names from `scutil --nwi`.
func parseScutilNWI(raw string) []string {
	var out []string
	seen := make(map[string]struct{})
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" {
			return
		}
		if _, ok := seen[name]; !ok {
			seen[name] = struct{}{}
			out = append(out, name)
		}
	}

	var blockOrder []string
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "Network interfaces:") {
			rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "Network interfaces:"))
			for _, f := range strings.Fields(rest) {
				add(f)
			}
			continue
		}
		if idx := strings.Index(trimmed, " : flags"); idx > 0 {
			cand := strings.TrimSpace(trimmed[:idx])
			if cand != "" && !strings.EqualFold(cand, "REACH") && !strings.ContainsAny(cand, " \t") {
				blockOrder = append(blockOrder, cand)
			}
		}
	}
	for _, name := range blockOrder {
		add(name)
	}
	return out
}

// parseScutilScopedDNS extracts clean upstream DNS servers for targetIF (and any other
// non-virtual resolvers as secondary candidates) from `scutil --dns`.
func parseScutilScopedDNS(raw, targetIF string) []netip.Addr {
	type resolverBlock struct {
		scoped      bool
		ifName      string
		hasDomain   bool
		isMDNS      bool
		nameservers []string
	}

	var blocks []resolverBlock
	var cur *resolverBlock
	inScopedSection := false

	flush := func() {
		if cur != nil {
			blocks = append(blocks, *cur)
			cur = nil
		}
	}

	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "DNS configuration (for scoped queries)") {
			flush()
			inScopedSection = true
			continue
		}
		if strings.HasPrefix(trimmed, "DNS configuration") {
			flush()
			inScopedSection = false
			continue
		}
		if strings.HasPrefix(trimmed, "resolver #") {
			flush()
			cur = &resolverBlock{scoped: inScopedSection}
			continue
		}
		if cur == nil {
			continue
		}
		key, val, ok := strings.Cut(trimmed, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		switch {
		case strings.HasPrefix(key, "nameserver["):
			cur.nameservers = append(cur.nameservers, val)
		case key == "if_index":
			if l := strings.IndexByte(val, '('); l >= 0 {
				if r := strings.IndexByte(val[l+1:], ')'); r >= 0 {
					cur.ifName = strings.TrimSpace(val[l+1 : l+1+r])
				}
			}
		case key == "domain":
			if val != "" {
				cur.hasDomain = true
			}
		case key == "options":
			if strings.Contains(strings.ToLower(val), "mdns") {
				cur.isMDNS = true
			}
		}
	}
	flush()

	var primary, secondary []netip.Addr
	seenPrimary := make(map[netip.Addr]struct{})
	seenSecondary := make(map[netip.Addr]struct{})

	parseNS := func(ns, ifName string) (netip.Addr, bool) {
		addr, err := netip.ParseAddr(ns)
		if err != nil {
			return netip.Addr{}, false
		}
		u := addr.Unmap()
		if u.IsLinkLocalUnicast() && u.Zone() == "" && ifName != "" {
			u = u.WithZone(ifName)
		}
		if !IsUsableUpstreamDNS(u) {
			return netip.Addr{}, false
		}
		return u, true
	}

	for _, b := range blocks {
		if b.hasDomain || b.isMDNS {
			continue
		}
		if b.scoped && targetIF != "" && b.ifName == targetIF {
			for _, ns := range b.nameservers {
				if addr, ok := parseNS(ns, b.ifName); ok {
					if _, exists := seenPrimary[addr]; !exists {
						seenPrimary[addr] = struct{}{}
						primary = append(primary, addr)
					}
				}
			}
			continue
		}
		if b.ifName != "" && isIgnoredVirtualInterface("darwin", b.ifName) {
			continue
		}
		for _, ns := range b.nameservers {
			if addr, ok := parseNS(ns, b.ifName); ok {
				if _, exists := seenSecondary[addr]; !exists {
					seenSecondary[addr] = struct{}{}
					secondary = append(secondary, addr)
				}
			}
		}
	}

	out := append([]netip.Addr(nil), primary...)
	for _, s := range secondary {
		if _, exists := seenPrimary[s]; !exists {
			out = append(out, s)
		}
	}
	return out
}

// parseLinuxProcNetRoute parses /proc/net/route and returns non-virtual default-route
// interface names ordered by gateway presence and lowest metric.
func parseLinuxProcNetRoute(raw string) []string {
	type routeCand struct {
		iface      string
		hasGateway bool
		metric     int
		order      int
	}
	var cands []routeCand
	for idx, line := range strings.Split(raw, "\n") {
		if idx == 0 {
			continue // header
		}
		fields := strings.Fields(line)
		if len(fields) < 8 {
			continue
		}
		iface := fields[0]
		dest := fields[1]
		gw := fields[2]
		flags, err := strconv.ParseUint(fields[3], 16, 32)
		if err != nil || flags&0x1 == 0 { // RTF_UP
			continue
		}
		if dest != "00000000" {
			continue
		}
		if isIgnoredVirtualInterface("linux", iface) {
			continue
		}
		metric, _ := strconv.Atoi(fields[6])
		hasGW := flags&0x2 != 0 && gw != "00000000"
		cands = append(cands, routeCand{
			iface:      iface,
			hasGateway: hasGW,
			metric:     metric,
			order:      idx,
		})
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].hasGateway != cands[j].hasGateway {
			return cands[i].hasGateway
		}
		if cands[i].metric != cands[j].metric {
			return cands[i].metric < cands[j].metric
		}
		return cands[i].order < cands[j].order
	})
	var out []string
	seen := make(map[string]struct{}, len(cands))
	for _, c := range cands {
		if _, ok := seen[c.iface]; !ok {
			seen[c.iface] = struct{}{}
			out = append(out, c.iface)
		}
	}
	return out
}

// parseResolvConf extracts clean upstream nameservers from resolv.conf content.
func parseResolvConf(raw string) []netip.Addr {
	var out []netip.Addr
	seen := make(map[netip.Addr]struct{})
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if idx := strings.IndexAny(line, "#;"); idx >= 0 {
			line = strings.TrimSpace(line[:idx])
		}
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 || !strings.EqualFold(fields[0], "nameserver") {
			continue
		}
		addr, err := netip.ParseAddr(fields[1])
		if err != nil {
			continue
		}
		u := addr.Unmap()
		if !IsUsableUpstreamDNS(u) {
			continue
		}
		if _, ok := seen[u]; !ok {
			seen[u] = struct{}{}
			out = append(out, u)
		}
	}
	return out
}

// isVirtualWindowsAdapter identifies loopback, tunnel, and virtual TUN/VPN adapters on Windows.
func isVirtualWindowsAdapter(ifType uint32, name, description string) bool {
	// IF_TYPE_SOFTWARE_LOOPBACK = 24, IF_TYPE_TUNNEL = 131
	if ifType == 24 || ifType == 131 {
		return true
	}
	if isIgnoredVirtualInterface("windows", name) {
		return true
	}
	combined := strings.ToLower(name + " " + description)
	for _, kw := range []string{
		"wintun", "wireguard", "tap-windows", "tap adapter",
		"virtual", "vethernet", "hyper-v", "loopback",
		"vmware", "virtualbox", "tailscale", "zerotier",
	} {
		if strings.Contains(combined, kw) {
			return true
		}
	}
	for _, tok := range strings.FieldsFunc(combined, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	}) {
		if tok == "tun" || tok == "tap" || tok == "vif" {
			return true
		}
	}
	return false
}
