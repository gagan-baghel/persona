package nodecmd

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/nwverse/persona/server/internal/acceptloop"
	"github.com/nwverse/persona/server/internal/clitext"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/node/netdiag"
	"github.com/nwverse/persona/server/internal/nodeclient"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/osproc"
)

const netUsageLines = `  personad net ls          list other personal computers and their exposed loopback ports (docs/operations/net.md)
  personad net expose [<port>...] [--remove <port>...]
                           show or change this computer's exposed loopback ports (~/.persona/net-expose.json)
  personad net ssh-proxy <machine>[.persona] [port]
                           tunnel stdio to a computer's loopback port (default 22; for ssh ProxyCommand)
  personad net forward <machine>:<port> --listen <addr>:<port>
                           forward a local loopback port (same OS user only) to a computer's loopback port
  personad net socks [--listen <addr>:<port>]
                           local SOCKS5 proxy (default 127.0.0.1:1080, same OS user only) for <machine>.persona:<port>
  personad net audit [--limit N]
                           list recent tunnel audit entries for this computer`

const defaultSOCKSListen = "127.0.0.1:1080"

// netEnv holds the runtime dependencies of `net` subcommands so tests can plug in a fake node.sock, temp data dir,
// and peer checker without global state.
type netEnv struct {
	prog          string
	stdin         io.Reader
	stdout        io.Writer
	stderr        io.Writer
	socketPath    func() string
	dataDir       func() (string, error)
	checkSameUser func(context.Context, net.Conn) error
	canCheckUser  bool
	dialTimeout   time.Duration
	onListen      func(net.Addr)
}

func defaultNetEnv(stdin io.Reader, stdout, stderr io.Writer) netEnv {
	return netEnv{
		prog:       CommandName(),
		stdin:      stdin,
		stdout:     stdout,
		stderr:     stderr,
		socketPath: nodeclient.SocketPath,
		dataDir: func() (string, error) {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", err
			}
			return identity.DataDir(home), nil
		},
		checkSameUser: checkSameUserPeer,
		canCheckUser:  sameUserCheckSupported,
		dialTimeout:   time.Duration(nodeproto.NetDialWaitSeconds+5) * time.Second,
	}
}

func formatNetUsage(prog string) string {
	return "usage:\n" + strings.ReplaceAll(netUsageLines, "personad ", prog+" ")
}

func netCommand(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return runNet(ctx, defaultNetEnv(stdin, stdout, stderr), args)
}

func runNet(ctx context.Context, env netEnv, args []string) int {
	if env.prog == "" {
		env.prog = "persona-node"
	}
	if env.dialTimeout <= 0 {
		env.dialTimeout = time.Duration(nodeproto.NetDialWaitSeconds+5) * time.Second
	}
	if len(args) == 0 {
		fmt.Fprintln(env.stderr, formatNetUsage(env.prog))
		return 2
	}
	if IsHelpArg(args[0]) || args[0] == "help" {
		fmt.Fprintln(env.stdout, formatNetUsage(env.prog))
		return 0
	}
	switch args[0] {
	case "ls":
		return runNetLs(ctx, env, args[1:])
	case "expose":
		return runNetExpose(ctx, env, args[1:])
	case "ssh-proxy":
		return runNetSSHProxy(ctx, env, args[1:])
	case "forward":
		return runNetForward(ctx, env, args[1:])
	case "socks":
		return runNetSOCKS(ctx, env, args[1:])
	case "audit":
		return runNetAudit(ctx, env, args[1:])
	default:
		fmt.Fprintf(env.stderr, "%s net: unknown subcommand %q\n%s\n", env.prog, args[0], formatNetUsage(env.prog))
		return 2
	}
}

// netRefusalError carries a NetFailure returned by the manager or node so the CLI prints the manager's message
// unchanged with its code.
type netRefusalError struct {
	failure nodeproto.NetFailure
}

func (e *netRefusalError) Error() string {
	if e.failure.Message == "" {
		return string(e.failure.Code)
	}
	if e.failure.Code == "" {
		return e.failure.Message
	}
	return fmt.Sprintf("%s (%s)", e.failure.Message, e.failure.Code)
}

