package ikev2

import (
	"context"
	"net"
	"net/netip"
	"strings"

	ipsec "github.com/n0madic/go-ipsec"

	"vane/internal/config"
	"vane/internal/tunnel"
)

func init() {
	tunnel.RegisterDriver(NewDriver())
}

// Driver adapts github.com/n0madic/go-ipsec to the generic tunnel.Driver contract.
type Driver struct{}

// NewDriver returns the built-in IKEv2 protocol driver.
func NewDriver() tunnel.Driver {
	return Driver{}
}

func (Driver) Protocol() string    { return config.ProtocolIKEv2 }
func (Driver) DisplayName() string { return "IKEv2" }

func (Driver) Dial(ctx context.Context, opts tunnel.DialOptions) (tunnel.Client, error) {
	prof := opts.Profile
	server := strings.TrimSpace(prof.Server)
	if _, _, err := net.SplitHostPort(server); err != nil {
		server = net.JoinHostPort(server, "500")
	}

	autoReconnect := prof.AutoReconnect
	reqIPv6 := prof.RequestIPv6

	ipsecCfg := ipsec.Config{
		Server:        server,
		MTU:           prof.MTU,
		Logger:        opts.Logger,
		AutoReconnect: &autoReconnect,
		RequestIPv6:   &reqIPv6,
	}

	if opts.DialPacket != nil {
		ipsecCfg.Transport = packetDialerFunc(opts.DialPacket)
	}
	if prof.AuthMode == config.AuthModePSK {
		ipsecCfg.PSK = prof.PSK
	} else {
		ipsecCfg.EAP = ipsec.EAPMSCHAPv2{
			Username: prof.Username,
			Password: prof.Password,
		}
	}
	if prof.LocalID != "" {
		ipsecCfg.LocalID = parseIdentity(prof.LocalID)
	}
	if prof.RemoteID != "" {
		ipsecCfg.RemoteID = parseIdentity(prof.RemoteID)
	}
	if prof.CACertPath != "" {
		pool, err := tunnel.LoadCAPool(prof.CACertPath)
		if err != nil {
			return nil, err
		}
		ipsecCfg.RootCAs = pool
	}

	client, err := ipsec.Dial(ctx, ipsecCfg)
	if err != nil {
		return nil, err
	}
	return &ikev2Client{client: client}, nil
}

type ikev2Client struct {
	client *ipsec.Client
}

func (c *ikev2Client) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	return c.client.DialContext(ctx, network, addr)
}

func (c *ikev2Client) Resolver(dnsOverride string) *net.Resolver {
	return c.client.Resolver(dnsOverride)
}

func (c *ikev2Client) Info() tunnel.Info {
	return tunnel.Info{
		Protocol:    config.ProtocolIKEv2,
		LocalIP:     c.client.LocalIP(),
		LocalIP6:    c.client.LocalIP6(),
		DNS:         c.client.DNS(),
		DNS6:        c.client.DNS6(),
		Subnets:     c.client.Subnets(),
		DNSDomains:  c.client.DNSDomains(),
		RemoteTS:    c.client.RemoteTS(),
		RawAttrs:    c.client.RawCPAttrs(),
		CipherSuite: c.client.ESPSuite(),
	}
}

func (c *ikev2Client) Connected() bool {
	return c.client.Connected()
}

func (c *ikev2Client) Close() error {
	return c.client.Close()
}

type packetDialerFunc func(ctx context.Context, network, addr string) (net.PacketConn, error)

func (f packetDialerFunc) DialPacket(ctx context.Context, network, addr string) (net.PacketConn, error) {
	return f(ctx, network, addr)
}

func parseIdentity(s string) ipsec.Identity {
	if strings.Contains(s, "@") {
		return ipsec.Email(s)
	}
	if a, err := netip.ParseAddr(s); err == nil {
		if a.Unmap().Is4() {
			return ipsec.IPv4(a)
		}
		return ipsec.IPv6(a)
	}
	return ipsec.FQDN(s)
}
