package nodecmd

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/nodeproto"
)

// RFC 1928 SOCKS5 protocol constants.
const (
	socks5Version          = 0x05
	socks5AuthNone         = 0x00
	socks5AuthNoAcceptable = 0xFF
	socks5CmdConnect       = 0x01
	socks5AtypIPv4         = 0x01
	socks5AtypDomain       = 0x03
	socks5AtypIPv6         = 0x04

	socks5RepSucceeded       = 0x00
	socks5RepGeneralFailure  = 0x01
	socks5RepNotAllowed      = 0x02
	socks5RepHostUnreachable = 0x04
	socks5RepConnRefused     = 0x05
	socks5RepCmdNotSupported = 0x07
	socks5RepAddrNotSupp     = 0x08
)

const socks5HandshakeTimeout = 10 * time.Second

// parsePersonaDomain validates a SOCKS5 destination domain name: it must be <machine_id>.persona with a single label
// made of ASCII letters, digits, '-' or '_' (case-insensitive). Returns the lower-cased machine id.
func parsePersonaDomain(domain string) (nodeproto.NetMachineID, bool) {
	lower := strings.ToLower(domain)
	label, ok := strings.CutSuffix(lower, ".persona")
	if !ok || !isValidPersonaLabel(label) {
		return "", false
	}
	return nodeproto.NetMachineID(label), true
}

func isValidPersonaLabel(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// socksReplyForNetCode maps a manager/node refusal code to its RFC 1928 SOCKS5 reply byte.
func socksReplyForNetCode(code nodeproto.NetCode) byte {
	switch code {
	case nodeproto.NetCodeNotExposed,
		nodeproto.NetCodeWork, // no longer produced (#18462); an older manager may still send it
		nodeproto.NetCodePending,
		nodeproto.NetCodeSameComputer,
		nodeproto.NetCodeLimit,
		nodeproto.NetCodeBadRequest:
		return socks5RepNotAllowed
	case nodeproto.NetCodeOffline,
		nodeproto.NetCodeUnknownMachine:
		return socks5RepHostUnreachable
	case nodeproto.NetCodePortClosed:
		return socks5RepConnRefused
	default:
		return socks5RepGeneralFailure
	}
}

func writeSOCKS5Reply(w io.Writer, rep byte) error {
	reply := [10]byte{socks5Version, rep, 0x00, socks5AtypIPv4, 0, 0, 0, 0, 0, 0}
	_, err := w.Write(reply[:])
	return err
}

// handleSOCKSConn serves one accepted connection on `net socks`: verifies the peer belongs to the same OS user,
// completes the RFC 1928 no-auth CONNECT handshake for <machine_id>.persona:<port>, opens a tunnel through node.sock,
// and pumps bytes both ways with half-close.
func handleSOCKSConn(ctx context.Context, env netEnv, logf func(string, ...any), client net.Conn) {
	defer client.Close()
	stopClose := context.AfterFunc(ctx, func() { _ = client.Close() })
	defer stopClose()
	if err := env.checkSameUser(ctx, client); err != nil {
		logf("%s net socks: refused connection from %s: %v\n", env.prog, client.RemoteAddr(), err)
		return
	}
	_ = client.SetDeadline(time.Now().Add(socks5HandshakeTimeout))

	// 1. Method selection greeting: VER, NMETHODS, METHODS[NMETHODS].
	var hdr [2]byte
	if _, err := io.ReadFull(client, hdr[:]); err != nil {
		return
	}
	if hdr[0] != socks5Version {
		return
	}
	nMethods := int(hdr[1])
	if nMethods == 0 {
		_, _ = client.Write([]byte{socks5Version, socks5AuthNoAcceptable})
		return
	}
	methods := make([]byte, nMethods)
	if _, err := io.ReadFull(client, methods); err != nil {
		return
	}
	if !slices.Contains(methods, socks5AuthNone) {
		_, _ = client.Write([]byte{socks5Version, socks5AuthNoAcceptable})
		return
	}
	if _, err := client.Write([]byte{socks5Version, socks5AuthNone}); err != nil {
		return
	}

	// 2. Request: VER, CMD, RSV, ATYP, DST.ADDR, DST.PORT.
	var reqHdr [4]byte
	if _, err := io.ReadFull(client, reqHdr[:]); err != nil {
		return
	}
	ver, cmd, rsv, atyp := reqHdr[0], reqHdr[1], reqHdr[2], reqHdr[3]
	if ver != socks5Version {
		return
	}
	if rsv != 0x00 {
		_ = writeSOCKS5Reply(client, socks5RepGeneralFailure)
		return
	}

	// Drain the address and port for known ATYPs before replying so closing the connection never resets a reply
	// waiting in the client's receive buffer.
	var domain string
	var port int
	switch atyp {
	case socks5AtypIPv4:
		var buf [4 + 2]byte
		if _, err := io.ReadFull(client, buf[:]); err != nil {
			return
		}
	case socks5AtypIPv6:
		var buf [16 + 2]byte
		if _, err := io.ReadFull(client, buf[:]); err != nil {
			return
		}
	case socks5AtypDomain:
		var lenBuf [1]byte
		if _, err := io.ReadFull(client, lenBuf[:]); err != nil {
			return
		}
		buf := make([]byte, int(lenBuf[0])+2)
		if _, err := io.ReadFull(client, buf); err != nil {
			return
		}
		domain = string(buf[:lenBuf[0]])
		port = int(binary.BigEndian.Uint16(buf[lenBuf[0]:]))
	default:
		if cmd != socks5CmdConnect {
			_ = writeSOCKS5Reply(client, socks5RepCmdNotSupported)
		} else {
			_ = writeSOCKS5Reply(client, socks5RepAddrNotSupp)
		}
		return
	}

	if cmd != socks5CmdConnect {
		_ = writeSOCKS5Reply(client, socks5RepCmdNotSupported)
		return
	}
	if atyp != socks5AtypDomain {
		_ = writeSOCKS5Reply(client, socks5RepAddrNotSupp)
		return
	}
	machine, ok := parsePersonaDomain(domain)
	if !ok || port < 1 || port > 65535 {
		_ = writeSOCKS5Reply(client, socks5RepNotAllowed)
		return
	}

	// Clear handshake deadline before dialing node.sock (which has its own bounded timeout).
	_ = client.SetDeadline(time.Time{})

	tunnel, err := dialNetTunnel(ctx, env, nodeproto.NetSockRequest{
		Kind:    nodeproto.SockNetDial,
		Machine: machine,
		Port:    port,
		Via:     nodeproto.NetViaSOCKS,
	})
	if err != nil {
		_ = client.SetWriteDeadline(time.Now().Add(5 * time.Second))
		var re *netRefusalError
		if errors.As(err, &re) {
			_ = writeSOCKS5Reply(client, socksReplyForNetCode(re.failure.Code))
			logf("%s net socks: %s:%d: %s (%s)\n", env.prog, machine, port, re.failure.Message, re.failure.Code)
		} else {
			_ = writeSOCKS5Reply(client, socks5RepGeneralFailure)
			logf("%s net socks: %s:%d: %v\n", env.prog, machine, port, err)
		}
		return
	}
	defer tunnel.Close()

	_ = client.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if err := writeSOCKS5Reply(client, socks5RepSucceeded); err != nil {
		return
	}
	_ = client.SetDeadline(time.Time{})

	pumpHalfClose(ctx, client, tunnel)
}
