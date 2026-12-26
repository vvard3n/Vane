package proxy

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

type fakeRouter struct {
	vpnAddr    string
	directAddr string
	vpnHosts   map[string]bool
}

func (f *fakeRouter) Decide(host string) RouteDecision {
	if f.vpnHosts[host] {
		return RouteDecision{UseVPN: true, Via: "Corp-VPN", Reason: "test-vpn"}
	}
	return RouteDecision{UseVPN: false, Reason: "test-direct"}
}

func (f *fakeRouter) DialVPN(ctx context.Context, profileID, host, port string) (net.Conn, error) {
	return net.Dial("tcp", f.vpnAddr)
}

func (f *fakeRouter) DialDirect(ctx context.Context, host, port string) (net.Conn, error) {
	return net.Dial("tcp", f.directAddr)
}

func startEchoServer(t *testing.T, tag string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				br := bufio.NewReader(conn)
				req, err := http.ReadRequest(br)
				if err != nil {
					return
				}
				_ = req.Body.Close()
				_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: "+string(rune('0'+len(tag)))+"\r\nConnection: close\r\n\r\n"+tag)
			}(c)
		}
	}()
	return ln.Addr().String()
}

func TestMixedProxyHTTPAndSOCKS5Routing(t *testing.T) {
	vpnEcho := startEchoServer(t, "VPN")
	directEcho := startEchoServer(t, "DIR")

	router := &fakeRouter{
		vpnAddr:    vpnEcho,
		directAddr: directEcho,
		vpnHosts:   map[string]bool{"corp.internal": true},
	}

	srv := NewServer(router, nil)
	if err := srv.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer srv.Stop()

	proxyAddr := srv.Stats().ListenAddr

	// 1) Plain HTTP proxy test: corp.internal -> VPN, public.test -> DIR
	proxyURL, _ := url.Parse("http://" + proxyAddr)
	httpClient := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}

	resp, err := httpClient.Get("http://corp.internal/ping")
	if err != nil {
		t.Fatalf("HTTP VPN request failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "VPN" {
		t.Fatalf("expected VPN, got %q", string(body))
	}

	resp2, err := httpClient.Get("http://public.test/ping")
	if err != nil {
		t.Fatalf("HTTP Direct request failed: %v", err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	resp2.Body.Close()
	if string(body2) != "DIR" {
		t.Fatalf("expected DIR, got %q", string(body2))
	}

	// 2) SOCKS5 CONNECT test to corp.internal
	conn, err := net.Dial("tcp", proxyAddr)
	if err != nil {
		t.Fatalf("dial proxy: %v", err)
	}
	defer conn.Close()

	// Method negotiation: version 5, 1 method, no-auth
	_, _ = conn.Write([]byte{0x05, 0x01, 0x00})
	rep := make([]byte, 2)
	if _, err := io.ReadFull(conn, rep); err != nil || rep[0] != 0x05 || rep[1] != 0x00 {
		t.Fatalf("bad socks5 method reply: %v %v", rep, err)
	}
	// CONNECT corp.internal:80
	host := "corp.internal"
	req := append([]byte{0x05, 0x01, 0x00, 0x03, byte(len(host))}, []byte(host)...)
	req = append(req, 0x00, 0x50)
	_, _ = conn.Write(req)
	reply := make([]byte, 10)
	if _, err := io.ReadFull(conn, reply); err != nil || reply[1] != 0x00 {
		t.Fatalf("bad socks5 connect reply: %v %v", reply, err)
	}
	_, _ = io.WriteString(conn, "GET / HTTP/1.1\r\nHost: corp.internal\r\nConnection: close\r\n\r\n")
	raw, _ := io.ReadAll(conn)
	if !strings.HasSuffix(string(raw), "VPN") {
		t.Fatalf("expected SOCKS5 response ending with VPN, got %q", string(raw))
	}

	stats := srv.Stats()
	if stats.VPNConns != 2 || stats.DirectConns != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	byHost := make(map[string]DomainStat, len(stats.TopDomains))
	for _, ds := range stats.TopDomains {
		byHost[ds.Host] = ds
	}
	if ds, ok := byHost["corp.internal"]; !ok || ds.Route != "VPN" || ds.Via != "Corp-VPN" {
		t.Fatalf("expected corp.internal Via=Corp-VPN, got %+v (ok=%v)", ds, ok)
	}
	if ds, ok := byHost["public.test"]; !ok || ds.Route != "DIRECT" || ds.Via != "" {
		t.Fatalf("expected public.test DIRECT with empty Via, got %+v (ok=%v)", ds, ok)
	}
}
