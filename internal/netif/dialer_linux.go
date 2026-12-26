//go:build linux

package netif

import (
	"context"
	"errors"
	"fmt"
	"net"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// BoundPacketDialer implements ipsec.PacketDialer and binds the underlying UDP socket
// to a specific Linux network interface via SO_BINDTODEVICE (with source-IP fallback
// when unprivileged or on older kernels returning EPERM/EACCES).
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

	listenNet, listenAddr, isIPv6 := resolvePacketTarget(network, addr)
	lc := net.ListenConfig{
		Control: bindLinuxDeviceControl(iface),
	}
	pc, err := lc.ListenPacket(ctx, listenNet, listenAddr)
	if err != nil {
		if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
			if srcIP, ok := interfaceSourceIP(iface, isIPv6); ok {
				fallbackLC := net.ListenConfig{}
				fallbackPC, ferr := fallbackLC.ListenPacket(ctx, listenNet, net.JoinHostPort(srcIP.String(), "0"))
				if ferr == nil {
					return fallbackPC, nil
				}
			}
		}
		return nil, fmt.Errorf("netif: bind packet socket to %s (index %d): %w", d.InterfaceName, iface.Index, err)
	}
	return pc, nil
}

// NewDirectDialer creates a net.Dialer optionally bound to a specific Linux network interface.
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
	d.Control = bindLinuxDeviceControl(iface)
	return d, nil
}

func bindLinuxDeviceControl(iface *net.Interface) func(network, address string, c syscall.RawConn) error {
	return func(network, address string, c syscall.RawConn) error {
		var sockErr error
		err := c.Control(func(fd uintptr) {
			bindErr := unix.BindToDevice(int(fd), iface.Name)
			if bindErr == nil {
				return
			}
			if errors.Is(bindErr, unix.EPERM) || errors.Is(bindErr, unix.EACCES) {
				wantV6 := network == "tcp6" || network == "udp6"
				if srcIP, ok := interfaceSourceIP(iface, wantV6); ok {
					var sa unix.Sockaddr
					if wantV6 {
						var addr16 [16]byte
						copy(addr16[:], srcIP.To16())
						sa = &unix.SockaddrInet6{Addr: addr16, ZoneId: uint32(iface.Index)}
					} else if ip4 := srcIP.To4(); ip4 != nil {
						var addr4 [4]byte
						copy(addr4[:], ip4)
						sa = &unix.SockaddrInet4{Addr: addr4}
					}
					if sa != nil {
						sockErr = unix.Bind(int(fd), sa)
						return
					}
				}
			}
			sockErr = bindErr
		})
		if err != nil {
			return err
		}
		return sockErr
	}
}
