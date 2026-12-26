package anyconnect

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tun2net "github.com/n0madic/go-tun2net"

	"vane/internal/config"
	"vane/internal/tunnel"
)

const (
	defaultDPDInterval       = 30 * time.Second
	defaultKeepaliveInterval = 20 * time.Second
	minDPDInterval           = 5 * time.Second
)

func init() {
	tunnel.RegisterDriver(NewDriver())
}

// Driver implements tunnel.Driver for pure-Go Cisco AnyConnect (CSTP over TLS).
type Driver struct{}

// NewDriver returns the built-in Cisco AnyConnect protocol driver.
func NewDriver() tunnel.Driver {
	return Driver{}
}

func (Driver) Protocol() string    { return config.ProtocolAnyConnect }
func (Driver) DisplayName() string { return "AnyConnect" }

func (Driver) Dial(ctx context.Context, opts tunnel.DialOptions) (tunnel.Client, error) {
	ep, err := parseEndpoint(opts.Profile.Server)
	if err != nil {
		return nil, err
	}
	tlsCfg, err := buildTLSConfig(opts.Profile, ep.Host)
	if err != nil {
		return nil, err
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	opts.Logger = logger

	cookie, err := authenticate(ctx, opts, tlsCfg, ep)
	if err != nil {
		return nil, err
	}

	sess, err := establishCSTP(ctx, opts, tlsCfg, ep, cookie)
	if err != nil {
		return nil, err
	}

	c := &Client{
		opts:     opts,
		ep:       ep,
		tlsCfg:   tlsCfg,
		logger:   logger,
		cookie:   cookie,
		deathSig: make(chan struct{}, 1),
	}
	c.superCtx, c.superCancel = context.WithCancel(context.Background())
	c.setSession(sess)

	bridge, err := tunnel.NewPacketBridge(sess.tunCfg, c.sendDataPacket, logger)
	if err != nil {
		_ = sess.close()
		c.superCancel()
		return nil, err
	}
	c.bridge = bridge

	if opts.Profile.AutoReconnect {
		c.superWG.Add(1)
		go c.supervise()
	}
	c.startSessionWorkers(sess)
	if c.superCtx.Err() == nil {
		c.connected.Store(true)
	}
	return c, nil
}

func buildTLSConfig(prof config.VPNProfile, serverHost string) (*tls.Config, error) {
	cfg := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		ServerName:         serverHost,
		InsecureSkipVerify: prof.InsecureSkipVerify,
	}
	if prof.CACertPath != "" {
		pool, err := tunnel.LoadCAPool(prof.CACertPath)
		if err != nil {
			return nil, err
		}
		cfg.RootCAs = pool
	}
	return cfg, nil
}

type cstpSession struct {
	conn   *tls.Conn
	br     *bufio.Reader // MUST be reused after reading the HTTP CONNECT response
	info   tunnel.Info
	tunCfg tun2net.TunConfig

	dpdInterval       time.Duration
	keepaliveInterval time.Duration

	writeMu     sync.Mutex
	lastInbound atomic.Int64
	closeOnce   sync.Once
}

func (s *cstpSession) writeFrame(pktType byte, payload []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return writeFrame(s.conn, pktType, payload)
}

func (s *cstpSession) close() error {
	var err error
	s.closeOnce.Do(func() {
		err = s.conn.Close()
	})
	return err
}

func (s *cstpSession) sendDisconnectGraceful() {
	_ = s.conn.SetWriteDeadline(time.Now().Add(1 * time.Second))
	_ = s.writeFrame(pktDisconnect, nil)
}

