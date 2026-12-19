package voice

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/osproc"
)

// credential is the provider's Bearer credential: Key, the first line of KeyFile, or the first line KeyCommand
// prints (run for every conversation, so a credential renewed elsewhere is picked up). None is allowed.
//
// KeyCommand runs in a session of its own: at its 20 s limit the whole group is killed, not just sh. A process it
// leaves running that still holds its output (an agent it starts, cmd & echo token) is not waited for past
// keyCommandWaitDelay once the command has exited; without it Output read the pipe until that process ended, and the
// call start waited with it. Once the command has exited, what it left in its group is stopped too: the group is no
// longer the extension's, so nothing else would ever stop it, and the command runs for every conversation and list.
func (p *Provider) credential(ctx context.Context) (string, error) {
	switch {
	case p.Key != "":
		return p.Key, nil
	case p.KeyFile != "":
		raw, err := os.ReadFile(expandHome(p.KeyFile))
		if err != nil {
			return "", fmt.Errorf("%s: key_file: %w", p.ID, err)
		}
		return firstLine(raw), nil
	case p.KeyCommand != "":
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		var stderr bytes.Buffer
		cmd := exec.CommandContext(ctx, "sh", "-c", p.KeyCommand)
		if runtime.GOOS == "windows" {
			ps, err := osproc.PersonaPowerShell()
			if err != nil {
				return "", err
			}
			cmd = exec.CommandContext(ctx, ps, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", p.KeyCommand)
			cmd.Env = osproc.PowerShellEnvironment(ps, os.Environ())
		}
		cmd.Stderr = &stderr
		cmd.SysProcAttr = osproc.SessionGroupAttr()
		cmd.Cancel = func() error { return osproc.StopGroup(cmd.Process.Pid, true) }
		cmd.WaitDelay = keyCommandWaitDelay
		out, err := cmd.Output()
		if cmd.Process != nil && runtime.GOOS != "windows" {
			// The group outlives sh while a member is left; already empty is ESRCH. Not on Windows: there the stop is
			// taskkill /T by sh's pid, which is gone (and may be reused) once it has exited.
			_ = osproc.StopGroup(cmd.Process.Pid, true)
		}
		// ErrWaitDelay: the command exited 0 and only a process it left held the pipe; what it printed counts.
		if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
			return "", fmt.Errorf("%s: key_command: %v %s", p.ID, err, strings.TrimSpace(stderr.String()))
		}
		if key := firstLine(out); key != "" {
			return key, nil
		}
		return "", fmt.Errorf("%s: key_command printed nothing", p.ID)
	}
	return "", nil
}

// keyCommandWaitDelay is how long credential keeps reading KeyCommand's output after the command has exited.
const keyCommandWaitDelay = time.Second

func firstLine(b []byte) string {
	line, _, _ := strings.Cut(strings.TrimSpace(string(b)), "\n")
	return strings.TrimSpace(line)
}

// httpClient reaches the provider: directly, or through its SSH machine. GET /models, GET /voices and the session's
// WebSocket use it. One client per SSH machine: its lists reuse one `ssh -W` connection, closed after 90 s idle (a
// client per call left every list's ssh process open for good). An upgraded WebSocket is taken out of the pool.
func (p *Provider) httpClient() *http.Client {
	if p.SSH == "" {
		return directClient
	}
	target, err := normalizeSSHTarget(p.SSH)
	if err != nil {
		return &http.Client{Transport: &http.Transport{
			DialContext: sshDialer(p.SSH),
		}}
	}
	if c, ok := sshClients.Load(target); ok {
		return c.(*http.Client)
	}
	c, _ := sshClients.LoadOrStore(target, &http.Client{Transport: &http.Transport{
		DialContext:         sshDialer(target),
		TLSHandshakeTimeout: 15 * time.Second,
		IdleConnTimeout:     90 * time.Second,
	}})
	return c.(*http.Client)
}

// sshClients is, per SSH machine, the client that reaches providers through it.
var sshClients sync.Map