func printNetError(stderr io.Writer, prog string, err error) {
	var re *netRefusalError
	if errors.As(err, &re) {
		fmt.Fprintf(stderr, "%s net: %s\n", prog, re.Error())
		return
	}
	fmt.Fprintf(stderr, "%s net: %v\n", prog, err)
}

// parseNetMachineArg normalizes a machine id argument: lower-cased, with a trailing ".persona" stripped.
func parseNetMachineArg(raw string) (nodeproto.NetMachineID, error) {
	s := strings.ToLower(raw)
	s = strings.TrimSuffix(s, ".persona")
	if s == "" || strings.ContainsAny(s, " \t\r\n/:") {
		return "", fmt.Errorf("invalid machine id %q", raw)
	}
	return nodeproto.NetMachineID(s), nil
}

func parseNetPort(raw string) (int, error) {
	p, err := strconv.Atoi(raw)
	if err != nil || p < 1 || p > 65535 {
		return 0, fmt.Errorf("invalid port %q (want 1-65535)", raw)
	}
	return p, nil
}

// --- node.sock client and tunnel pump -----------------------------------------------------------------------------

type writeCloserConn interface {
	CloseWrite() error
}

func closeWrite(c net.Conn) error {
	if wc, ok := c.(writeCloserConn); ok {
		return wc.CloseWrite()
	}
	return nil
}

// netTunnelConn wraps a unix socket after an OK reply to SockNetDial, reading through the buffered reader that
// consumed the reply line so any tunnel bytes pipelined right after the newline are never lost.
type netTunnelConn struct {
	conn net.Conn
	r    *bufio.Reader
}

func (t *netTunnelConn) Read(p []byte) (int, error)  { return t.r.Read(p) }
func (t *netTunnelConn) Write(p []byte) (int, error) { return t.conn.Write(p) }
func (t *netTunnelConn) Close() error                { return t.conn.Close() }
func (t *netTunnelConn) CloseWrite() error           { return closeWrite(t.conn) }

// dialNetSock opens node.sock, writes req as one JSON line, and reads one JSON reply line. On success it returns the
// raw reply, the open connection, and the bufio.Reader positioned right after the reply's newline.
func dialNetSock(ctx context.Context, env netEnv, req nodeproto.NetSockRequest) (nodeproto.NetSockReply, *netTunnelConn, error) {
	dialCtx, cancel := context.WithTimeout(ctx, env.dialTimeout)
	defer cancel()
	var d net.Dialer
	c, err := d.DialContext(dialCtx, "unix", env.socketPath())
	if err != nil {
		return nodeproto.NetSockReply{}, nil, fmt.Errorf("%w: %v", nodeclient.ErrNoNode, err)
	}
	stopCancel := context.AfterFunc(dialCtx, func() { _ = c.Close() })
	if dl, ok := dialCtx.Deadline(); ok {
		_ = c.SetDeadline(dl)
	}
	fail := func(err error) (nodeproto.NetSockReply, *netTunnelConn, error) {
		stopCancel()
		_ = c.Close()
		return nodeproto.NetSockReply{}, nil, err
	}
	b, err := json.Marshal(req)
	if err != nil {
		return fail(err)
	}
	if _, err := c.Write(append(b, '\n')); err != nil {
		return fail(err)
	}
	br := bufio.NewReader(c)
	line, err := br.ReadBytes('\n')
	if err != nil {
		return fail(fmt.Errorf("node closed connection: %w", err))
	}
	var away struct {
		Away bool `json:"away"`
	}
	if json.Unmarshal(line, &away) == nil && away.Away {
		return fail(fmt.Errorf("%w: the node's manager is away", nodeclient.ErrNoNode))
	}
	var rep nodeproto.NetSockReply
	if err := json.Unmarshal(line, &rep); err != nil {
		return fail(fmt.Errorf("invalid reply from local node: %w", err))
	}
	if !rep.OK {
		f := nodeproto.NetFailure{Code: nodeproto.NetCodeFailed, Message: "request refused"}
		if rep.Error != nil {
			f = *rep.Error
		}
		return fail(&netRefusalError{failure: f})
	}
	stopCancel()
	_ = c.SetDeadline(time.Time{})
	return rep, &netTunnelConn{conn: c, r: br}, nil
}

