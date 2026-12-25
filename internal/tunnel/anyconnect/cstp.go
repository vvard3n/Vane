package anyconnect

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"strconv"
	"strings"
)

const (
	// CSTP 8-byte STF frame header: {'S','T','F',0x01,lenHi,lenLo,pktType,0x00}
	cstpHeaderLen = 8
	cstpMaxFrame  = 65535

	pktData       byte = 0x00
	pktDPDReq     byte = 0x03
	pktDPDResp    byte = 0x04
	pktDisconnect byte = 0x05
	pktKeepalive  byte = 0x07
	pktCompressed byte = 0x08
	pktTerminate  byte = 0x09
)

var cstpMagic = [4]byte{'S', 'T', 'F', 0x01}

// readFrame reads a single CSTP STF-framed packet from r.
// The returned payload slice is freshly allocated for safe handoff to goroutines.
func readFrame(r io.Reader) (byte, []byte, error) {
	var hdr [cstpHeaderLen]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	if hdr[0] != cstpMagic[0] || hdr[1] != cstpMagic[1] || hdr[2] != cstpMagic[2] || hdr[3] != cstpMagic[3] {
		return 0, nil, fmt.Errorf("cstp: invalid frame magic %x", hdr[:4])
	}
	length := int(binary.BigEndian.Uint16(hdr[4:6]))
	if length > cstpMaxFrame {
		return 0, nil, fmt.Errorf("cstp: frame length %d exceeds max %d", length, cstpMaxFrame)
	}
	pktType := hdr[6]
	if length == 0 {
		return pktType, nil, nil
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}
	return pktType, payload, nil
}

// writeFrame writes a single CSTP STF-framed packet to w in one contiguous write.
func writeFrame(w io.Writer, pktType byte, payload []byte) error {
	if len(payload) > cstpMaxFrame {
		return errors.New("cstp: payload exceeds maximum frame size")
	}
	frame := make([]byte, cstpHeaderLen+len(payload))
	copy(frame[:4], cstpMagic[:])
	binary.BigEndian.PutUint16(frame[4:6], uint16(len(payload)))
	frame[6] = pktType
	frame[7] = 0x00
	if len(payload) > 0 {
		copy(frame[cstpHeaderLen:], payload)
	}
	_, err := w.Write(frame)
	return err
}

// parseCSTPSubnet parses X-CSTP-Split-Include(-IP6) header values.
// Supports both CIDR notation ("10.0.0.0/8", "fd00::/48") and IP/netmask ("10.0.0.0/255.0.0.0").
func parseCSTPSubnet(s string) (netip.Prefix, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return netip.Prefix{}, false
	}
	if pfx, err := netip.ParsePrefix(s); err == nil {
		return pfx.Masked(), true
	}
	ipStr, maskStr, ok := strings.Cut(s, "/")
	if !ok {
		return netip.Prefix{}, false
	}
	ip, err := netip.ParseAddr(strings.TrimSpace(ipStr))
	if err != nil {
		return netip.Prefix{}, false
	}
	ip = ip.Unmap()
	maskStr = strings.TrimSpace(maskStr)

	// Try numeric prefix length explicitly (defensive for whitespace around '/').
	if bits, nerr := strconv.Atoi(maskStr); nerr == nil {
		pfx, perr := ip.Prefix(bits)
		if perr == nil {
			return pfx.Masked(), true
		}
		return netip.Prefix{}, false
	}

	// Dotted netmask (IPv4 only).
	maskAddr, err := netip.ParseAddr(maskStr)
	if err != nil || !ip.Is4() || !maskAddr.Unmap().Is4() {
		return netip.Prefix{}, false
	}
	mb := maskAddr.Unmap().As4()
	ones, valid := contiguousMaskOnes(mb)
	if !valid {
		return netip.Prefix{}, false
	}
	pfx, err := ip.Prefix(ones)
	if err != nil {
		return netip.Prefix{}, false
	}
	return pfx.Masked(), true
}

func contiguousMaskOnes(b [4]byte) (int, bool) {
	v := binary.BigEndian.Uint32(b[:])
	ones := 0
	seenZero := false
	for i := 31; i >= 0; i-- {
		bit := (v >> uint(i)) & 1
		if bit == 1 {
			if seenZero {
				return 0, false
			}
			ones++
		} else {
			seenZero = true
		}
	}
	return ones, true
}
