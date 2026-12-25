package tunnel

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"time"

	tun2net "github.com/n0madic/go-tun2net"
)

// PacketSendFunc transmits one outbound raw IP datagram through the concrete VPN transport.
type PacketSendFunc func(ctx context.Context, pkt []byte) error

// PacketBridge adapts any raw-IP-packet VPN tunnel (AnyConnect CSTP, future Cisco IPSec
// / L2TP+PPP, etc.) to go-tun2net's userspace gVisor TCP/IP stack.
type PacketBridge struct {
	conn   *packetSinkConn
	logger *slog.Logger

	netOnce sync.Once

	mu          sync.Mutex
	cfg         tun2net.TunConfig
	net         *tun2net.Net
	netErr      error
	closed      bool
	inbound     func(ip []byte)
	reconfigure map[int]func(tun2net.TunConfig)
	nextHook    int

	closeOnce sync.Once
}

// NewPacketBridge creates a PacketBridge backed by go-tun2net with the given layer-3 config
// and outbound packet sender. Call Close when tearing down the tunnel.
func NewPacketBridge(cfg tun2net.TunConfig, send PacketSendFunc, logger *slog.Logger) (*PacketBridge, error) {
	if send == nil {
		return nil, errors.New("packet bridge requires a non-nil send function")
	}
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	b := &PacketBridge{
		conn:        newPacketSinkConn(send),
		logger:      logger,
		cfg:         cfg,
		reconfigure: make(map[int]func(tun2net.TunConfig)),
	}
	// Pre-initialize the netstack so invalid layer-3 configs fail fast during Dial.
	if _, err := b.netstack(); err != nil {
		_ = b.conn.Close()
		return nil, err
	}
	return b, nil
}

// TunnelConn implements tun2net.PacketTunnel.
func (b *PacketBridge) TunnelConn() net.Conn { return b.conn }

// Config implements tun2net.PacketTunnel.
func (b *PacketBridge) Config() tun2net.TunConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// SetInbound implements tun2net.PacketTunnel.
func (b *PacketBridge) SetInbound(fn func(ip []byte)) (detach func()) {
	b.mu.Lock()
	b.inbound = fn
	b.mu.Unlock()
	return func() {
		b.mu.Lock()
		b.inbound = nil
		b.mu.Unlock()
	}
}

// OnReconfigure implements tun2net.PacketTunnel.
func (b *PacketBridge) OnReconfigure(fn func(tun2net.TunConfig)) (detach func()) {
	b.mu.Lock()
	id := b.nextHook
	b.nextHook++
	b.reconfigure[id] = fn
	b.mu.Unlock()
	return func() {
		b.mu.Lock()
		delete(b.reconfigure, id)
		b.mu.Unlock()
	}
}

// DeliverInbound feeds one decoded inbound IP datagram into the gVisor netstack.
// Callers may reuse ip after DeliverInbound returns.
func (b *PacketBridge) DeliverInbound(ip []byte) {
	b.mu.Lock()
	h := b.inbound
	b.mu.Unlock()
	if h != nil {
		h(ip)
	}
}

// Reconfigure updates the layer-3 assignment and notifies go-tun2net subscribers.
// Callers invoke this after reconnecting when addresses, routes, DNS, or MTU may change.
func (b *PacketBridge) Reconfigure(cfg tun2net.TunConfig) {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.cfg = cfg
	hooks := make([]func(tun2net.TunConfig), 0, len(b.reconfigure))
	for _, h := range b.reconfigure {
		hooks = append(hooks, h)
	}
	b.mu.Unlock()

	for _, h := range hooks {
		h(cfg)
	}
}

// DialContext opens a TCP/UDP connection through the userspace netstack.
func (b *PacketBridge) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	n, err := b.netstack()
	if err != nil {
		return nil, err
	}
	return n.DialContext(ctx, network, addr)
}

// ListenTCP opens a TCP listener inside the userspace netstack (useful for loopback tests).
func (b *PacketBridge) ListenTCP(addr netip.AddrPort) (net.Listener, error) {
	n, err := b.netstack()
	if err != nil {
		return nil, err
	}
	return n.ListenTCP(addr)
}

// Resolver returns a pure-Go *net.Resolver that sends DNS queries through the tunnel.
func (b *PacketBridge) Resolver(dns4, dns6 []netip.Addr, dnsOverride string) *net.Resolver {
	return NewTunnelResolver(b.DialContext, dns4, dns6, dnsOverride)
}

// NewTunnelResolver builds a *net.Resolver using dialFn. Priority:
// dnsOverride -> first IPv4 DNS -> first IPv6 DNS -> 1.1.1.1:53.
func NewTunnelResolver(
	dialFn func(ctx context.Context, network, addr string) (net.Conn, error),
	dns4, dns6 []netip.Addr,
	dnsOverride string,
) *net.Resolver {
	server := dnsOverride
	switch {
	case server != "":
		if _, _, err := net.SplitHostPort(server); err != nil {
			server = net.JoinHostPort(server, "53")
		}
	case len(dns4) > 0:
		server = net.JoinHostPort(dns4[0].String(), "53")
	case len(dns6) > 0:
		server = net.JoinHostPort(dns6[0].String(), "53")
	default:
		server = "1.1.1.1:53"
	}
	return &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return dialFn(ctx, network, server)
		},
	}
}

