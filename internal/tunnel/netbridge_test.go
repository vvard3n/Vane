package tunnel

import (
	"context"
	"io"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	tun2net "github.com/n0madic/go-tun2net"
)

func TestPacketBridgeLoopbackTCPAndReconfigure(t *testing.T) {
	var bridgeA, bridgeB atomic.Pointer[PacketBridge]

	cfgA := tun2net.TunConfig{
		LocalIP: netip.MustParseAddr("10.77.0.2"),
		Netmask: netip.MustParseAddr("255.255.255.0"),
		MTU:     1400,
	}
	cfgB := tun2net.TunConfig{
		LocalIP: netip.MustParseAddr("10.77.0.1"),
		Netmask: netip.MustParseAddr("255.255.255.0"),
		MTU:     1400,
	}

	bA, err := NewPacketBridge(cfgA, func(ctx context.Context, pkt []byte) error {
		if peer := bridgeB.Load(); peer != nil {
			cp := append([]byte(nil), pkt...)
			go peer.DeliverInbound(cp)
		}
		return nil
	}, nil)
	if err != nil {
		t.Fatalf("NewPacketBridge A: %v", err)
	}
	defer func() { _ = bA.Close() }()

	bB, err := NewPacketBridge(cfgB, func(ctx context.Context, pkt []byte) error {
		if peer := bridgeA.Load(); peer != nil {
			cp := append([]byte(nil), pkt...)
			go peer.DeliverInbound(cp)
		}
		return nil
	}, nil)
	if err != nil {
		t.Fatalf("NewPacketBridge B: %v", err)
	}
	defer func() { _ = bB.Close() }()

	bridgeA.Store(bA)
	bridgeB.Store(bB)

	reconfigCh := make(chan tun2net.TunConfig, 1)
	detach := bA.OnReconfigure(func(c tun2net.TunConfig) {
		reconfigCh <- c
	})
	defer detach()

	ln, err := bB.ListenTCP(netip.MustParseAddrPort("10.77.0.1:9001"))
	if err != nil {
		t.Fatalf("ListenTCP: %v", err)
	}
	defer func() { _ = ln.Close() }()

	go func() {
		conn, aerr := ln.Accept()
		if aerr != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = io.Copy(conn, conn)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, err := bA.DialContext(ctx, "tcp", "10.77.0.1:9001")
	if err != nil {
		t.Fatalf("DialContext: %v", err)
	}
	defer func() { _ = conn.Close() }()

	want := "hello-packet-bridge"
	if _, err := conn.Write([]byte(want)); err != nil {
		t.Fatalf("write: %v", err)
	}
	buf := make([]byte, len(want))
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(buf) != want {
		t.Fatalf("echo mismatch: got %q, want %q", string(buf), want)
	}

	// Verify Reconfigure fires registered hooks with updated config.
	nextCfg := cfgA
	nextCfg.MTU = 1360
	bA.Reconfigure(nextCfg)
	select {
	case got := <-reconfigCh:
		if got.MTU != 1360 {
			t.Fatalf("expected reconfigured MTU 1360, got %d", got.MTU)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for Reconfigure callback")
	}

	// Close must be idempotent and reject subsequent dials.
	if err := bA.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := bA.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, err := bA.DialContext(ctx, "tcp", "10.77.0.1:9001"); err == nil {
		t.Fatalf("expected error dialing closed bridge")
	}
}
