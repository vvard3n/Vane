//go:build windows

package netif

import (
	"errors"
	"net/netip"
	"sort"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func probePlatformDirectRoute(preferredIF string) DirectRoute {
	targetIF := strings.TrimSpace(preferredIF)

	adapters, err := queryWindowsAdapters()
	if err != nil {
		if targetIF == "" {
			targetIF = pickFallbackPhysicalInterface("windows")
		}
		return DirectRoute{InterfaceName: targetIF}
	}

	if targetIF != "" {
		var primary, secondary []netip.Addr
		for _, a := range adapters {
			if strings.EqualFold(a.name, targetIF) {
				primary = append(primary, a.dns...)
			} else if !a.isVirtual && !a.hasFakeIP {
				secondary = append(secondary, a.dns...)
			}
		}
		return DirectRoute{
			InterfaceName: targetIF,
			DNSServers:    append(primary, deduplicateDNS(secondary, primary)...),
		}
	}

	var physical []winAdapterSummary
	var allCleanDNS []netip.Addr
	for _, a := range adapters {
		if !a.up || a.isVirtual || a.hasFakeIP || (!a.hasV4 && !a.hasV6) {
			continue
		}
		physical = append(physical, a)
		allCleanDNS = append(allCleanDNS, a.dns...)
	}

	if len(physical) == 0 {
		return DirectRoute{InterfaceName: pickFallbackPhysicalInterface("windows")}
	}

	sort.Slice(physical, func(i, j int) bool {
		if physical[i].hasGateway != physical[j].hasGateway {
			return physical[i].hasGateway
		}
		if physical[i].hasV4 != physical[j].hasV4 {
			return physical[i].hasV4
		}
		if physical[i].ipv4Metric != physical[j].ipv4Metric {
			return physical[i].ipv4Metric < physical[j].ipv4Metric
		}
		return physical[i].order < physical[j].order
	})

	chosen := physical[0]
	dns := append([]netip.Addr(nil), chosen.dns...)
	dns = append(dns, deduplicateDNS(allCleanDNS, dns)...)
	return DirectRoute{
		InterfaceName: chosen.name,
		DNSServers:    dns,
	}
}

type winAdapterSummary struct {
	name       string
	up         bool
	isVirtual  bool
	hasV4      bool
	hasV6      bool
	hasFakeIP  bool
	hasGateway bool
	ipv4Metric uint32
	dns        []netip.Addr
	order      int
}

func queryWindowsAdapters() ([]winAdapterSummary, error) {
	const flags = windows.GAA_FLAG_INCLUDE_GATEWAYS
	size := uint32(32 * 1024)
	var buf []byte
	for attempt := 0; attempt < 4; attempt++ {
		buf = make([]byte, size)
		aa := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(syscall.AF_UNSPEC, flags, 0, aa, &size)
		if err == nil {
			return collectWindowsAdapterSummaries(aa), nil
		}
		if errors.Is(err, windows.ERROR_BUFFER_OVERFLOW) {
			continue
		}
		return nil, err
	}
	return nil, windows.ERROR_BUFFER_OVERFLOW
}

func collectWindowsAdapterSummaries(first *windows.IpAdapterAddresses) []winAdapterSummary {
	var out []winAdapterSummary
	for idx, aa := 0, first; aa != nil; idx, aa = idx+1, aa.Next {
		name := windows.UTF16PtrToString(aa.FriendlyName)
		desc := windows.UTF16PtrToString(aa.Description)
		s := winAdapterSummary{
			name:       name,
			up:         aa.OperStatus == windows.IfOperStatusUp,
			isVirtual:  isVirtualWindowsAdapter(aa.IfType, name, desc),
			hasGateway: aa.FirstGatewayAddress != nil,
			ipv4Metric: aa.Ipv4Metric,
			order:      idx,
		}

		for ua := aa.FirstUnicastAddress; ua != nil; ua = ua.Next {
			ip := ua.Address.IP()
			if ip == nil {
				continue
			}
			addr, ok := netip.AddrFromSlice(ip)
			if !ok {
				continue
			}
			u := addr.Unmap()
			if u.IsLoopback() || u.IsLinkLocalUnicast() || u.IsUnspecified() {
				continue
			}
			if IsFakeIP(u) {
				s.hasFakeIP = true
				continue
			}
			if u.Is4() {
				s.hasV4 = true
			} else {
				s.hasV6 = true
			}
		}

		seenDNS := make(map[netip.Addr]struct{})
		for da := aa.FirstDnsServerAddress; da != nil; da = da.Next {
			ip := da.Address.IP()
			if ip == nil {
				continue
			}
			addr, ok := netip.AddrFromSlice(ip)
			if !ok {
				continue
			}
			u := addr.Unmap()
			if u.IsLinkLocalUnicast() && u.Zone() == "" && name != "" {
				u = u.WithZone(name)
			}
			if !IsUsableUpstreamDNS(u) {
				continue
			}
			if _, exists := seenDNS[u]; !exists {
				seenDNS[u] = struct{}{}
				s.dns = append(s.dns, u)
			}
		}
		out = append(out, s)
	}
	return out
}