func callNetNode(ctx context.Context, env netEnv, req nodeproto.NetSockRequest) (nodeproto.NetSockReply, error) {
	rep, tunnel, err := dialNetSock(ctx, env, req)
	if tunnel != nil {
		_ = tunnel.Close()
	}
	return rep, err
}

func dialNetTunnel(ctx context.Context, env netEnv, req nodeproto.NetSockRequest) (*netTunnelConn, error) {
	_, tunnel, err := dialNetSock(ctx, env, req)
	return tunnel, err
}

// pumpHalfClose copies bytes both ways between client and tunnel, propagating each side's EOF with CloseWrite so
// half-closed protocols (ssh, HTTP) finish draining the other direction cleanly.
func pumpHalfClose(ctx context.Context, client net.Conn, tunnel *netTunnelConn) {
	stopCancel := context.AfterFunc(ctx, func() {
		_ = client.Close()
		_ = tunnel.Close()
	})
	defer stopCancel()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if _, err := io.Copy(tunnel, client); err != nil {
			_ = tunnel.Close()
			return
		}
		_ = tunnel.CloseWrite()
	}()
	go func() {
		defer wg.Done()
		if _, err := io.Copy(client, tunnel); err != nil {
			_ = client.Close()
			return
		}
		_ = closeWrite(client)
	}()
	wg.Wait()
}

// --- net ls -------------------------------------------------------------------------------------------------------

