package hub

import (
	"fmt"
	"net"
	"net/netip"
	"os"
	"strconv"
	"sync"

	"github.com/nwverse/persona/server/internal/osproc"
)

// Socket activation (docs/operations/hub-restart.md "Zero gap"): systemd's personad.socket holds the hub's listening sockets and
// hands them to each new hub process (LISTEN_FDS). While one hub stops and the next starts, connections wait in the
// socket's backlog instead of being refused, and nothing ever sees the port closed. Without systemd (Docker, launchd,
// a hub run by hand) there are none and the hub listens itself, as before.

var inherited struct {
	once  sync.Once
	mu    sync.Mutex
	lns   []net.Listener
	files []*os.File // the fds systemd passed, kept open (close-on-exec) for a hub that execs another binary
	names string
}

// claimInherited is the first thing every hub process does (Serve, Run, RunSlot), before anything can start another
// process: it takes the sockets systemd passed (inheritedListeners) and makes whatever else it was handed past stderr
// close-on-exec (osproc.SealInherited). Taken any later, they reached what the hub had started by then, the manager
// first, and from it every node, extension and agent it ran: each held the hub's port open for as long as it lived.
// It also reaps what an earlier image of this process left running (osproc.ReapInherited): after a self-update or a
// rollback (execKeepingListeners) the old hub's manager and watchdog are this one's children.
func claimInherited() {
	inheritedListeners()
	osproc.SealInherited()
	osproc.ReapInherited()
}

// inheritedListeners takes the sockets systemd passed to this process, once: the environment is cleared so the
// processes the hub starts (nodes, plugins) do not take them for theirs, and the fds are made close-on-exec so they
// do not inherit them either. The fds themselves stay open: execKeepingListeners passes them on to a binary this
// process execs (selfupdate.go without an edge), which would otherwise find the port taken by systemd's own socket and
// fail to listen (address already in use).
func inheritedListeners() []net.Listener {
	inherited.once.Do(func() {
		inherited.files, inherited.names = osproc.TakeListenerFiles()
		for _, file := range inherited.files {
			if ln, err := osproc.FileListener(file); err == nil {
				inherited.lns = append(inherited.lns, ln)
			}
		}
	})
	inherited.mu.Lock()
	defer inherited.mu.Unlock()
	return inherited.lns
}

// execKeepingListeners replaces this process with path (argv, env), handing it the sockets systemd passed. They are
// inheritable only from just before the exec until it fails, with syscall.ForkLock held for reading all along so that
// no process this one starts meanwhile gets them; a failed exec makes them close-on-exec again.
func execKeepingListeners(path string, argv, env []string) error {
	inheritedListeners()
	return osproc.ExecKeepingListeners(path, argv, env, inherited.files, inherited.names)
}

// tcpNetworkForListenHost keeps an IPv4 host, 0.0.0.0 included, on an IPv4 socket. net.Listen's "tcp" turns an
// IPv4 wildcard into a dual-stack IPv6 socket, while collectEndpoints publishes an IPv4-bound listener as IPv4-only
// (#16600). An empty host keeps "tcp"'s previous behavior, and an IPv6 host is unchanged.
func tcpNetworkForListenHost(host string) string {
	if ip, err := netip.ParseAddr(host); err == nil && ip.Is4() {
		return "tcp4"
	}
	return "tcp"
}

// listenTCP is the listener for addr (host:port as in hub.json): a socket systemd passed on the same port, else a
// new one. Each passed socket is handed out once.
func listenTCP(addr string) (net.Listener, bool, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, false, fmt.Errorf("listen %q: %w", addr, err)
	}
	inheritedListeners()
	inherited.mu.Lock()
	for i, ln := range inherited.lns {
		if a, ok := ln.Addr().(*net.TCPAddr); ok && strconv.Itoa(a.Port) == port {
			inherited.lns = append(inherited.lns[:i:i], inherited.lns[i+1:]...)
			inherited.mu.Unlock()
			return ln, true, nil
		}
	}
	inherited.mu.Unlock()
	ln, err := osproc.Listen(tcpNetworkForListenHost(host), addr)
	return ln, false, err
}

// unclaimedInherited is the addresses of the sockets systemd passed that listenTCP has not handed out: ports hub.json
// no longer listens on (the admin UI changed listen or public.tls_listen, and personad.socket still has the old one).
func unclaimedInherited() []net.Addr {
	inheritedListeners()
	inherited.mu.Lock()
	defer inherited.mu.Unlock()
	var addrs []net.Addr
	for _, ln := range inherited.lns {
		addrs = append(addrs, ln.Addr())
	}
	return addrs
}

// logUnclaimedInherited says, once the hub's listeners are set up, which passed sockets nothing accepts on: systemd
// keeps holding those ports, so a client there waits in the backlog until it times out instead of being refused.
// Logging only; the sockets stay as they are.
func logUnclaimedInherited(logf func(string, ...any)) {
	for _, a := range unclaimedInherited() {
		logf("hub: systemd passed a socket on %s that hub.json does not listen on; connections there hang: rerun "+
			"personad hub setup (or scripts/deploy/hub-systemd.sh) to update personad.socket", a)
	}
}

// listen is the hub's listener for addr: the edge's socket for that port when the edge started this hub (a slot),
// else listenTCP's.
func (h *Hub) listen(addr string) (net.Listener, bool, error) {
	if h.slot != nil {
		ln, err := h.slot.Listen(addr)
		return ln, false, err
	}
	return listenTCP(addr)
}