// directClient reaches providers without an SSH machine: HTTPS through dialTLS; plain HTTP, and HTTPS through a proxy
// set in the environment, as Go's default transport does. One shared pool.
var directClient = &http.Client{Transport: &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	DialContext:           (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
	DialTLSContext:        dialTLS,
	MaxIdleConns:          100,
	IdleConnTimeout:       90 * time.Second,
	ExpectContinueTimeout: time.Second,
}}

// How long one address of an upstream gets for TCP and the TLS handshake before the next is tried, and the last one
// (so a slow host with a single address is not cut short). Variables so tests can shorten them.
var (
	tlsAddrBudget = 4 * time.Second
	tlsLastBudget = 15 * time.Second
)

// lookupUpstream resolves an upstream's host to the addresses to dial (ip:port), in the resolver's order. A variable
// so tests can point a name at local listeners.
var lookupUpstream = func(ctx context.Context, host, port string) ([]string, error) {
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	addrs := make([]string, len(ips))
	for i, ip := range ips {
		addrs[i] = net.JoinHostPort(ip.Unmap().String(), port)
	}
	return addrs, nil
}

// upstreamRoots verifies upstream certificates: nil is the system's pool. Tests trust their own server.
var upstreamRoots *x509.CertPool

// lastGood is, per host:port, the address whose handshake last completed: tried first next time.
var lastGood sync.Map

// dialTLS opens a TLS connection to addr (host:port) address by address: the first whose TLS handshake completes in
// time wins (docs/lessons/voice.md "An address that accepts TCP but never answers TLS"). Go's dialer falls back only
// when TCP fails, and orders a ULA IPv6 address after IPv4: when the IPv4 address takes the connection but never
// answers TLS, a working IPv6 address was never tried. ALPN offers only http/1.1, which the WebSocket upgrade needs.
func dialTLS(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	addrs := []string{addr}
	if _, err := netip.ParseAddr(host); err != nil {
		if addrs, err = lookupUpstream(ctx, host, port); err != nil {
			return nil, err
		}
		if len(addrs) == 0 {
			return nil, fmt.Errorf("%s: no addresses", host)
		}
		if last, ok := lastGood.Load(addr); ok {
			addrs = moveFirst(addrs, last.(string))
		}
	}
	conf := &tls.Config{ServerName: host, NextProtos: []string{"http/1.1"}, RootCAs: upstreamRoots}
	failed := make([]string, 0, len(addrs))
	for i, a := range addrs {
		budget := tlsAddrBudget
		if i == len(addrs)-1 {
			budget = tlsLastBudget
		}
		conn, err := handshake(ctx, network, a, conf, budget)
		if err == nil {
			lastGood.Store(addr, a)
			return conn, nil
		}
		if ctx.Err() != nil {
			return nil, fmt.Errorf("TLS to %s: %w", addr, ctx.Err())
		}
		failed = append(failed, a+": "+err.Error())
	}
	lastGood.Delete(addr)
	return nil, fmt.Errorf("TLS to %s failed on every address: %s", addr, strings.Join(failed, "; "))
}

// handshake connects to addr and completes TLS within budget.
func handshake(ctx context.Context, network, addr string, conf *tls.Config, budget time.Duration) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	raw, err := (&net.Dialer{KeepAlive: 30 * time.Second}).DialContext(ctx, network, addr)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("no connection within %s", budget)
		}
		var op *net.OpError
		if errors.As(err, &op) {
			err = op.Err
		}
		return nil, err
	}
	conn := tls.Client(raw, conf)
	if err := conn.HandshakeContext(ctx); err != nil {
		_ = raw.Close()
		if ctx.Err() != nil {
			return nil, fmt.Errorf("no TLS handshake within %s", budget)
		}
		return nil, fmt.Errorf("TLS handshake: %w", err)
	}
	return conn, nil
}

// moveFirst returns addrs with a moved to the front, if it is there.
func moveFirst(addrs []string, a string) []string {
	i := slices.Index(addrs, a)
	if i <= 0 {
		return addrs
	}
	out := append([]string{a}, addrs[:i]...)
	return append(out, addrs[i+1:]...)
}