func runNetLs(ctx context.Context, env netEnv, args []string) int {
	if len(args) == 1 && IsHelpArg(args[0]) {
		fmt.Fprintf(env.stdout, "usage: %s net ls\n", env.prog)
		return 0
	}
	if len(args) > 0 {
		fmt.Fprintf(env.stderr, "%s net ls: unexpected argument %q\nusage: %s net ls\n", env.prog, args[0], env.prog)
		return 2
	}
	rep, err := callNetNode(ctx, env, nodeproto.NetSockRequest{Kind: nodeproto.SockNetList})
	if err != nil {
		printNetError(env.stderr, env.prog, err)
		return 1
	}
	if rep.List == nil {
		fmt.Fprintf(env.stderr, "%s net: local node returned no computer list\n", env.prog)
		return 1
	}
	w := tabwriter.NewWriter(env.stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tNAME\tONLINE\tPORTS")
	for _, c := range rep.List.Computers {
		name := clitext.Inert(c.Name)
		if name == "" {
			name = "-"
		}
		online := "no"
		if c.Online {
			online = "yes"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", c.ID, name, online, formatNetPorts(c.Ports))
	}
	_ = w.Flush()
	return 0
}

func formatNetPorts(ports []int) string {
	if len(ports) == 0 {
		return "-"
	}
	parts := make([]string, len(ports))
	for i, p := range ports {
		parts[i] = strconv.Itoa(p)
	}
	return strings.Join(parts, ",")
}

// --- net expose ---------------------------------------------------------------------------------------------------

func parseNetExposeArgs(args []string) (adds, removes []int, help bool, err error) {
	removing := false
	needRemovePort := false
	for _, a := range args {
		if IsHelpArg(a) {
			return nil, nil, true, nil
		}
		if a == "--remove" {
			if needRemovePort {
				return nil, nil, false, errors.New("--remove requires at least one port")
			}
			removing = true
			needRemovePort = true
			continue
		}
		if val, ok := strings.CutPrefix(a, "--remove="); ok {
			if needRemovePort {
				return nil, nil, false, errors.New("--remove requires at least one port")
			}
			p, err := parseNetPort(val)
			if err != nil {
				return nil, nil, false, err
			}
			removes = append(removes, p)
			continue
		}
		if strings.HasPrefix(a, "-") {
			return nil, nil, false, fmt.Errorf("unknown flag %q", a)
		}
		p, err := parseNetPort(a)
		if err != nil {
			return nil, nil, false, err
		}
		if removing {
			removes = append(removes, p)
			needRemovePort = false
		} else {
			adds = append(adds, p)
		}
	}
	if needRemovePort {
		return nil, nil, false, errors.New("--remove requires at least one port")
	}
	return adds, removes, false, nil
}

func runNetExpose(ctx context.Context, env netEnv, args []string) int {
	adds, removes, help, err := parseNetExposeArgs(args)
	if help {
		fmt.Fprintf(env.stdout, "usage: %s net expose [<port>...] [--remove <port>...]\n", env.prog)
		return 0
	}
	if err != nil {
		fmt.Fprintf(env.stderr, "%s net expose: %v\nusage: %s net expose [<port>...] [--remove <port>...]\n", env.prog, err, env.prog)
		return 2
	}
	dir, err := env.dataDir()
	if err != nil {
		printNetError(env.stderr, env.prog, err)
		return 1
	}
	path := netdiag.NetExposePath(dir)
	ports, err := netdiag.LoadNetExpose(path)
	if err != nil {
		printNetError(env.stderr, env.prog, err)
		return 1
	}
	if len(adds) == 0 && len(removes) == 0 {
		printExposedPorts(env.stdout, ports)
		return 0
	}
	next := slices.Concat(ports, adds)
	if len(removes) > 0 {
		next = slices.DeleteFunc(next, func(p int) bool { return slices.Contains(removes, p) })
	}
	next, err = netdiag.NormalizeNetPorts(next)
	if err != nil {
		printNetError(env.stderr, env.prog, err)
		return 1
	}
	if err := netdiag.SaveNetExpose(path, next); err != nil {
		printNetError(env.stderr, env.prog, err)
		return 1
	}
	rep, err := callNetNode(ctx, env, nodeproto.NetSockRequest{Kind: nodeproto.SockNetExpose})
	if err != nil {
		if errors.Is(err, nodeclient.ErrNoNode) {
			fmt.Fprintf(env.stderr, "%s net expose: saved %s; no local node answered, so the node will read it when it starts\n", env.prog, path)
			printExposedPorts(env.stdout, next)
			return 0
		}
		printNetError(env.stderr, env.prog, err)
		return 1
	}
	if rep.Exposed != nil {
		next = rep.Exposed.Ports
	}
	printExposedPorts(env.stdout, next)
	return 0
}

func printExposedPorts(w io.Writer, ports []int) {
	if len(ports) == 0 {
		fmt.Fprintln(w, "no ports exposed")
		return
	}
	for _, p := range ports {
		fmt.Fprintln(w, p)
	}
}

// --- net ssh-proxy ------------------------------------------------------------------------------------------------

func parseNetSSHProxyArgs(args []string) (machine nodeproto.NetMachineID, port int, help bool, err error) {
	if len(args) == 1 && IsHelpArg(args[0]) {
		return "", 0, true, nil
	}
	if len(args) < 1 || len(args) > 2 {
		return "", 0, false, errors.New("expected <machine>[.persona] [port]")
	}
	if strings.HasPrefix(args[0], "-") {
		return "", 0, false, fmt.Errorf("unknown flag %q", args[0])
	}
	machine, err = parseNetMachineArg(args[0])
	if err != nil {
		return "", 0, false, err
	}
	port = 22
	if len(args) == 2 {
		port, err = parseNetPort(args[1])
		if err != nil {
			return "", 0, false, err
		}
	}
	return machine, port, false, nil
}

func runNetSSHProxy(ctx context.Context, env netEnv, args []string) int {
	machine, port, help, err := parseNetSSHProxyArgs(args)
	if help {
		fmt.Fprintf(env.stdout, "usage: %s net ssh-proxy <machine>[.persona] [port]\n", env.prog)
		return 0
	}
	if err != nil {
		fmt.Fprintf(env.stderr, "%s net ssh-proxy: %v\nusage: %s net ssh-proxy <machine>[.persona] [port]\n", env.prog, err, env.prog)
		return 2
	}
	tunnel, err := dialNetTunnel(ctx, env, nodeproto.NetSockRequest{
		Kind:    nodeproto.SockNetDial,
		Machine: machine,
		Port:    port,
		Via:     nodeproto.NetViaSSHProxy,
	})
	if err != nil {
		printNetError(env.stderr, env.prog, err)
		return 1
	}
	defer tunnel.Close()

	stopCancel := context.AfterFunc(ctx, func() { _ = tunnel.Close() })
	defer stopCancel()

	// Copy stdin -> tunnel in the background; stdin EOF half-closes only our write direction so the remote server's
	// remaining output finishes arriving on stdout. When the tunnel's read direction ends, flush stdout and exit 0
	// without waiting on a still-open stdin.
	go func() {
		_, _ = io.Copy(tunnel, env.stdin)
		_ = tunnel.CloseWrite()
	}()
	_, copyErr := io.Copy(env.stdout, tunnel)
	if f, ok := env.stdout.(interface{ Flush() error }); ok {
		_ = f.Flush()
	}
	if copyErr != nil && ctx.Err() == nil {
		printNetError(env.stderr, env.prog, copyErr)
		return 1
	}
	return 0
}

// --- net forward --------------------------------------------------------------------------------------------------

func parseNetForwardArgs(args []string) (machine nodeproto.NetMachineID, port int, listenNet, listenAddr string, help bool, err error) {
	var target string
	var listenRaw string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if IsHelpArg(a) {
			return "", 0, "", "", true, nil
		}
		if a == "--listen" {
			if listenRaw != "" {
				return "", 0, "", "", false, errors.New("--listen given more than once")
			}
			if i+1 >= len(args) {
				return "", 0, "", "", false, errors.New("--listen requires <addr>:<port>")
			}
			i++
			listenRaw = args[i]
			continue
		}
		if val, ok := strings.CutPrefix(a, "--listen="); ok {
			if listenRaw != "" {
				return "", 0, "", "", false, errors.New("--listen given more than once")
			}
			listenRaw = val
			continue
		}
		if strings.HasPrefix(a, "-") {
			return "", 0, "", "", false, fmt.Errorf("unknown flag %q", a)
		}
		if target != "" {
			return "", 0, "", "", false, fmt.Errorf("unexpected argument %q", a)
		}
		target = a
	}
	if target == "" {
		return "", 0, "", "", false, errors.New("missing <machine>:<port>")
	}
	if listenRaw == "" {
		return "", 0, "", "", false, errors.New("--listen is required")
	}
	host, portStr, err := net.SplitHostPort(target)
	if err != nil {
		return "", 0, "", "", false, fmt.Errorf("invalid target %q (want <machine>:<port>)", target)
	}
	machine, err = parseNetMachineArg(host)
	if err != nil {
		return "", 0, "", "", false, err
	}
	port, err = parseNetPort(portStr)
	if err != nil {
		return "", 0, "", "", false, err
	}
	listenNet, listenAddr, err = parseLoopbackListenAddr(listenRaw)
	if err != nil {
		return "", 0, "", "", false, err
	}
	return machine, port, listenNet, listenAddr, false, nil
}

func runNetForward(ctx context.Context, env netEnv, args []string) int {
	machine, port, listenNet, listenAddr, help, err := parseNetForwardArgs(args)
	if help {
		fmt.Fprintf(env.stdout, "usage: %s net forward <machine>:<port> --listen <addr>:<port>\n", env.prog)
		return 0
	}
	if err != nil {
		fmt.Fprintf(env.stderr, "%s net forward: %v\nusage: %s net forward <machine>:<port> --listen <addr>:<port>\n", env.prog, err, env.prog)
		return 2
	}
	if !env.canCheckUser {
		fmt.Fprintf(env.stderr, "%s net forward: local listeners require same-user socket verification, which is supported only on Linux and macOS (not %s); use ssh-proxy instead\n", env.prog, runtime.GOOS)
		return 1
	}
	ln, err := osproc.Listen(listenNet, listenAddr)
	if err != nil {
		printNetError(env.stderr, env.prog, err)
		return 1
	}
	defer ln.Close()
	if env.onListen != nil {
		env.onListen(ln.Addr())
	}

	var logMu sync.Mutex
	logf := func(format string, a ...any) {
		logMu.Lock()
		defer logMu.Unlock()
		fmt.Fprintf(env.stderr, format, a...)
	}
	logf("%s net forward: listening on %s -> %s:%d\n", env.prog, ln.Addr(), machine, port)

	stopClose := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer stopClose()

	var wg sync.WaitGroup
	acceptloop.Run(ctx, ln, func(format string, a ...any) {
		logf("%s net forward: "+format+"\n", append([]any{env.prog}, a...)...)
	}, func(c net.Conn) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			handleForwardConn(ctx, env, logf, c, machine, port)
		}()
	})
	wg.Wait()
	return 0
}