func establishCSTP(ctx context.Context, opts tunnel.DialOptions, tlsCfg *tls.Config, ep serverEndpoint, cookie string) (*cstpSession, error) {
	dialTCP := opts.DialTCP
	if dialTCP == nil {
		var d net.Dialer
		d.Timeout = 20 * time.Second
		dialTCP = d.DialContext
	}
	rawConn, err := dialTCP(ctx, "tcp", ep.HostPort)
	if err != nil {
		return nil, fmt.Errorf("anyconnect dial %s: %w", ep.HostPort, err)
	}

	tlsConn := tls.Client(rawConn, tlsCfg.Clone())
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = rawConn.Close()
		return nil, fmt.Errorf("anyconnect TLS handshake: %w", err)
	}

	mtu := opts.Profile.MTU
	if mtu == 0 {
		mtu = 1400
	}
	addrType := "IPv4"
	if opts.Profile.RequestIPv6 {
		addrType = "IPv4,IPv6"
	}

	var reqBuf strings.Builder
	reqBuf.WriteString("CONNECT /CSCOSSLC/tunnel HTTP/1.1\r\n")
	fmt.Fprintf(&reqBuf, "Host: %s\r\n", ep.HostPort)
	fmt.Fprintf(&reqBuf, "User-Agent: %s\r\n", userAgent(opts.Profile))
	fmt.Fprintf(&reqBuf, "Cookie: webvpn=%s\r\n", cookie)
	reqBuf.WriteString("X-CSTP-Version: 1\r\n")
	reqBuf.WriteString("X-CSTP-Accept-Encoding: identity\r\n")
	fmt.Fprintf(&reqBuf, "X-CSTP-Base-MTU: %d\r\n", mtu)
	fmt.Fprintf(&reqBuf, "X-CSTP-MTU: %d\r\n", mtu)
	fmt.Fprintf(&reqBuf, "X-CSTP-Address-Type: %s\r\n", addrType)
	reqBuf.WriteString("Connection: close\r\n\r\n")

	if dl, ok := ctx.Deadline(); ok {
		_ = tlsConn.SetDeadline(dl)
	}
	if _, err := io.WriteString(tlsConn, reqBuf.String()); err != nil {
		_ = tlsConn.Close()
		return nil, fmt.Errorf("anyconnect send CONNECT: %w", err)
	}

	// Keep this exact bufio.Reader for subsequent CSTP frame reads so buffered bytes are never lost.
	br := bufio.NewReaderSize(tlsConn, 64*1024)
	dummyReq := &http.Request{Method: http.MethodConnect}
	resp, err := http.ReadResponse(br, dummyReq)
	if err != nil {
		_ = tlsConn.Close()
		return nil, fmt.Errorf("anyconnect read CONNECT response: %w", err)
	}
	_ = tlsConn.SetDeadline(time.Time{})

	if resp.StatusCode != http.StatusOK {
		_ = tlsConn.Close()
		return nil, &httpStatusError{Code: resp.StatusCode, Status: resp.Status}
	}

	info, tunCfg, dpd, ka := parseCSTPHeaders(resp.Header, tlsConn.ConnectionState(), mtu)
	if !info.LocalIP.IsValid() && !info.LocalIP6.IsValid() {
		_ = tlsConn.Close()
		return nil, errors.New("anyconnect: server did not assign an IP address (missing X-CSTP-Address)")
	}

	sess := &cstpSession{
		conn:              tlsConn,
		br:                br,
		info:              info,
		tunCfg:            tunCfg,
		dpdInterval:       dpd,
		keepaliveInterval: ka,
	}
	sess.lastInbound.Store(time.Now().UnixNano())
	return sess, nil
}

type httpStatusError struct {
	Code   int
	Status string
}

func (e *httpStatusError) Error() string {
	return fmt.Sprintf("anyconnect CONNECT rejected: %s", e.Status)
}