const sshForbiddenChars = "/`$;|&'\"\\()<>*?{}#~!^=,"

func hasForbiddenSSHChar(s string) bool {
	return !utf8.ValidString(s) || strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.In(r, unicode.Cf) || strings.ContainsRune(sshForbiddenChars, r)
	})
}

func validIPv6Literal(s string) bool {
	addr, err := netip.ParseAddr(s)
	if err != nil || !addr.Is6() {
		return false
	}
	z := addr.Zone()
	return !strings.HasPrefix(z, "-") && !strings.ContainsFunc(z, func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-')
	})
}

// normalizeSSHTarget validates target and strips surrounding brackets from bracketed IPv6 hosts so
// OpenSSH receives a resolvable positional destination (`::1` instead of `[::1]`). It rejects empty
// targets, leading '-' options, whitespace/control/format/shell metacharacters (including
// CVE-2023-51385 and ssh:// URIs), malformed user@host specs, unmatched brackets, and '%' outside
// valid IPv6 zone IDs.
func normalizeSSHTarget(target string) (string, error) {
	if target == "" {
		return "", errors.New("empty ssh target")
	}
	if hasForbiddenSSHChar(target) {
		return "", fmt.Errorf("invalid ssh target %q: contains forbidden character", target)
	}
	prefix, host := "", target
	if user, rest, hasAt := strings.Cut(target, "@"); hasAt {
		if user == "" || rest == "" || strings.ContainsRune(rest, '@') ||
			strings.HasPrefix(user, "-") || strings.ContainsAny(user, "%[]") {
			return "", fmt.Errorf("invalid ssh target %q: malformed user@host", target)
		}
		prefix, host = user+"@", rest
	}
	if strings.HasPrefix(host, "-") {
		return "", fmt.Errorf("invalid ssh target %q: must not start with '-'", target)
	}
	if strings.HasPrefix(host, "[") || strings.HasSuffix(host, "]") {
		if !strings.HasPrefix(host, "[") || !strings.HasSuffix(host, "]") {
			return "", fmt.Errorf("invalid ssh target %q: unmatched bracket", target)
		}
		inner := host[1 : len(host)-1]
		if !validIPv6Literal(inner) {
			return "", fmt.Errorf("invalid ssh target %q: invalid bracketed IPv6 host", target)
		}
		return prefix + inner, nil
	}
	if strings.ContainsAny(host, "[]") || (strings.ContainsRune(host, '%') && !validIPv6Literal(host)) {
		return "", fmt.Errorf("invalid ssh target %q: invalid host", target)
	}
	return target, nil
}

func validateSSHTarget(target string) error {
	_, err := normalizeSSHTarget(target)
	return err
}