func handleForwardConn(ctx context.Context, env netEnv, logf func(string, ...any), client net.Conn, machine nodeproto.NetMachineID, port int) {
	defer client.Close()
	if err := env.checkSameUser(ctx, client); err != nil {
		logf("%s net forward: refused connection from %s: %v\n", env.prog, client.RemoteAddr(), err)
		return
	}
	tunnel, err := dialNetTunnel(ctx, env, nodeproto.NetSockRequest{
		Kind:    nodeproto.SockNetDial,
		Machine: machine,
		Port:    port,
		Via:     nodeproto.NetViaForward,
	})
	if err != nil {
		var re *netRefusalError
		if errors.As(err, &re) {
			logf("%s net forward: %s:%d: %s (%s)\n", env.prog, machine, port, re.failure.Message, re.failure.Code)
		} else {
			logf("%s net forward: %s:%d: %v\n", env.prog, machine, port, err)
		}
		return
	}
	defer tunnel.Close()
	pumpHalfClose(ctx, client, tunnel)
}

// --- net socks ----------------------------------------------------------------------------------------------------

func parseNetSOCKSArgs(args []string) (listenNet, listenAddr string, help bool, err error) {
	listenRaw := ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		if IsHelpArg(a) {
			return "", "", true, nil
		}
		if a == "--listen" {
			if listenRaw != "" {
				return "", "", false, errors.New("--listen given more than once")
			}
			if i+1 >= len(args) {
				return "", "", false, errors.New("--listen requires <addr>:<port>")
			}
			i++
			listenRaw = args[i]
			continue
		}
		if val, ok := strings.CutPrefix(a, "--listen="); ok {
			if listenRaw != "" {
				return "", "", false, errors.New("--listen given more than once")
			}
			listenRaw = val
			continue
		}
		if strings.HasPrefix(a, "-") {
			return "", "", false, fmt.Errorf("unknown flag %q", a)
		}
		return "", "", false, fmt.Errorf("unexpected argument %q", a)
	}
	if listenRaw == "" {
		listenRaw = defaultSOCKSListen
	}
	listenNet, listenAddr, err = parseLoopbackListenAddr(listenRaw)
	if err != nil {
		return "", "", false, err
	}
	return listenNet, listenAddr, false, nil
}

