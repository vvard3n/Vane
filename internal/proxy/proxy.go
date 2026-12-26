package proxy

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	handshakeTimeout = 30 * time.Second
	dialTimeout      = 25 * time.Second
	idleTimeout      = 10 * time.Minute

	socksVersion         = 0x05
	methodNoAuth         = 0x00
	methodNoneOK         = 0xFF
	cmdConnect           = 0x01
	atypIPv4             = 0x01
	atypDomain           = 0x03
	atypIPv6             = 0x04
	repSuccess           = 0x00
	repHostUnreach       = 0x04
	repConnRefused       = 0x05
	repCommandNotSupport = 0x07
	repAddrNotSupport    = 0x08
)

// RouteDecision indicates whether a target goes through VPN or DIRECT.
type RouteDecision struct {
	UseVPN    bool
	ProfileID string
	Via       string
	Reason    string
}

// Router resolves the target route and dials connections.
type Router interface {
	Decide(host string) RouteDecision
	DialVPN(ctx context.Context, profileID, host, port string) (net.Conn, error)
	DialDirect(ctx context.Context, host, port string) (net.Conn, error)
}

// RecentRequest represents one proxied connection for the live activity feed.
type RecentRequest struct {
	ID        int64  `json:"id"`
	Timestamp string `json:"timestamp"`
	Host      string `json:"host"`
	Port      string `json:"port"`
	Route     string `json:"route"`         // "VPN" or "DIRECT"
	Via       string `json:"via,omitempty"` // connection name when routed via VPN
	Reason    string `json:"reason"`        // matched rule or mode
	BytesUp   uint64 `json:"bytes_up"`
	BytesDown uint64 `json:"bytes_down"`
	Status    string `json:"status"` // "active", "done", "error"
}

// DomainStat aggregates traffic and connection counts per host/domain.
type DomainStat struct {
	Host      string `json:"host"`
	Route     string `json:"route"`
	Via       string `json:"via,omitempty"`
	Hits      uint64 `json:"hits"`
	BytesUp   uint64 `json:"bytes_up"`
	BytesDown uint64 `json:"bytes_down"`
}

// Stats holds live proxy traffic counters and recent activity.
type Stats struct {
	ActiveConns    int64           `json:"active_conns"`
	VPNConns       uint64          `json:"vpn_conns"`
	DirectConns    uint64          `json:"direct_conns"`
	BytesUp        uint64          `json:"bytes_up"`
	BytesDown      uint64          `json:"bytes_down"`
	ListenAddr     string          `json:"listen_addr"`
	RecentRequests []RecentRequest `json:"recent_requests,omitempty"`
	TopDomains     []DomainStat    `json:"top_domains,omitempty"`
}

// Server is a mixed SOCKS5 + HTTP/HTTPS CONNECT proxy server.
type Server struct {
	router Router
	log    *slog.Logger

	mu         sync.Mutex
	ln         net.Listener
	listenAddr string
	cancel     context.CancelFunc
	wg         sync.WaitGroup

	activeConns atomic.Int64
	vpnConns    atomic.Uint64
	directConns atomic.Uint64
	bytesUp     atomic.Uint64
	bytesDown   atomic.Uint64

	trackMu   sync.Mutex
	nextReqID int64
	recent    []*RecentRequest
	domains   map[string]*DomainStat
}

func NewServer(router Router, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &Server{
		router:  router,
		log:     logger,
		domains: make(map[string]*DomainStat),
	}
}

