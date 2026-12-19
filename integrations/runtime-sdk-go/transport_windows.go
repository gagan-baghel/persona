//go:build windows

package runtimesdk

import (
	"context"
	"net"
	"os"
	"strings"
	"time"
)

// DefaultSocketPath returns the local personad runtime endpoint on Windows:
// PERSONA_RUNTIME_SOCKET if set, else the published named pipe in
// $PERSONA_HOME/runtime.pipe (or ~/.persona/runtime.pipe), falling back to
// runtime.sock in the same runtime home.
func DefaultSocketPath() string {
	if override := strings.TrimSpace(os.Getenv("PERSONA_RUNTIME_SOCKET")); override != "" {
		return override
	}
	dir := personaStateDir()
	if dir == "" {
		return "runtime.sock"
	}
	return defaultWindowsSocketPath(dir)
}

func dialDefault(ctx context.Context, addr string) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.HasPrefix(addr, `\\.\pipe\`) {
		f, err := os.OpenFile(addr, os.O_RDWR, 0)
		if err != nil {
			return nil, err
		}
		return &pipeConn{file: f, addr: pipeAddr(addr)}, nil
	}
	var d net.Dialer
	return d.DialContext(ctx, "unix", addr)
}

func socketExists(addr string) bool {
	if addr == "" {
		return false
	}
	if strings.HasPrefix(addr, `\\.\pipe\`) {
		return true
	}
	_, err := os.Stat(addr)
	return err == nil
}

type pipeAddr string

func (a pipeAddr) Network() string { return "pipe" }
func (a pipeAddr) String() string  { return string(a) }

type pipeConn struct {
	file *os.File
	addr pipeAddr
}

func (c *pipeConn) Read(b []byte) (int, error)         { return c.file.Read(b) }
func (c *pipeConn) Write(b []byte) (int, error)        { return c.file.Write(b) }
func (c *pipeConn) Close() error                       { return c.file.Close() }
func (c *pipeConn) LocalAddr() net.Addr                { return c.addr }
func (c *pipeConn) RemoteAddr() net.Addr               { return c.addr }
func (c *pipeConn) SetDeadline(t time.Time) error      { return c.file.SetDeadline(t) }
func (c *pipeConn) SetReadDeadline(t time.Time) error  { return c.file.SetReadDeadline(t) }
func (c *pipeConn) SetWriteDeadline(t time.Time) error { return c.file.SetWriteDeadline(t) }
