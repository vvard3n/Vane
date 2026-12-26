//go:build !darwin && !linux && !windows

package netif

import (
	"context"
	"fmt"
	"net"
	"runtime"
	"time"
)

type BoundPacketDialer struct {
	InterfaceName string
}

func (d *BoundPacketDialer) DialPacket(ctx context.Context, network, addr string) (net.PacketConn, error) {
	if d.InterfaceName != "" {
		return nil, fmt.Errorf("netif: interface binding to %q is not supported on %s", d.InterfaceName, runtime.GOOS)
	}
	return net.ListenUDP(network, nil)
}

func NewDirectDialer(interfaceName string, timeout time.Duration) (*net.Dialer, error) {
	if interfaceName != "" {
		return nil, fmt.Errorf("netif: interface binding to %q is not supported on %s", interfaceName, runtime.GOOS)
	}
	return &net.Dialer{
		Timeout:   timeout,
		KeepAlive: 30 * time.Second,
	}, nil
}