// Start begins listening on addr (e.g. "127.0.0.1:10808").
func (s *Server) Start(addr string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ln != nil {
		return nil
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("proxy listen %s: %w", addr, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.ln = ln
	s.listenAddr = ln.Addr().String()
	s.cancel = cancel

	s.log.Info("mixed SOCKS5/HTTP proxy listening", "addr", s.listenAddr)
	s.wg.Add(1)
	go s.acceptLoop(ctx, ln)
	return nil
}

// Stop closes the listener and cancels active handlers.
func (s *Server) Stop() {
	s.mu.Lock()
	ln := s.ln
	cancel := s.cancel
	s.ln = nil
	s.cancel = nil
	s.listenAddr = ""
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if ln != nil {
		_ = ln.Close()
	}
	s.wg.Wait()
}

// Restart stops any existing listener and starts on the new address.
func (s *Server) Restart(addr string) error {
	s.Stop()
	return s.Start(addr)
}

func (s *Server) ResetStats() {
	s.vpnConns.Store(0)
	s.directConns.Store(0)
	s.bytesUp.Store(0)
	s.bytesDown.Store(0)
	s.trackMu.Lock()
	s.recent = nil
	s.domains = make(map[string]*DomainStat)
	s.trackMu.Unlock()
}

func (s *Server) Stats() Stats {
	s.mu.Lock()
	addr := s.listenAddr
	s.mu.Unlock()

	s.trackMu.Lock()
	recentOut := make([]RecentRequest, 0, len(s.recent))
	for i := len(s.recent) - 1; i >= 0; i-- {
		recentOut = append(recentOut, *s.recent[i])
	}
	topOut := make([]DomainStat, 0, len(s.domains))
	for _, ds := range s.domains {
		topOut = append(topOut, *ds)
	}
	s.trackMu.Unlock()

	sort.Slice(topOut, func(i, j int) bool {
		ti := topOut[i].BytesUp + topOut[i].BytesDown
		tj := topOut[j].BytesUp + topOut[j].BytesDown
		if ti != tj {
			return ti > tj
		}
		return topOut[i].Hits > topOut[j].Hits
	})
	if len(topOut) > 15 {
		topOut = topOut[:15]
	}

	return Stats{
		ActiveConns:    s.activeConns.Load(),
		VPNConns:       s.vpnConns.Load(),
		DirectConns:    s.directConns.Load(),
		BytesUp:        s.bytesUp.Load(),
		BytesDown:      s.bytesDown.Load(),
		ListenAddr:     addr,
		RecentRequests: recentOut,
		TopDomains:     topOut,
	}
}

func (s *Server) recordRequest(host, port, route, via, reason, status string) *RecentRequest {
	s.trackMu.Lock()
	defer s.trackMu.Unlock()
	s.nextReqID++
	req := &RecentRequest{
		ID:        s.nextReqID,
		Timestamp: time.Now().Format("15:04:05"),
		Host:      host,
		Port:      port,
		Route:     route,
		Via:       via,
		Reason:    reason,
		Status:    status,
	}
	const maxRecent = 60
	if len(s.recent) >= maxRecent {
		copy(s.recent, s.recent[1:])
		s.recent[len(s.recent)-1] = req
	} else {
		s.recent = append(s.recent, req)
	}
	ds, ok := s.domains[host]
	if !ok {
		ds = &DomainStat{Host: host, Route: route, Via: via}
		s.domains[host] = ds
	}
	ds.Route = route
	ds.Via = via
	ds.Hits++
	return req
}

func (s *Server) addRequestBytes(req *RecentRequest, upDelta, downDelta uint64) {
	if req == nil {
		return
	}
	s.trackMu.Lock()
	req.BytesUp += upDelta
	req.BytesDown += downDelta
	if ds, ok := s.domains[req.Host]; ok {
		ds.BytesUp += upDelta
		ds.BytesDown += downDelta
	}
	s.trackMu.Unlock()
}

func (s *Server) markRequestStatus(req *RecentRequest, status string) {
	if req == nil {
		return
	}
	s.trackMu.Lock()
	req.Status = status
	s.trackMu.Unlock()
}

func (s *Server) acceptLoop(ctx context.Context, ln net.Listener) {
	defer s.wg.Done()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			continue
		}
		s.wg.Add(1)
		go func(c net.Conn) {
			defer s.wg.Done()
			s.activeConns.Add(1)
			defer s.activeConns.Add(-1)
			s.handleConn(ctx, c)
		}(conn)
	}
}

