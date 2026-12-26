package anyconnect

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"encoding/xml"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tun2net "github.com/n0madic/go-tun2net"

	"vane/internal/config"
	"vane/internal/tunnel"
)

func TestCSTPFramingAndSubnetParser(t *testing.T) {
	var buf bytes.Buffer
	if err := writeFrame(&buf, pktData, []byte{0x45, 0x00, 0x00, 0x14}); err != nil {
		t.Fatalf("writeFrame data: %v", err)
	}
	if err := writeFrame(&buf, pktKeepalive, nil); err != nil {
		t.Fatalf("writeFrame keepalive: %v", err)
	}

	typ, payload, err := readFrame(&buf)
	if err != nil || typ != pktData || !bytes.Equal(payload, []byte{0x45, 0x00, 0x00, 0x14}) {
		t.Fatalf("unexpected frame 1: type=%d payload=%x err=%v", typ, payload, err)
	}
	typ, payload, err = readFrame(&buf)
	if err != nil || typ != pktKeepalive || len(payload) != 0 {
		t.Fatalf("unexpected frame 2: type=%d payload=%x err=%v", typ, payload, err)
	}

	if _, _, err := readFrame(bytes.NewReader([]byte("BAD!\x00\x00\x00\x00"))); err == nil {
		t.Fatalf("expected error on bad STF magic")
	}

	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"10.0.0.0/255.0.0.0", "10.0.0.0/8", true},
		{"192.168.10.5/255.255.255.0", "192.168.10.0/24", true},
		{"172.16.0.0/12", "172.16.0.0/12", true},
		{"fd00:1234::/48", "fd00:1234::/48", true},
		{"10.0.0.0/255.0.255.0", "", false},
		{"invalid", "", false},
	}
	for _, tc := range cases {
		got, ok := parseCSTPSubnet(tc.in)
		if ok != tc.ok {
			t.Fatalf("parseCSTPSubnet(%q): ok=%v, want %v", tc.in, ok, tc.ok)
		}
		if ok && got.String() != tc.want {
			t.Fatalf("parseCSTPSubnet(%q): got %q, want %q", tc.in, got.String(), tc.want)
		}
	}
}

type mockGateway struct {
	ln        net.Listener
	caPath    string
	addr      string
	token     string
	dpdEcho   chan []byte
	gotGroup  atomic.Value
	gotUser   atomic.Value
	loggedOut atomic.Bool
	wg        sync.WaitGroup
}

func startMockGateway(t *testing.T, expectedUser, expectedPass, expectedGroup string) *mockGateway {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create cert: %v", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	tlsCert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatalf("key pair: %v", err)
	}

	caPath := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caPath, certPEM, 0o600); err != nil {
		t.Fatalf("write ca cert: %v", err)
	}

	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{tlsCert},
		MinVersion:   tls.VersionTLS12,
	})
	if err != nil {
		t.Fatalf("tls listen: %v", err)
	}

	gw := &mockGateway{
		ln:      ln,
		caPath:  caPath,
		addr:    ln.Addr().String(),
		token:   "mock-webvpn-token-xyz",
		dpdEcho: make(chan []byte, 4),
	}

	gw.wg.Add(1)
	go func() {
		defer gw.wg.Done()
		for {
			conn, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			gw.wg.Add(1)
			go func(c net.Conn) {
				defer gw.wg.Done()
				gw.handleConn(t, c, expectedUser, expectedPass, expectedGroup)
			}(conn)
		}
	}()
	return gw
}

func (gw *mockGateway) close() {
	_ = gw.ln.Close()
	gw.wg.Wait()
}