func parseCSTPHeaders(h http.Header, cs tls.ConnectionState, fallbackMTU uint32) (tunnel.Info, tun2net.TunConfig, time.Duration, time.Duration) {
	info := tunnel.Info{
		Protocol:    config.ProtocolAnyConnect,
		CipherSuite: formatTLSSuite(cs),
	}
	tunCfg := tun2net.TunConfig{
		MTU: fallbackMTU,
	}

	if v := strings.TrimSpace(h.Get("X-CSTP-Address")); v != "" {
		if ip, err := netip.ParseAddr(v); err == nil {
			info.LocalIP = ip.Unmap()
			tunCfg.LocalIP = info.LocalIP
		}
	}
	if v := strings.TrimSpace(h.Get("X-CSTP-Netmask")); v != "" {
		if mask, err := netip.ParseAddr(v); err == nil {
			tunCfg.Netmask = mask.Unmap()
		}
	}
	if v := strings.TrimSpace(h.Get("X-CSTP-Address-IP6")); v != "" {
		if pfx, err := netip.ParsePrefix(v); err == nil {
			info.LocalIP6 = pfx
			tunCfg.LocalIP6 = pfx
		} else if ip, ierr := netip.ParseAddr(v); ierr == nil {
			pfx := netip.PrefixFrom(ip, 128)
			info.LocalIP6 = pfx
			tunCfg.LocalIP6 = pfx
		}
	}
	for _, raw := range h.Values("X-CSTP-DNS") {
		for item := range strings.SplitSeq(raw, ",") {
			if ip, err := netip.ParseAddr(strings.TrimSpace(item)); err == nil {
				ip = ip.Unmap()
				if ip.Is4() {
					info.DNS = append(info.DNS, ip)
				} else {
					info.DNS6 = append(info.DNS6, ip)
				}
				tunCfg.DNS = append(tunCfg.DNS, ip)
			}
		}
	}
	if v := strings.TrimSpace(h.Get("X-CSTP-MTU")); v != "" {
		if mtu, err := strconv.ParseUint(v, 10, 32); err == nil && mtu >= 576 {
			tunCfg.MTU = uint32(mtu)
		}
	}
	for _, raw := range append(h.Values("X-CSTP-Split-Include"), h.Values("X-CSTP-Split-Include-IP6")...) {
		for item := range strings.SplitSeq(raw, ",") {
			if pfx, ok := parseCSTPSubnet(item); ok {
				info.Subnets = append(info.Subnets, pfx)
				if pfx.Addr().Is4() {
					tunCfg.Routes = append(tunCfg.Routes, pfx)
				} else {
					tunCfg.Routes6 = append(tunCfg.Routes6, pfx)
				}
			}
		}
	}
	for _, raw := range h.Values("X-CSTP-Split-DNS") {
		for item := range strings.SplitSeq(raw, ",") {
			d := strings.TrimSpace(item)
			if d != "" {
				info.DNSDomains = append(info.DNSDomains, d)
			}
		}
	}

	dpd := defaultDPDInterval
	if v := strings.TrimSpace(h.Get("X-CSTP-DPD")); v != "" {
		if secs, err := strconv.Atoi(v); err == nil {
			if secs <= 0 {
				dpd = 0
			} else {
				dpd = time.Duration(secs) * time.Second
				if dpd < minDPDInterval {
					dpd = minDPDInterval
				}
			}
		}
	}
	ka := defaultKeepaliveInterval
	if v := strings.TrimSpace(h.Get("X-CSTP-Keepalive")); v != "" {
		if secs, err := strconv.Atoi(v); err == nil {
			if secs <= 0 {
				ka = 0
			} else {
				ka = time.Duration(secs) * time.Second
				if ka < minDPDInterval {
					ka = minDPDInterval
				}
			}
		}
	}

	for k, vals := range h {
		if strings.HasPrefix(strings.ToUpper(k), "X-CSTP-") {
			info.RawAttrs = append(info.RawAttrs, fmt.Sprintf("%s=%s", k, strings.Join(vals, ",")))
		}
	}
	return info, tunCfg, dpd, ka
}

func formatTLSSuite(cs tls.ConnectionState) string {
	ver := "TLS"
	switch cs.Version {
	case tls.VersionTLS13:
		ver = "TLS 1.3"
	case tls.VersionTLS12:
		ver = "TLS 1.2"
	}
	suite := tls.CipherSuiteName(cs.CipherSuite)
	if suite == "" {
		return ver
	}
	return ver + " · " + suite
}

// Client is an active Cisco AnyConnect CSTP tunnel backed by tunnel.PacketBridge.
type Client struct {
	opts   tunnel.DialOptions
	ep     serverEndpoint
	tlsCfg *tls.Config
	logger *slog.Logger
	bridge *tunnel.PacketBridge

	mu        sync.RWMutex
	cookie    string
	sess      *cstpSession
	sessDone  context.CancelFunc
	closed    bool
	connected atomic.Bool

	superCtx    context.Context
	superCancel context.CancelFunc
	superWG     sync.WaitGroup
	deathSig    chan struct{}

	workerWG  sync.WaitGroup
	closeOnce sync.Once
}

func (c *Client) curSession() *cstpSession {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.sess
}

func (c *Client) setSession(s *cstpSession) {
	c.mu.Lock()
	c.sess = s
	c.mu.Unlock()
}

