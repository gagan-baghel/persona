// Package proxyproto reads and writes TCP PROXY v1 and v2 headers and wraps trusted upstreams.
package proxyproto

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"slices"
	"strconv"
)

// Header is one parsed PROXY protocol header.
type Header struct {
	Version int // 1 or 2
	// Local marks a v2 health check originating at the proxy itself.
	Local bool
	// Addressless headers leave both endpoints invalid.
	Source, Destination netip.AddrPort
}

var (
	// ErrNoHeader: the connection does not start with a PROXY protocol header.
	ErrNoHeader = errors.New("proxyproto: no PROXY protocol header")
	// ErrMalformed: it starts like one but breaks the spec's syntax.
	ErrMalformed = errors.New("proxyproto: malformed PROXY protocol header")
	// ErrTooLong: longer than V1MaxLen or V2MaxPayload.
	ErrTooLong = errors.New("proxyproto: PROXY protocol header too long")
	// ErrUnsupported: a well-formed v2 header for something other than TCP (UDP, Unix sockets).
	ErrUnsupported = errors.New("proxyproto: unsupported PROXY protocol address family or transport")
)

const (
	// V1MaxLen is the spec's longest v1 line, CRLF included.
	V1MaxLen = 107
	// V2MaxPayload caps the combined address and TLV bytes.
	V2MaxPayload = 4096
)

var v2Signature = []byte("\r\n\r\n\x00\r\nQUIT\n")

// Read consumes one header and leaves application bytes in r.
func Read(r *bufio.Reader) (Header, error) {
	first, err := r.Peek(1)
	if err != nil {
		return Header{}, readErr(err)
	}
	switch first[0] {
	case 'P':
		return readV1(r)
	case v2Signature[0]:
		return readV2(r)
	}
	return Header{}, ErrNoHeader
}

// readErr says a header was cut short (EOF), keeping the cause (a deadline, a reset) for errors.Is.
func readErr(err error) error {
	if errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF
	}
	return fmt.Errorf("proxyproto: reading the header: %w", err)
}

func readV1(r *bufio.Reader) (Header, error) {
	// Inspect only buffered bytes so a complete short header never waits for payload.
	p, _ := r.Peek(min(r.Buffered(), V1MaxLen))
	if bytes.HasPrefix(p, []byte("PROXY ")) {
		if i := bytes.IndexByte(p, '\n'); i >= 0 {
			h, err := parseV1(p[:i+1])
			_, _ = r.Discard(i + 1)
			return h, err
		}
	}
	var line [V1MaxLen]byte
	for i := range line {
		b, err := r.ReadByte()
		if err != nil {
			return Header{}, readErr(err)
		}
		line[i] = b
		if i == 5 && string(line[:6]) != "PROXY " {
			return Header{}, ErrNoHeader
		}
		if b == '\n' {
			return parseV1(line[:i+1])
		}
	}
	return Header{}, ErrTooLong
}

func parseV1(line []byte) (Header, error) {
	if len(line) < 8 || line[len(line)-2] != '\r' {
		return Header{}, ErrMalformed
	}
	family, fields, _ := bytes.Cut(line[6:len(line)-2], []byte(" "))
	if string(family) == "UNKNOWN" {
		return Header{Version: 1}, nil
	}
	v4 := string(family) == "TCP4"
	if !v4 && string(family) != "TCP6" {
		return Header{}, ErrMalformed
	}
	src, fields, _ := bytes.Cut(fields, []byte(" "))
	dst, fields, _ := bytes.Cut(fields, []byte(" "))
	sport, dport, _ := bytes.Cut(fields, []byte(" "))
	s, d := textAddr(src, v4), textAddr(dst, v4)
	sp, ok1 := decimal(sport, 65535)
	dp, ok2 := decimal(dport, 65535)
	if !s.IsValid() || !d.IsValid() || !ok1 || !ok2 {
		return Header{}, ErrMalformed
	}
	return Header{Version: 1, Source: netip.AddrPortFrom(s, sp), Destination: netip.AddrPortFrom(d, dp)}, nil
}