func (gw *mockGateway) handleConn(t *testing.T, conn net.Conn, expectedUser, expectedPass, expectedGroup string) {
	defer func() { _ = conn.Close() }()
	br := bufio.NewReaderSize(conn, 64*1024)

	for {
		req, err := http.ReadRequest(br)
		if err != nil {
			return
		}
		switch {
		case req.Method == http.MethodPost:
			body, _ := io.ReadAll(req.Body)
			_ = req.Body.Close()

			var parsed struct {
				Type        string `xml:"type,attr"`
				GroupSelect string `xml:"group-select"`
				Opaque      struct {
					Inner string `xml:",innerxml"`
				} `xml:"opaque"`
				Auth struct {
					Username string `xml:"username"`
					Password string `xml:"password"`
				} `xml:"auth"`
			}
			_ = xml.Unmarshal(body, &parsed)

			var respXML string
			switch parsed.Type {
			case "init":
				respXML = `<?xml version="1.0" encoding="UTF-8"?>
<config-auth client="vpn" type="auth-request">
  <opaque is-for="sg"><tunnel-group>Engineering</tunnel-group></opaque>
  <auth id="main">
    <title>Login</title>
    <form method="post" action="/auth">
      <select name="group_list" label="GROUP:">
        <option>Default</option>
        <option selected="true">Engineering</option>
      </select>
      <input type="text" name="username" label="Username:"/>
      <input type="password" name="password" label="Password:"/>
    </form>
  </auth>
</config-auth>`
			case "auth-reply":
				if !strings.Contains(parsed.Opaque.Inner, "<tunnel-group>Engineering</tunnel-group>") {
					t.Errorf("expected opaque echoed back, got %q", parsed.Opaque.Inner)
				}
				gw.gotGroup.Store(parsed.GroupSelect)
				gw.gotUser.Store(parsed.Auth.Username)
				if parsed.Auth.Username == expectedUser && parsed.Auth.Password == expectedPass && parsed.GroupSelect == expectedGroup {
					respXML = fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<config-auth client="vpn" type="complete">
  <session-token>%s</session-token>
</config-auth>`, gw.token)
				} else {
					respXML = `<?xml version="1.0" encoding="UTF-8"?>
<config-auth client="vpn" type="complete">
  <error>Invalid username or password</error>
</config-auth>`
				}
			}

			fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\nContent-Type: application/xml\r\nContent-Length: %d\r\n\r\n%s", len(respXML), respXML)

		case req.Method == http.MethodGet && strings.Contains(req.URL.Path, "logout.html"):
			gw.loggedOut.Store(true)
			_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok")
			return

		case req.Method == http.MethodConnect && req.URL.Path == "/CSCOSSLC/tunnel":
			if !strings.Contains(req.Header.Get("Cookie"), "webvpn="+gw.token) {
				_, _ = io.WriteString(conn, "HTTP/1.1 401 Unauthorized\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
				return
			}
			respHdr := strings.Join([]string{
				"HTTP/1.1 200 OK",
				"X-CSTP-Address: 10.88.0.2",
				"X-CSTP-Netmask: 255.255.255.0",
				"X-CSTP-DNS: 10.88.0.1",
				"X-CSTP-MTU: 1380",
				"X-CSTP-Split-Include: 10.88.0.0/255.255.0.0",
				"X-CSTP-Split-DNS: corp.test.internal",
				"X-CSTP-DPD: 30",
				"X-CSTP-Keepalive: 20",
				"\r\n",
			}, "\r\n")
			if _, err := io.WriteString(conn, respHdr); err != nil {
				return
			}
			gw.serveCSTPTunnel(t, conn, br)
			return

		default:
			_, _ = io.WriteString(conn, "HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
			return
		}
	}
}

func (gw *mockGateway) serveCSTPTunnel(t *testing.T, conn net.Conn, br *bufio.Reader) {
	var writeMu sync.Mutex
	sendFrame := func(typ byte, payload []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return writeFrame(conn, typ, payload)
	}

	// Stand up a server-side gVisor netstack representing the corporate intranet at 10.88.0.1.
	srvBridge, err := tunnel.NewPacketBridge(tun2net.TunConfig{
		LocalIP: netip.MustParseAddr("10.88.0.1"),
		Netmask: netip.MustParseAddr("255.255.255.0"),
		MTU:     1380,
	}, func(ctx context.Context, pkt []byte) error {
		return sendFrame(pktData, pkt)
	}, nil)
	if err != nil {
		t.Errorf("server PacketBridge: %v", err)
		return
	}
	defer func() { _ = srvBridge.Close() }()

	ln, err := srvBridge.ListenTCP(netip.MustParseAddrPort("10.88.0.1:80"))
	if err != nil {
		t.Errorf("server ListenTCP: %v", err)
		return
	}
	defer func() { _ = ln.Close() }()

	httpSrv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, "anyconnect-intranet-ok")
		}),
	}
	go func() { _ = httpSrv.Serve(ln) }()
	defer func() { _ = httpSrv.Close() }()

	// Send one DPD request to verify the client echoes pktDPDResp with payload.
	_ = sendFrame(pktDPDReq, []byte("dpd-ping"))

	for {
		typ, payload, err := readFrame(br)
		if err != nil {
			return
		}
		switch typ {
		case pktData:
			srvBridge.DeliverInbound(payload)
		case pktDPDResp:
			select {
			case gw.dpdEcho <- payload:
			default:
			}
		case pktDisconnect:
			return
		}
	}
}

func TestAnyConnectXMLAuthAndCSTPEndToEnd(t *testing.T) {
	gw := startMockGateway(t, "alice", "s3cr3t!", "Engineering")
	defer gw.close()

	opts := tunnel.DialOptions{
		Profile: config.VPNProfile{
			ID:            "ac-e2e",
			Name:          "Mock AC",
			Protocol:      config.ProtocolAnyConnect,
			Server:        gw.addr,
			AuthGroup:     "Engineering",
			Username:      "alice",
			Password:      "s3cr3t!",
			CACertPath:    gw.caPath,
			MTU:           1400,
			AutoReconnect: false,
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	client, err := NewDriver().Dial(ctx, opts)
	if err != nil {
		t.Fatalf("AnyConnect Dial: %v", err)
	}

	info := client.Info()
	if info.Protocol != config.ProtocolAnyConnect {
		t.Fatalf("protocol = %q, want %q", info.Protocol, config.ProtocolAnyConnect)
	}
	if info.LocalIP.String() != "10.88.0.2" {
		t.Fatalf("LocalIP = %v, want 10.88.0.2", info.LocalIP)
	}
	if len(info.DNS) != 1 || info.DNS[0].String() != "10.88.0.1" {
		t.Fatalf("DNS = %v, want [10.88.0.1]", info.DNS)
	}
	if len(info.Subnets) != 1 || info.Subnets[0].String() != "10.88.0.0/16" {
		t.Fatalf("Subnets = %v, want [10.88.0.0/16]", info.Subnets)
	}
	if len(info.DNSDomains) != 1 || info.DNSDomains[0] != "corp.test.internal" {
		t.Fatalf("DNSDomains = %v, want [corp.test.internal]", info.DNSDomains)
	}
	if !strings.HasPrefix(info.CipherSuite, "TLS ") {
		t.Fatalf("expected TLS cipher suite, got %q", info.CipherSuite)
	}
	if gw.gotGroup.Load() != "Engineering" || gw.gotUser.Load() != "alice" {
		t.Fatalf("unexpected auth fields seen by gateway: group=%v user=%v", gw.gotGroup.Load(), gw.gotUser.Load())
	}

	// Verify DPD echo.
	select {
	case got := <-gw.dpdEcho:
		if string(got) != "dpd-ping" {
			t.Fatalf("DPD echo = %q, want %q", string(got), "dpd-ping")
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for DPD response")
	}

	// Verify end-to-end HTTP request through the CSTP tunnel & gVisor netstack.
	httpClient := &http.Client{
		Transport: &http.Transport{
			DialContext: client.DialContext,
		},
		Timeout: 5 * time.Second,
	}
	resp, err := httpClient.Get("http://10.88.0.1/")
	if err != nil {
		t.Fatalf("HTTP GET through CSTP tunnel: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != "anyconnect-intranet-ok" {
		t.Fatalf("unexpected HTTP body: %q", string(body))
	}

	if err := client.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !gw.loggedOut.Load() {
		t.Fatalf("expected credential-based session to call logout endpoint on Close")
	}
}

func TestAnyConnectCookieDirectThroughManagerSOCKS5(t *testing.T) {
	gw := startMockGateway(t, "unused", "unused", "Default")
	defer gw.close()

	cfg := config.DefaultConfig()
	cfg.ListenAddr = "127.0.0.1:0"
	cfg.RoutingMode = config.RoutingModeVPNOnly
	cfg.Profiles = []config.VPNProfile{
		{
			ID:                 "ac-cookie",
			Name:               "Cookie AC",
			Protocol:           config.ProtocolAnyConnect,
			Server:             gw.addr,
			Cookie:             "webvpn=" + gw.token,
			InsecureSkipVerify: true,
			AutoReconnect:      false,
		},
	}
	cfg.ActiveProfileID = "ac-cookie"

	mgr, err := tunnel.NewManager(filepath.Join(t.TempDir(), "config.json"), cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Shutdown()

	if err := mgr.Connect(); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.Status().State == tunnel.StateConnected {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	st := mgr.Status()
	if st.State != tunnel.StateConnected {
		t.Fatalf("manager failed to connect: state=%q err=%q", st.State, st.LastError)
	}

	// Send a real HTTP GET through Vane's local SOCKS5 proxy into the CSTP tunnel.
	proxyAddr := st.Proxy.ListenAddr
	httpClient := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				return dialSOCKS5(proxyAddr, "10.88.0.1", 80)
			},
		},
		Timeout: 5 * time.Second,
	}
	resp, err := httpClient.Get("http://10.88.0.1/")
	if err != nil {
		t.Fatalf("HTTP GET via SOCKS5 -> AnyConnect: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != "anyconnect-intranet-ok" {
		t.Fatalf("unexpected SOCKS5 tunneled body: %q", string(body))
	}

	mgr.Disconnect()
	if gw.loggedOut.Load() {
		t.Fatalf("cookie-direct session must not call logout endpoint on Close")
	}
}

func dialSOCKS5(proxyAddr, ip string, port uint16) (net.Conn, error) {
	conn, err := net.DialTimeout("tcp", proxyAddr, 3*time.Second)
	if err != nil {
		return nil, err
	}
	// Greeting: SOCKS5, 1 method, no-auth
	if _, err := conn.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		_ = conn.Close()
		return nil, err
	}
	reply := make([]byte, 2)
	if _, err := io.ReadFull(conn, reply); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if reply[0] != 0x05 || reply[1] != 0x00 {
		_ = conn.Close()
		return nil, fmt.Errorf("unexpected SOCKS5 auth reply: %x", reply)
	}
	parsedIP := net.ParseIP(ip).To4()
	req := []byte{0x05, 0x01, 0x00, 0x01, parsedIP[0], parsedIP[1], parsedIP[2], parsedIP[3], byte(port >> 8), byte(port)}
	if _, err := conn.Write(req); err != nil {
		_ = conn.Close()
		return nil, err
	}
	respHdr := make([]byte, 10)
	if _, err := io.ReadFull(conn, respHdr); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if respHdr[1] != 0x00 {
		_ = conn.Close()
		return nil, fmt.Errorf("SOCKS5 connect failed with code %d", respHdr[1])
	}
	return conn, nil
}

func TestAnyConnectConnectedStateOnDisconnectAndReconnect(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create cert: %v", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	tlsCert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatalf("key pair: %v", err)
	}
	caPath := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caPath, certPEM, 0o600); err != nil {
		t.Fatalf("write ca cert: %v", err)
	}

	startServer := func(allowReconnect <-chan struct{}) (string, chan net.Conn, func()) {
		ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
			Certificates: []tls.Certificate{tlsCert},
			MinVersion:   tls.VersionTLS12,
		})
		if err != nil {
			t.Fatalf("tls listen: %v", err)
		}
		conns := make(chan net.Conn, 4)
		var count atomic.Int32
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				conn, aerr := ln.Accept()
				if aerr != nil {
					return
				}
				wg.Add(1)
				go func(c net.Conn) {
					defer wg.Done()
					defer func() { _ = c.Close() }()
					br := bufio.NewReaderSize(c, 16*1024)
					req, rerr := http.ReadRequest(br)
					if rerr != nil || req.Method != http.MethodConnect {
						return
					}
					attempt := count.Add(1)
					if attempt > 1 && allowReconnect != nil {
						<-allowReconnect
					}
					respHdr := strings.Join([]string{
						"HTTP/1.1 200 OK",
						"X-CSTP-Address: 10.77.0.2",
						"X-CSTP-Netmask: 255.255.255.0",
						"X-CSTP-DNS: 10.77.0.1",
						"X-CSTP-MTU: 1380",
						"X-CSTP-DPD: 30",
						"X-CSTP-Keepalive: 20",
						"\r\n",
					}, "\r\n")
					if _, werr := io.WriteString(c, respHdr); werr != nil {
						return
					}
					conns <- c
					for {
						if _, _, err := readFrame(br); err != nil {
							return
						}
					}
				}(conn)
			}
		}()
		return ln.Addr().String(), conns, func() {
			_ = ln.Close()
			wg.Wait()
		}
	}

	// Case 1: AutoReconnect disabled -> server drop transitions Connected() to false permanently.
	addr1, conns1, stop1 := startServer(nil)
	defer stop1()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c1, err := NewDriver().Dial(ctx, tunnel.DialOptions{
		Profile: config.VPNProfile{
			ID:            "ac-no-rec",
			Name:          "NoRec",
			Protocol:      config.ProtocolAnyConnect,
			Server:        addr1,
			Cookie:        "webvpn=tok1",
			CACertPath:    caPath,
			AutoReconnect: false,
		},
	})
	if err != nil {
		t.Fatalf("Dial c1: %v", err)
	}
	if !c1.Connected() {
		t.Fatalf("expected c1.Connected() = true right after Dial")
	}
	srvConn1 := <-conns1
	_ = srvConn1.Close()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && c1.Connected() {
		time.Sleep(15 * time.Millisecond)
	}
	if c1.Connected() {
		t.Fatalf("expected c1.Connected() = false after server closed tunnel")
	}
	_ = c1.Close()

	// Case 2: AutoReconnect enabled -> server drop shows Connected()=false during reconnect gap, then true after recovery.
	allowSecond := make(chan struct{})
	addr2, conns2, stop2 := startServer(allowSecond)
	defer stop2()
	c2, err := NewDriver().Dial(ctx, tunnel.DialOptions{
		Profile: config.VPNProfile{
			ID:            "ac-rec",
			Name:          "Rec",
			Protocol:      config.ProtocolAnyConnect,
			Server:        addr2,
			Cookie:        "webvpn=tok2",
			CACertPath:    caPath,
			AutoReconnect: true,
		},
	})
	if err != nil {
		t.Fatalf("Dial c2: %v", err)
	}
	defer func() { _ = c2.Close() }()
	if !c2.Connected() {
		t.Fatalf("expected c2.Connected() = true right after Dial")
	}
	srvConn2 := <-conns2
	_ = srvConn2.Close()
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && c2.Connected() {
		time.Sleep(15 * time.Millisecond)
	}
	if c2.Connected() {
		t.Fatalf("expected c2.Connected() = false during reconnect gap")
	}
	close(allowSecond)
	deadline = time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) && !c2.Connected() {
		time.Sleep(25 * time.Millisecond)
	}
	if !c2.Connected() {
		t.Fatalf("expected c2.Connected() = true after reconnect completed")
	}
	_ = c2.Close()
	if c2.Connected() {
		t.Fatalf("expected c2.Connected() = false after Close")
	}
}