func (b *PacketBridge) netstack() (*tun2net.Net, error) {
	b.netOnce.Do(func() {
		n, err := tun2net.New(b, b.logger)
		b.mu.Lock()
		if b.closed {
			b.netErr = net.ErrClosed
			b.mu.Unlock()
			if n != nil {
				_ = n.Close()
			}
			return
		}
		b.net, b.netErr = n, err
		b.mu.Unlock()
	})
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, net.ErrClosed
	}
	return b.net, b.netErr
}

// Close closes the netstack and underlying outbound sink conn. Safe to call multiple times.
func (b *PacketBridge) Close() error {
	var errs []error
	b.closeOnce.Do(func() {
		b.mu.Lock()
		b.closed = true
		n := b.net
		b.net = nil
		b.mu.Unlock()

		if n != nil {
			if err := n.Close(); err != nil {
				errs = append(errs, err)
			}
		}
		if err := b.conn.Close(); err != nil {
			errs = append(errs, err)
		}
	})
	return errors.Join(errs...)
}

type packetSinkConn struct {
	send       PacketSendFunc
	sendCtx    context.Context
	sendCancel context.CancelFunc

	mu            sync.Mutex
	readDeadline  time.Time
	writeDeadline time.Time
	wake          chan struct{}

	closeOnce sync.Once
	closed    chan struct{}
}

func newPacketSinkConn(send PacketSendFunc) *packetSinkConn {
	ctx, cancel := context.WithCancel(context.Background())
	return &packetSinkConn{
		send:       send,
		sendCtx:    ctx,
		sendCancel: cancel,
		wake:       make(chan struct{}, 1),
		closed:     make(chan struct{}),
	}
}

func (c *packetSinkConn) Write(p []byte) (int, error) {
	select {
	case <-c.closed:
		return 0, net.ErrClosed
	default:
	}

	c.mu.Lock()
	wdl := c.writeDeadline
	c.mu.Unlock()

	ctx := c.sendCtx
	var cancel context.CancelFunc
	if !wdl.IsZero() {
		ctx, cancel = context.WithDeadline(c.sendCtx, wdl)
		defer cancel()
	}

	if err := c.send(ctx, p); err != nil {
		select {
		case <-c.closed:
			return 0, net.ErrClosed
		default:
		}
		return 0, err
	}
	return len(p), nil
}

func (c *packetSinkConn) Read([]byte) (int, error) {
	for {
		c.mu.Lock()
		dl := c.readDeadline
		c.mu.Unlock()

		if dl.IsZero() {
			select {
			case <-c.closed:
				return 0, net.ErrClosed
			case <-c.wake:
				continue
			}
		}
		d := time.Until(dl)
		if d <= 0 {
			return 0, bridgeTimeoutError{}
		}
		tm := time.NewTimer(d)
		select {
		case <-c.closed:
			tm.Stop()
			return 0, net.ErrClosed
		case <-tm.C:
			return 0, bridgeTimeoutError{}
		case <-c.wake:
			tm.Stop()
		}
	}
}

func (c *packetSinkConn) Close() error {
	c.closeOnce.Do(func() {
		close(c.closed)
		c.sendCancel()
	})
	return nil
}

func (c *packetSinkConn) LocalAddr() net.Addr  { return bridgeAddr{} }
func (c *packetSinkConn) RemoteAddr() net.Addr { return bridgeAddr{} }

func (c *packetSinkConn) SetDeadline(t time.Time) error {
	_ = c.SetReadDeadline(t)
	_ = c.SetWriteDeadline(t)
	return nil
}

func (c *packetSinkConn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	c.readDeadline = t
	c.mu.Unlock()
	select {
	case c.wake <- struct{}{}:
	default:
	}
	return nil
}

func (c *packetSinkConn) SetWriteDeadline(t time.Time) error {
	c.mu.Lock()
	c.writeDeadline = t
	c.mu.Unlock()
	return nil
}

type bridgeAddr struct{}

func (bridgeAddr) Network() string { return "packet-bridge" }
func (bridgeAddr) String() string  { return "packet-bridge" }

type bridgeTimeoutError struct{}

func (bridgeTimeoutError) Error() string   { return "packet bridge: deadline exceeded" }
func (bridgeTimeoutError) Timeout() bool   { return true }
func (bridgeTimeoutError) Temporary() bool { return true }

var (
	_ tun2net.PacketTunnel = (*PacketBridge)(nil)
	_ io.Closer            = (*PacketBridge)(nil)
)
