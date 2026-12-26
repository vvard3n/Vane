//go:build darwin

package netif

import (
	"context"
	"testing"
)

func TestListInterfacesAndBind(t *testing.T) {
	list, err := ListInterfaces()
	if err != nil {
		t.Fatalf("ListInterfaces failed: %v", err)
	}
	if len(list) == 0 {
		t.Skip("no non-loopback interfaces found")
	}

	var target string
	for _, info := range list {
		t.Logf("interface: %s (%s) up=%v ipv4=%v", info.Name, info.DisplayName, info.IsUp, info.IPv4Addrs)
		if target == "" && info.IsUp && len(info.IPv4Addrs) > 0 {
			target = info.Name
		}
	}
	if target == "" {
		t.Skip("no active IPv4 interface found")
	}

	d := &BoundPacketDialer{InterfaceName: target}
	pc, err := d.DialPacket(context.Background(), "udp", "1.1.1.1:500")
	if err != nil {
		t.Fatalf("DialPacket bound to %s failed: %v", target, err)
	}
	_ = pc.Close()
}

func TestProbePlatformDirectRouteSkipsVirtualAndFakeDNS(t *testing.T) {
	route := probePlatformDirectRoute("")
	t.Logf("probed darwin direct route: iface=%q dns=%v", route.InterfaceName, route.DNSServers)
	if route.InterfaceName != "" && isIgnoredVirtualInterface("darwin", route.InterfaceName) {
		t.Fatalf("probePlatformDirectRoute selected virtual interface %q", route.InterfaceName)
	}
	for _, dns := range route.DNSServers {
		if !IsUsableUpstreamDNS(dns) {
			t.Fatalf("probePlatformDirectRoute returned unusable/fake DNS %s", dns)
		}
	}
}