func runNetSOCKS(ctx context.Context, env netEnv, args []string) int {
	listenNet, listenAddr, help, err := parseNetSOCKSArgs(args)
	if help {
		fmt.Fprintf(env.stdout, "usage: %s net socks [--listen <addr>:<port>]\n", env.prog)
		return 0
	}
	if err != nil {
		fmt.Fprintf(env.stderr, "%s net socks: %v\nusage: %s net socks [--listen <addr>:<port>]\n", env.prog, err, env.prog)
		return 2
	}
	if !env.canCheckUser {
		fmt.Fprintf(env.stderr, "%s net socks: local listeners require same-user socket verification, which is supported only on Linux and macOS (not %s); use ssh-proxy instead\n", env.prog, runtime.GOOS)
		return 1
	}
	ln, err := osproc.Listen(listenNet, listenAddr)
	if err != nil {
		printNetError(env.stderr, env.prog, err)
		return 1
	}
	defer ln.Close()
	if env.onListen != nil {
		env.onListen(ln.Addr())
	}

	var logMu sync.Mutex
	logf := func(format string, a ...any) {
		logMu.Lock()
		defer logMu.Unlock()
		fmt.Fprintf(env.stderr, format, a...)
	}
	logf("%s net socks: listening on %s\n", env.prog, ln.Addr())

	stopClose := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer stopClose()

	var wg sync.WaitGroup
	acceptloop.Run(ctx, ln, func(format string, a ...any) {
		logf("%s net socks: "+format+"\n", append([]any{env.prog}, a...)...)
	}, func(c net.Conn) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			handleSOCKSConn(ctx, env, logf, c)
		}()
	})
	wg.Wait()
	return 0
}