func decimal(p []byte, maxValue int) (uint16, bool) {
	if len(p) == 0 || len(p) > 5 {
		return 0, false
	}
	n := 0
	for _, b := range p {
		d := b - '0'
		if d > 9 {
			return 0, false
		}
		n = n*10 + int(d)
	}
	return uint16(n), n <= maxValue
}

func textIPv4(p []byte) (a [4]byte, ok bool) {
	for i := range a {
		part, rest, dot := bytes.Cut(p, []byte("."))
		n, valid := decimal(part, 255)
		if !valid || len(part) > 1 && part[0] == '0' || dot != (i < 3) {
			return a, false
		}
		a[i], p = byte(n), rest
	}
	return a, true
}

func textAddr(p []byte, v4 bool) netip.Addr {
	if v4 {
		if a, ok := textIPv4(p); ok {
			return netip.AddrFrom4(a)
		}
		return netip.Addr{}
	}
	var a [16]byte
	used, gap := 0, -1
	if bytes.HasPrefix(p, []byte("::")) {
		gap, p = 0, p[2:]
	}
	for len(p) != 0 {
		word, rest, colon := bytes.Cut(p, []byte(":"))
		if len(word) > 4 { // An IPv4 tail occupies the last two words.
			v, ok := textIPv4(word)
			if !ok || colon || used > 12 {
				return netip.Addr{}
			}
			copy(a[used:], v[:])
			used += 4
		} else {
			n, err := strconv.ParseUint(string(word), 16, 16)
			if err != nil || used > 14 {
				return netip.Addr{}
			}
			binary.BigEndian.PutUint16(a[used:], uint16(n))
			used += 2
		}
		if colon && len(rest) == 0 {
			return netip.Addr{}
		}
		if len(rest) > 0 && rest[0] == ':' {
			if gap >= 0 {
				return netip.Addr{}
			}
			gap, rest = used, rest[1:]
		}
		p = rest
	}
	if gap >= 0 && used < len(a) {
		end := gap + len(a) - used
		copy(a[end:], a[gap:used])
		clear(a[gap:end])
	} else if gap >= 0 || used != len(a) {
		return netip.Addr{}
	}
	return netip.AddrFrom16(a)
}

// v2TupleSize validates the command and family independently of trailing TLVs.
func v2TupleSize(cmd, fam byte) (int, error) {
	switch {
	case cmd == 0x20:
		return 0, nil
	case cmd != 0x21:
		return 0, ErrMalformed
	case fam>>4 == 0:
		return 0, nil
	case fam == 0x11:
		return 12, nil
	case fam == 0x21:
		return 36, nil
	default:
		return 0, ErrUnsupported
	}
}

func readV2(r *bufio.Reader) (Header, error) {
	fixed, err := r.Peek(16) // bufio's minimum reader size
	if err != nil {
		mismatch := len(fixed) < len(v2Signature) && !bytes.HasPrefix(v2Signature, fixed)
		_, _ = r.Discard(len(fixed))
		if mismatch {
			return Header{}, ErrNoHeader
		}
		return Header{}, readErr(err)
	}
	signature := bytes.Equal(fixed[:12], v2Signature)
	cmd, fam, n := fixed[12], fixed[13], int(binary.BigEndian.Uint16(fixed[14:]))
	_, _ = r.Discard(16)
	if !signature {
		return Header{}, ErrNoHeader
	}
	if cmd>>4 != 2 {
		return Header{}, ErrMalformed
	}
	if n > V2MaxPayload {
		return Header{}, ErrTooLong
	}

	h := Header{Version: 2, Local: cmd == 0x20}
	need, verdict := v2TupleSize(cmd, fam)
	if n < need {
		need, verdict = 0, ErrMalformed
	}
	if need > 0 {
		var tuple []byte
		if need > r.Size() {
			// A tiny reader cannot hold the IPv6 tuple in one Peek.
			var scratch [36]byte
			for off := 0; off < need; {
				part, err := r.Peek(min(r.Size(), need-off))
				off += copy(scratch[off:], part)
				_, _ = r.Discard(len(part))
				if err != nil {
					return Header{}, readErr(err)
				}
			}
			tuple, n = scratch[:need], n-need
		} else if tuple, err = r.Peek(need); err != nil {
			_, _ = r.Discard(len(tuple))
			return Header{}, readErr(err)
		}
		width := (need - 4) / 2
		s, _ := netip.AddrFromSlice(tuple[:width])
		d, _ := netip.AddrFromSlice(tuple[width : 2*width])
		h.Source = netip.AddrPortFrom(s, binary.BigEndian.Uint16(tuple[need-4:]))
		h.Destination = netip.AddrPortFrom(d, binary.BigEndian.Uint16(tuple[need-2:]))
	}
	// Starting Discard on an empty reader can refill before observing a saved error.
	if n > 0 && r.Buffered() == 0 {
		if _, err := r.Peek(1); err != nil {
			return Header{}, readErr(err)
		}
	}
	if _, err := r.Discard(n); err != nil {
		return Header{}, readErr(err)
	}
	if verdict != nil {
		return Header{}, verdict
	}
	return h, nil
}

