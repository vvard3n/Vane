//go:build !darwin

package netif

import (
	"context"
	"net"
	"time"
)

type BoundPacketDialer struct {
	InterfaceName string
}

func (d *BoundPacketDialer) DialPacket(ctx context.Context, network, addr string) (net.PacketConn, error) {
	return net.ListenUDP(network, nil)
}

func NewDirectDialer(interfaceName string, timeout time.Duration) (*net.Dialer, error) {
	return &net.Dialer{
		Timeout:   timeout,
		KeepAlive: 30 * time.Second,
	}, nil
}
