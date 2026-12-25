//go:build darwin

package netif

import (
	"context"
	"fmt"
	"net"
	"syscall"
	"time"
)

const (
	// macOS (Darwin) socket options from <netinet/in.h> and <netinet6/in6.h>
	darwinIPBoundIF   = 25  // IP_BOUND_IF
	darwinIPv6BoundIF = 125 // IPV6_BOUND_IF
)

// BoundPacketDialer implements ipsec.PacketDialer and binds the underlying UDP socket
// to a specific macOS network interface via IP_BOUND_IF / IPV6_BOUND_IF.
type BoundPacketDialer struct {
	InterfaceName string
}

// DialPacket opens a UDP PacketConn bound to InterfaceName (when non-empty).
func (d *BoundPacketDialer) DialPacket(ctx context.Context, network, addr string) (net.PacketConn, error) {
	if d.InterfaceName == "" {
		return net.ListenUDP(network, nil)
	}

	iface, err := net.InterfaceByName(d.InterfaceName)
	if err != nil {
		return nil, fmt.Errorf("netif: interface %q not found: %w", d.InterfaceName, err)
	}

	// Determine target address family so we bind with matching socket option.
	listenNet := "udp4"
	listenAddr := "0.0.0.0:0"
	if remote, rerr := net.ResolveUDPAddr(network, addr); rerr == nil && remote.IP != nil {
		if remote.IP.To4() == nil {
			listenNet = "udp6"
			listenAddr = "[::]:0"
		}
	}

	lc := net.ListenConfig{
		Control: bindSocketControl(iface.Index),
	}
	pc, err := lc.ListenPacket(ctx, listenNet, listenAddr)
	if err != nil {
		return nil, fmt.Errorf("netif: bind packet socket to %s (index %d): %w", d.InterfaceName, iface.Index, err)
	}
	return pc, nil
}

// NewDirectDialer creates a net.Dialer optionally bound to a specific macOS network interface.
func NewDirectDialer(interfaceName string, timeout time.Duration) (*net.Dialer, error) {
	d := &net.Dialer{
		Timeout:   timeout,
		KeepAlive: 30 * time.Second,
	}
	if interfaceName == "" {
		return d, nil
	}
	iface, err := net.InterfaceByName(interfaceName)
	if err != nil {
		return nil, fmt.Errorf("netif: direct interface %q not found: %w", interfaceName, err)
	}
	d.Control = bindSocketControl(iface.Index)
	return d, nil
}

func bindSocketControl(ifIndex int) func(network, address string, c syscall.RawConn) error {
	return func(network, address string, c syscall.RawConn) error {
		var sockErr error
		err := c.Control(func(fd uintptr) {
			switch network {
			case "tcp4", "udp4":
				sockErr = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, darwinIPBoundIF, ifIndex)
			case "tcp6", "udp6":
				sockErr = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IPV6, darwinIPv6BoundIF, ifIndex)
			default:
				// Dual-stack or unspecified: try IPv6 first, fall back to IPv4.
				if err6 := syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IPV6, darwinIPv6BoundIF, ifIndex); err6 != nil {
					sockErr = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, darwinIPBoundIF, ifIndex)
				}
			}
		})
		if err != nil {
			return err
		}
		return sockErr
	}
}
