package tunnel

import (
	"context"
	"crypto/x509"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"

	"vane/internal/config"
)

// Info describes protocol-agnostic runtime metadata reported by an established tunnel.
type Info struct {
	Protocol    string
	LocalIP     netip.Addr
	LocalIP6    netip.Prefix
	DNS         []netip.Addr
	DNS6        []netip.Addr
	Subnets     []netip.Prefix
	DNSDomains  []string
	RemoteTS    []string
	RawAttrs    []string
	CipherSuite string
}

// Client is a connected (or reconnecting) VPN tunnel instance exposed to the Manager.
type Client interface {
	DialContext(ctx context.Context, network, addr string) (net.Conn, error)
	Resolver(dnsOverride string) *net.Resolver
	Info() Info
	Connected() bool
	Close() error
}

// DialOptions carries profile configuration and interface-bound dialers into a protocol Driver.
// Future protocols (e.g. Cisco IPSec / L2TP/IPSec) reuse DialTCP / DialPacket directly
// without depending on internal/netif.
type DialOptions struct {
	Profile    config.VPNProfile
	Logger     *slog.Logger
	DialTCP    func(ctx context.Context, network, addr string) (net.Conn, error)
	DialPacket func(ctx context.Context, network, addr string) (net.PacketConn, error)
}

// Driver registers a VPN protocol implementation with the tunnel Manager.
type Driver interface {
	Protocol() string
	DisplayName() string
	Dial(ctx context.Context, opts DialOptions) (Client, error)
}

// LoadCAPool reads a PEM CA certificate bundle from path.
func LoadCAPool(path string) (*x509.CertPool, error) {
	pemBytes, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read CA certificate %q: %w", path, err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pemBytes) {
		return nil, fmt.Errorf("no valid PEM certificates found in %q", path)
	}
	return pool, nil
}