func (c *Client) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	return c.bridge.DialContext(ctx, network, addr)
}

func (c *Client) Resolver(dnsOverride string) *net.Resolver {
	info := c.Info()
	return c.bridge.Resolver(info.DNS, info.DNS6, dnsOverride)
}

func (c *Client) Info() tunnel.Info {
	s := c.curSession()
	if s == nil {
		return tunnel.Info{Protocol: config.ProtocolAnyConnect}
	}
	return s.info
}

// Connected reports whether the CSTP session is currently live and not closing or reconnecting.
func (c *Client) Connected() bool {
	if c == nil || c.superCtx.Err() != nil {
		return false
	}
	c.mu.RLock()
	ok := !c.closed && c.sess != nil
	c.mu.RUnlock()
	return ok && c.connected.Load()
}

func (c *Client) sendDataPacket(ctx context.Context, pkt []byte) error {
	s := c.curSession()
	if s == nil {
		return net.ErrClosed
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = s.conn.SetWriteDeadline(dl)
		defer func() { _ = s.conn.SetWriteDeadline(time.Time{}) }()
	}
	return s.writeFrame(pktData, pkt)
}

func (c *Client) startSessionWorkers(s *cstpSession) {
	ctx, cancel := context.WithCancel(c.superCtx)
	c.mu.Lock()
	c.sessDone = cancel
	c.mu.Unlock()

	c.workerWG.Add(1)
	go func() {
		defer c.workerWG.Done()
		c.rxLoop(ctx, s)
	}()

	if s.dpdInterval > 0 || s.keepaliveInterval > 0 {
		c.workerWG.Add(1)
		go func() {
			defer c.workerWG.Done()
			c.keepaliveLoop(ctx, s)
		}()
	}
}

func (c *Client) rxLoop(ctx context.Context, s *cstpSession) {
	defer c.signalDeath(s)
	for {
		pktType, payload, err := readFrame(s.br)
		if err != nil {
			if ctx.Err() == nil && c.superCtx.Err() == nil {
				c.logger.Warn("anyconnect CSTP read closed", "err", err)
			}
			return
		}
		s.lastInbound.Store(time.Now().UnixNano())

		switch pktType {
		case pktData:
			if len(payload) > 0 {
				c.bridge.DeliverInbound(payload)
			}
		case pktDPDReq:
			// Reply off the read loop so a stalled write cannot deadlock frame reads.
			data := append([]byte(nil), payload...)
			go func() {
				if err := s.writeFrame(pktDPDResp, data); err != nil {
					c.logger.Debug("anyconnect DPD response failed", "err", err)
				}
			}()
		case pktDPDResp, pktKeepalive:
			// Liveness already updated via lastInbound.
		case pktCompressed:
			c.logger.Warn("anyconnect received compressed CSTP packet (unsupported), ignoring")
		case pktDisconnect, pktTerminate:
			c.logger.Info("anyconnect server requested disconnect", "type", pktType, "reason", string(payload))
			return
		default:
			c.logger.Debug("anyconnect ignoring unknown CSTP frame", "type", pktType, "len", len(payload))
		}
	}
}

func (c *Client) keepaliveLoop(ctx context.Context, s *cstpSession) {
	var dpdTicker *time.Ticker
	var kaTicker *time.Ticker
	var dpdCh <-chan time.Time
	var kaCh <-chan time.Time

	if s.dpdInterval > 0 {
		dpdTicker = time.NewTicker(s.dpdInterval)
		dpdCh = dpdTicker.C
		defer dpdTicker.Stop()
	}
	if s.keepaliveInterval > 0 {
		kaTicker = time.NewTicker(s.keepaliveInterval)
		kaCh = kaTicker.C
		defer kaTicker.Stop()
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-kaCh:
			if err := s.writeFrame(pktKeepalive, nil); err != nil {
				if ctx.Err() == nil {
					c.logger.Debug("anyconnect keepalive failed", "err", err)
					_ = s.close()
				}
				return
			}
		case <-dpdCh:
			last := time.Unix(0, s.lastInbound.Load())
			if time.Since(last) >= 3*s.dpdInterval {
				c.logger.Warn("anyconnect DPD timeout, closing session", "idle", time.Since(last).Round(time.Second))
				_ = s.close()
				return
			}
			if err := s.writeFrame(pktDPDReq, nil); err != nil {
				if ctx.Err() == nil {
					c.logger.Debug("anyconnect DPD request failed", "err", err)
					_ = s.close()
				}
				return
			}
		}
	}
}