func (s *Server) handleConn(ctx context.Context, conn net.Conn) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(handshakeTimeout))

	br := bufio.NewReader(conn)
	first, err := br.Peek(1)
	if err != nil {
		return
	}
	if first[0] == socksVersion {
		s.handleSOCKS5(ctx, conn, br)
	} else {
		s.handleHTTP(ctx, conn, br)
	}
}

func (s *Server) dialRouted(ctx context.Context, host, port string) (net.Conn, RouteDecision, *RecentRequest, error) {
	dec := s.router.Decide(host)
	routeName := "DIRECT"
	via := ""
	if dec.UseVPN {
		routeName = "VPN"
		via = dec.Via
	}
	rec := s.recordRequest(host, port, routeName, via, dec.Reason, "active")

	dctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()

	var conn net.Conn
	var err error
	if dec.UseVPN {
		s.vpnConns.Add(1)
		conn, err = s.router.DialVPN(dctx, dec.ProfileID, host, port)
	} else {
		s.directConns.Add(1)
		conn, err = s.router.DialDirect(dctx, host, port)
	}
	if err != nil {
		s.markRequestStatus(rec, "error")
		s.log.Warn("proxy dial failed", "route", routeName, "reason", dec.Reason, "target", net.JoinHostPort(host, port), "err", err)
		return nil, dec, rec, err
	}
	remoteAddr := ""
	if conn != nil && conn.RemoteAddr() != nil {
		remoteAddr = conn.RemoteAddr().String()
	}
	s.log.Debug("proxy connected", "route", routeName, "reason", dec.Reason, "target", net.JoinHostPort(host, port), "remote", remoteAddr)
	return conn, dec, rec, nil
}

func (s *Server) handleSOCKS5(ctx context.Context, conn net.Conn, br *bufio.Reader) {
	hdr := make([]byte, 2)
	if _, err := io.ReadFull(br, hdr); err != nil {
		return
	}
	if hdr[0] != socksVersion {
		return
	}
	methods := make([]byte, hdr[1])
	if _, err := io.ReadFull(br, methods); err != nil {
		return
	}
	noAuthOK := false
	for _, m := range methods {
		if m == methodNoAuth {
			noAuthOK = true
			break
		}
	}
	if !noAuthOK {
		_, _ = conn.Write([]byte{socksVersion, methodNoneOK})
		return
	}
	if _, err := conn.Write([]byte{socksVersion, methodNoAuth}); err != nil {
		return
	}

	reqHdr := make([]byte, 4)
	if _, err := io.ReadFull(br, reqHdr); err != nil {
		return
	}
	if reqHdr[0] != socksVersion {
		return
	}
	if reqHdr[1] != cmdConnect {
		_ = writeSOCKS5Reply(conn, repCommandNotSupport)
		return
	}

	var host string
	switch reqHdr[3] {
	case atypIPv4:
		b := make([]byte, 4)
		if _, err := io.ReadFull(br, b); err != nil {
			return
		}
		host = net.IP(b).String()
	case atypIPv6:
		b := make([]byte, 16)
		if _, err := io.ReadFull(br, b); err != nil {
			return
		}
		host = net.IP(b).String()
	case atypDomain:
		lb := make([]byte, 1)
		if _, err := io.ReadFull(br, lb); err != nil {
			return
		}
		name := make([]byte, lb[0])
		if _, err := io.ReadFull(br, name); err != nil {
			return
		}
		host = string(name)
	default:
		_ = writeSOCKS5Reply(conn, repAddrNotSupport)
		return
	}

	portBuf := make([]byte, 2)
	if _, err := io.ReadFull(br, portBuf); err != nil {
		return
	}
	port := strconv.Itoa(int(binary.BigEndian.Uint16(portBuf)))

	_ = conn.SetDeadline(time.Time{})
	upstream, _, rec, err := s.dialRouted(ctx, host, port)
	if err != nil {
		_ = writeSOCKS5Reply(conn, dialReplyCode(err))
		return
	}
	defer func() { _ = upstream.Close() }()

	if err := writeSOCKS5Reply(conn, repSuccess); err != nil {
		s.markRequestStatus(rec, "error")
		return
	}
	s.splice(&bufferedConn{Conn: conn, br: br}, upstream, rec)
	s.markRequestStatus(rec, "done")
}