// AppendV1 appends a TCP4 or TCP6 header, or UNKNOWN for an addressless connection.
func AppendV1(b []byte, src, dst netip.AddrPort) []byte {
	if !src.IsValid() || !dst.IsValid() {
		return append(b, "PROXY UNKNOWN\r\n"...)
	}
	if len(b) == cap(b) {
		b = slices.Grow(b, V1MaxLen)
	}
	s, d := src.Addr().Unmap(), dst.Addr().Unmap()
	if s.Is4() && d.Is4() {
		b = append(b, "PROXY TCP4 "...)
	} else {
		b = append(b, "PROXY TCP6 "...)
		s, d = netip.AddrFrom16(s.As16()), netip.AddrFrom16(d.As16())
	}
	b = d.AppendTo(append(s.AppendTo(b), ' '))
	b = strconv.AppendUint(append(b, ' '), uint64(src.Port()), 10)
	b = strconv.AppendUint(append(b, ' '), uint64(dst.Port()), 10)
	return append(b, '\r', '\n')
}

// AppendV2 appends a v2 TCP header, using LOCAL when either address is invalid.
func AppendV2(b []byte, src, dst netip.AddrPort) []byte {
	if !src.IsValid() || !dst.IsValid() {
		b = append(slices.Grow(b, 16), v2Signature...)
		return append(b, 0x20, 0, 0, 0)
	}
	s, d := src.Addr().Unmap(), dst.Addr().Unmap()
	if s.Is4() && d.Is4() {
		b = append(slices.Grow(b, 28), v2Signature...)
		b = append(b, 0x21, 0x11, 0, 12)
		a, z := s.As4(), d.As4()
		b = append(append(b, a[:]...), z[:]...)
	} else {
		b = append(slices.Grow(b, 52), v2Signature...)
		b = append(b, 0x21, 0x21, 0, 36)
		a, z := s.As16(), d.As16()
		b = append(append(b, a[:]...), z[:]...)
	}
	b = binary.BigEndian.AppendUint16(b, src.Port())
	return binary.BigEndian.AppendUint16(b, dst.Port())
}

// StripLeading removes one optional PROXY header and distinguishes incomplete prefixes from malformed ones.
func StripLeading(sent []byte) ([]byte, bool) {
	if bytes.HasPrefix(sent, []byte("PROXY ")) {
		n := bytes.IndexByte(sent[:min(len(sent), V1MaxLen)], '\n')
		if n < 0 {
			return nil, len(sent) < V1MaxLen
		}
		if _, err := parseV1(sent[:n+1]); err != nil {
			return nil, false
		}
		return sent[n+1:], true
	}
	// Leading CRLFs alone are also legal ahead of HTTP. Require the NUL.
	if len(sent) >= 5 && len(sent) < 12 && bytes.HasPrefix(v2Signature, sent) {
		return nil, true
	}
	if !bytes.HasPrefix(sent, v2Signature) {
		return sent, true
	}
	if len(sent) < 16 {
		return nil, true
	}
	need, err := v2TupleSize(sent[12], sent[13])
	n := int(binary.BigEndian.Uint16(sent[14:16]))
	if err != nil || n < need || n > V2MaxPayload {
		return nil, false
	}
	if len(sent) < 16+n {
		return nil, true
	}
	return sent[16+n:], true
}

// ReplayPayload is the original name for StripLeading.
func ReplayPayload(sent []byte) ([]byte, bool) { return StripLeading(sent) }
