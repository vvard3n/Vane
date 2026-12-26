//go:build windows

package netif

import (
	"context"
	"fmt"
	"net"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

const (
	// Windows Winsock unicast interface options from <ws2tcpip.h>.
	// IP_UNICAST_IF requires network byte order (big-endian);
	// IPV6_UNICAST_IF requires host byte order (little-endian on x86/arm64).
	windowsIPUnicastIF   = 31
	windowsIPv6UnicastIF = 31
)

// BoundPacketDialer implements ipsec.PacketDialer and binds the underlying UDP socket
// to a specific Windows network interface via IP_UNICAST_IF / IPV6_UNICAST_IF.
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

	listenNet, listenAddr, _ := resolvePacketTarget(network, addr)
	lc := net.ListenConfig{
		Control: bindWindowsSocketControl(iface.Index),
	}
	pc, err := lc.ListenPacket(ctx, listenNet, listenAddr)
	if err != nil {
		return nil, fmt.Errorf("netif: bind packet socket to %s (index %d): %w", d.InterfaceName, iface.Index, err)
	}
	return pc, nil
}

// NewDirectDialer creates a net.Dialer optionally bound to a specific Windows network interface.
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
	d.Control = bindWindowsSocketControl(iface.Index)
	return d, nil
}

func bindWindowsSocketControl(ifIndex int) func(network, address string, c syscall.RawConn) error {
	return func(network, address string, c syscall.RawConn) error {
		var sockErr error
		err := c.Control(func(fd uintptr) {
			h := windows.Handle(fd)
			switch network {
			case "tcp4", "udp4":
				b := encodeWindowsIPv4UnicastIF(uint32(ifIndex))
				sockErr = windows.Setsockopt(h, windows.IPPROTO_IP, windowsIPUnicastIF, &b[0], int32(len(b)))
			case "tcp6", "udp6":
				sockErr = windows.SetsockoptInt(h, windows.IPPROTO_IPV6, windowsIPv6UnicastIF, ifIndex)
			default:
				if err6 := windows.SetsockoptInt(h, windows.IPPROTO_IPV6, windowsIPv6UnicastIF, ifIndex); err6 != nil {
					b := encodeWindowsIPv4UnicastIF(uint32(ifIndex))
					sockErr = windows.Setsockopt(h, windows.IPPROTO_IP, windowsIPUnicastIF, &b[0], int32(len(b)))
				}
			}
		})
		if err != nil {
			return err
		}
		return sockErr
	}
}