// validateSSHForwardAddr validates the host:port passed to `ssh -W`.
func validateSSHForwardAddr(addr string) error {
	if addr == "" || strings.HasPrefix(addr, "-") || hasForbiddenSSHChar(addr) {
		return fmt.Errorf("invalid ssh forward address %q", addr)
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host == "" || strings.HasPrefix(host, "-") || strings.ContainsAny(host, "[]@") {
		return fmt.Errorf("invalid ssh forward address %q", addr)
	}
	if (strings.HasPrefix(addr, "[") || strings.ContainsRune(host, '%')) && !validIPv6Literal(host) {
		return fmt.Errorf("invalid ssh forward address %q", addr)
	}
	if p, err := strconv.ParseUint(port, 10, 16); err != nil || p == 0 || port[0] == '0' {
		return fmt.Errorf("invalid ssh forward address %q", addr)
	}
	return nil
}

// sshArgs validates addr and target and returns the argument vector for `ssh -W addr -- target`.
func sshArgs(addr, target string) ([]string, error) {
	if err := validateSSHForwardAddr(addr); err != nil {
		return nil, err
	}
	dest, err := normalizeSSHTarget(target)
	if err != nil {
		return nil, err
	}
	return []string{
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=10",
		"-o", "ServerAliveInterval=15",
		"-W", addr,
		"--", dest,
	}, nil
}

// sshDialer opens a connection to addr from another machine: `ssh -W addr -- target`, its stdio as the connection.
func sshDialer(target string) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(_ context.Context, _, addr string) (net.Conn, error) {
		args, err := sshArgs(addr, target)
		if err != nil {
			return nil, err
		}
		// Not tied to ctx: the connection outlives the dial. A failed ssh shows on the first read, with its stderr
		// (for TLS the server only talks after the client, so the dial cannot wait for a first byte).
		cmd := exec.Command("ssh", args...)
		cmd.SysProcAttr = osproc.SessionGroupAttr()
		cmd.WaitDelay = time.Second
		inR, inW, err := os.Pipe()
		if err != nil {
			return nil, err
		}
		outR, outW, err := os.Pipe()
		if err != nil {
			_ = inR.Close()
			_ = inW.Close()
			return nil, err
		}
		stderr := &tailBuffer{}
		cmd.Stdin = inR
		cmd.Stdout = outW
		cmd.Stderr = stderr
		if err := cmd.Start(); err != nil {
			_ = inR.Close()
			_ = inW.Close()
			_ = outR.Close()
			_ = outW.Close()
			return nil, fmt.Errorf("ssh %s: %w", target, err)
		}
		_ = inR.Close()
		_ = outW.Close()
		return &cmdConn{cmd: cmd, in: inW, out: outR, stderr: stderr, addr: addr}, nil
	}
}

// cmdConn is a net.Conn over a command's stdin and stdout.
type cmdConn struct {
	cmd    *exec.Cmd
	in     *os.File
	out    *os.File
	stderr *tailBuffer
	addr   string
	once   sync.Once
}

func (c *cmdConn) Read(b []byte) (int, error) {
	n, err := c.out.Read(b)
	if err == io.EOF && n == 0 {
		if msg := strings.TrimSpace(c.stderr.String()); msg != "" {
			return 0, fmt.Errorf("ssh: %s", msg)
		}
	}
	return n, err
}

func (c *cmdConn) Write(b []byte) (int, error) { return c.in.Write(b) }

func (c *cmdConn) Close() error {
	c.once.Do(func() {
		_ = c.in.Close()
		_ = c.out.Close()
		if c.cmd.Process != nil {
			pid := c.cmd.Process.Pid
			if osproc.StopGroup(pid, true) != nil {
				_ = c.cmd.Process.Kill()
			}
			_ = c.cmd.Wait()
			if runtime.GOOS != "windows" {
				osproc.SweepGroup(pid, 200*time.Millisecond)
			}
		}
	})
	return nil
}

func (c *cmdConn) LocalAddr() net.Addr  { return sshAddr("ssh") }
func (c *cmdConn) RemoteAddr() net.Addr { return sshAddr(c.addr) }

func (c *cmdConn) SetDeadline(t time.Time) error {
	return errors.Join(c.SetReadDeadline(t), c.SetWriteDeadline(t))
}

func (c *cmdConn) SetReadDeadline(t time.Time) error {
	return pipeDeadlineErr(c.out.SetReadDeadline(t))
}

func (c *cmdConn) SetWriteDeadline(t time.Time) error {
	return pipeDeadlineErr(c.in.SetWriteDeadline(t))
}

func pipeDeadlineErr(err error) error {
	if errors.Is(err, os.ErrNoDeadline) {
		return nil
	}
	return err
}

type sshAddr string

func (a sshAddr) Network() string { return "ssh" }
func (a sshAddr) String() string  { return string(a) }

// tailBuffer keeps the last 2 KB written to it.
type tailBuffer struct {
	mu sync.Mutex
	b  []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > 2048 {
		t.b = t.b[len(t.b)-2048:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.b)
}

var errNoProvider = errors.New("no such provider")

// errNoUpstream: no upstream is set up yet (Config.Setup says what is missing).
var errNoUpstream = errors.New("no realtime voice service is set up")