// --- net audit ----------------------------------------------------------------------------------------------------

func parseNetAuditArgs(args []string) (limit int, help bool, err error) {
	seenLimit := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if IsHelpArg(a) {
			return 0, true, nil
		}
		var val string
		if a == "--limit" {
			if seenLimit {
				return 0, false, errors.New("--limit given more than once")
			}
			if i+1 >= len(args) {
				return 0, false, errors.New("--limit requires a number")
			}
			i++
			val = args[i]
			seenLimit = true
		} else if v, ok := strings.CutPrefix(a, "--limit="); ok {
			if seenLimit {
				return 0, false, errors.New("--limit given more than once")
			}
			val = v
			seenLimit = true
		} else if strings.HasPrefix(a, "-") {
			return 0, false, fmt.Errorf("unknown flag %q", a)
		} else {
			return 0, false, fmt.Errorf("unexpected argument %q", a)
		}
		n, err := strconv.Atoi(val)
		if err != nil || n < 1 || n > nodeproto.NetAuditMostRows {
			return 0, false, fmt.Errorf("invalid --limit %q (want 1-%d)", val, nodeproto.NetAuditMostRows)
		}
		limit = n
	}
	return limit, false, nil
}

func runNetAudit(ctx context.Context, env netEnv, args []string) int {
	limit, help, err := parseNetAuditArgs(args)
	if help {
		fmt.Fprintf(env.stdout, "usage: %s net audit [--limit N]\n", env.prog)
		return 0
	}
	if err != nil {
		fmt.Fprintf(env.stderr, "%s net audit: %v\nusage: %s net audit [--limit N]\n", env.prog, err, env.prog)
		return 2
	}
	rep, err := callNetNode(ctx, env, nodeproto.NetSockRequest{
		Kind:  nodeproto.SockNetAudit,
		Limit: limit,
	})
	if err != nil {
		printNetError(env.stderr, env.prog, err)
		return 1
	}
	if rep.Audit == nil {
		fmt.Fprintf(env.stderr, "%s net: local node returned no audit rows\n", env.prog)
		return 1
	}
	w := tabwriter.NewWriter(env.stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "STARTED\tENDED\tFROM\tTO\tPORT\tVIA\tSTATE\tOUT\tIN\tFAILURE")
	for _, r := range rep.Audit.Rows {
		started := r.StartedAt
		if started == "" {
			started = "-"
		}
		ended := r.EndedAt
		if ended == "" {
			ended = "-"
		}
		via := string(r.Via)
		if via == "" {
			via = "-"
		}
		failure := "-"
		if r.Failure != nil {
			switch {
			case r.Failure.Code != "" && r.Failure.Message != "":
				failure = fmt.Sprintf("%s: %s", r.Failure.Code, clitext.Inert(r.Failure.Message))
			case r.Failure.Code != "":
				failure = string(r.Failure.Code)
			case r.Failure.Message != "":
				failure = clitext.Inert(r.Failure.Message)
			}
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\t%s\t%s\t%d\t%d\t%s\n",
			started, ended, r.FromMachine, r.ToMachine, r.Port, via, r.State, r.BytesOut, r.BytesIn, failure)
	}
	_ = w.Flush()
	return 0
}