func (s *Server) handleHTTP(ctx context.Context, conn net.Conn, br *bufio.Reader) {
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	_ = conn.SetDeadline(time.Time{})

	if strings.EqualFold(req.Method, http.MethodConnect) {
		host, port, err := net.SplitHostPort(req.Host)
		if err != nil {
			host = req.Host
			port = "443"
		}
		upstream, _, rec, err := s.dialRouted(ctx, host, port)
		if err != nil {
			_, _ = io.WriteString(conn, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
			return
		}
		defer func() { _ = upstream.Close() }()
		if _, err := io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
			s.markRequestStatus(rec, "error")
			return
		}
		s.splice(&bufferedConn{Conn: conn, br: br}, upstream, rec)
		s.markRequestStatus(rec, "done")
		return
	}

	// Plain HTTP proxy request (e.g. GET http://example.com/foo HTTP/1.1)
	targetHost := req.URL.Host
	if targetHost == "" {
		targetHost = req.Host
	}
	host, port, err := net.SplitHostPort(targetHost)
	if err != nil {
		host = targetHost
		port = "80"
	}
	upstream, _, rec, err := s.dialRouted(ctx, host, port)
	if err != nil {
		_, _ = io.WriteString(conn, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		return
	}
	defer func() { _ = upstream.Close() }()

	req.RequestURI = ""
	req.URL.Scheme = ""
	req.URL.Host = ""
	req.Header.Del("Proxy-Connection")
	req.Header.Del("Proxy-Authorization")
	req.Header.Set("Connection", "close")

	if err := req.Write(upstream); err != nil {
		s.markRequestStatus(rec, "error")
		return
	}
	s.splice(&bufferedConn{Conn: conn, br: br}, upstream, rec)
	s.markRequestStatus(rec, "done")
}

func (s *Server) splice(client, upstream net.Conn, rec *RecentRequest) {
	var once sync.Once
	stop := func() { once.Do(func() { _ = client.Close(); _ = upstream.Close() }) }
	defer stop()

	var lastNanos atomic.Int64
	lastNanos.Store(time.Now().UnixNano())
	done := make(chan struct{})

	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				if time.Since(time.Unix(0, lastNanos.Load())) >= idleTimeout {
					stop()
					return
				}
			}
		}
	}()

	var wg sync.WaitGroup
	wg.Add(2)
	type closeWriter interface{ CloseWrite() error }
	pump := func(dst, src net.Conn, counter *atomic.Uint64, isUp bool) {
		defer wg.Done()
		buf := make([]byte, 32*1024)
		for {
			n, err := src.Read(buf)
			if n > 0 {
				un := uint64(n)
				counter.Add(un)
				if isUp {
					s.addRequestBytes(rec, un, 0)
				} else {
					s.addRequestBytes(rec, 0, un)
				}
				lastNanos.Store(time.Now().UnixNano())
				if _, werr := dst.Write(buf[:n]); werr != nil {
					stop()
					return
				}
			}
			if err != nil {
				if cw, ok := dst.(closeWriter); ok {
					_ = cw.CloseWrite()
				} else {
					stop()
				}
				return
			}
		}
	}
	go pump(upstream, client, &s.bytesUp, true)
	go pump(client, upstream, &s.bytesDown, false)
	wg.Wait()
	close(done)
}

type bufferedConn struct {
	net.Conn
	br *bufio.Reader
}

func (b *bufferedConn) Read(p []byte) (int, error) {
	return b.br.Read(p)
}

func dialReplyCode(err error) byte {
	if errors.Is(err, context.DeadlineExceeded) {
		return repHostUnreach
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return repHostUnreach
	}
	return repConnRefused
}

func writeSOCKS5Reply(c net.Conn, code byte) error {
	_, err := c.Write([]byte{socksVersion, code, 0x00, atypIPv4, 0, 0, 0, 0, 0, 0})
	return err
}