func (c *Client) signalDeath(dead *cstpSession) {
	if c.superCtx.Err() != nil {
		return
	}
	c.mu.Lock()
	stale := c.closed || (dead != nil && c.sess != dead)
	if !stale {
		c.connected.Store(false)
	}
	c.mu.Unlock()
	if stale {
		return
	}
	if !c.opts.Profile.AutoReconnect {
		go func() { _ = c.Close() }()
		return
	}
	select {
	case c.deathSig <- struct{}{}:
	default:
	}
}

func (c *Client) supervise() {
	defer c.superWG.Done()
	for {
		select {
		case <-c.superCtx.Done():
			return
		case <-c.deathSig:
			c.reconnectLoop()
		}
	}
}

func (c *Client) reconnectLoop() {
	backoff := 2 * time.Second
	const maxBackoff = 30 * time.Second

	for {
		if c.superCtx.Err() != nil {
			return
		}
		c.logger.Info("anyconnect reconnecting", "delay", backoff)
		tm := time.NewTimer(backoff)
		select {
		case <-c.superCtx.Done():
			tm.Stop()
			return
		case <-tm.C:
		}

		c.connected.Store(false)
		if old := c.curSession(); old != nil {
			_ = old.close()
		}
		c.mu.Lock()
		c.sess = nil
		cancelOld := c.sessDone
		c.sessDone = nil
		cookie := c.cookie
		c.mu.Unlock()
		if cancelOld != nil {
			cancelOld()
		}

		dialCtx, cancel := context.WithTimeout(c.superCtx, 30*time.Second)
		sess, err := establishCSTP(dialCtx, c.opts, c.tlsCfg, c.ep, cookie)
		if err != nil {
			var statusErr *httpStatusError
			if errors.As(err, &statusErr) && c.opts.Profile.Username != "" && c.opts.Profile.Password != "" {
				c.logger.Info("anyconnect cookie rejected, re-authenticating")
				newCookie, aerr := authenticate(dialCtx, c.opts, c.tlsCfg, c.ep)
				if aerr == nil {
					cookie = newCookie
					c.mu.Lock()
					c.cookie = newCookie
					c.mu.Unlock()
					sess, err = establishCSTP(dialCtx, c.opts, c.tlsCfg, c.ep, cookie)
				} else {
					err = aerr
				}
			}
		}
		cancel()

		if err != nil {
			if c.superCtx.Err() != nil {
				return
			}
			c.logger.Warn("anyconnect reconnect failed", "err", err)
			backoff *= 2
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
			continue
		}

		c.setSession(sess)
		c.bridge.Reconfigure(sess.tunCfg)
		c.startSessionWorkers(sess)
		if c.superCtx.Err() == nil {
			c.connected.Store(true)
		}
		c.logger.Info("anyconnect reconnected", "local_ip", sess.info.LocalIP.String(), "suite", sess.info.CipherSuite)
		return
	}
}

func (c *Client) Close() error {
	var errs []error
	c.closeOnce.Do(func() {
		c.connected.Store(false)
		c.superCancel()
		c.superWG.Wait()

		c.mu.Lock()
		c.closed = true
		sess := c.sess
		cancelSess := c.sessDone
		cookie := c.cookie
		c.sess = nil
		c.sessDone = nil
		c.mu.Unlock()

		if cancelSess != nil {
			cancelSess()
		}
		if sess != nil {
			sess.sendDisconnectGraceful()
			if err := sess.close(); err != nil {
				errs = append(errs, err)
			}
		}
		c.workerWG.Wait()

		if c.bridge != nil {
			if err := c.bridge.Close(); err != nil {
				errs = append(errs, err)
			}
		}
		// Only log out when we authenticated with credentials (do not invalidate a user-supplied SSO cookie).
		if c.opts.Profile.Cookie == "" && cookie != "" {
			logout(context.Background(), c.opts, c.tlsCfg, c.ep, cookie)
		}
	})
	return errors.Join(errs...)
}
