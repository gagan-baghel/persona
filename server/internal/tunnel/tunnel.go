// Package tunnel connects hubs to authorized nodes over tailcat; the address contains a secret pre-shared key.
package tunnel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/link"
	"github.com/nwverse/persona/server/internal/osproc"
	"github.com/tailscale/tailcat"
	"tailscale.com/tailcfg"
	"tailscale.com/types/key"
	"tailscale.com/types/logger"
	"tailscale.com/wgengine/filter"
)

// Ports on a node's tailcat address (its own netstack: nothing listens on the machine's network).
const (
	NodePort   uint16 = 18662 // the node protocol, as on `personad node --stdio`
	UploadPort uint16 = 18663 // a new personad binary (upload.go)
)

func dataDir() string {
	home, _ := os.UserHomeDir()
	return identity.DataDir(home)
}

// NodeKeyPath is where a node keeps its tailcat identity.
func NodeKeyPath() string { return filepath.Join(dataDir(), "tailcat.json") }

// HubKeyPath locates the dialing manager’s tailcat identity.
func HubKeyPath() string { return filepath.Join(dataDir(), "tailcat-hub.json") }

// NodeKey is a node's tailcat identity: fixed, so its address stays the same across restarts.
type NodeKey struct {
	Key          key.NodePrivate      `json:"key"`
	PresharedKey tailcat.PresharedKey `json:"psk"`
	// RegionID is pinned at initialization so restarts preserve the advertised address.
	RegionID int `json:"region_id"`
	// DERPMapURL: a DERP map of your own relays (a derper) instead of Tailscale's public ones; the hub needs the same.
	DERPMapURL string `json:"derp_map_url,omitempty"`
	// Hubs are the hub keys allowed in. Never empty: tailcat lets everyone in when no key is listed.
	Hubs []key.NodePublic `json:"hubs"`
}

// HubKey is the hub's tailcat identity, the key nodes allow in.
type HubKey struct {
	Key key.NodePrivate `json:"key"`
}

// LoadNodeKey reads a node's identity; os.ErrNotExist when this machine was never set up for tailcat.
func LoadNodeKey(path string) (*NodeKey, error) {
	var k NodeKey
	if err := readJSON(path, &k); err != nil {
		return nil, err
	}
	if k.Key.IsZero() || k.PresharedKey.IsZero() || k.RegionID == 0 {
		return nil, fmt.Errorf("%s: incomplete (run `personad node tailcat init`)", path)
	}
	if len(k.Hubs) == 0 {
		return nil, fmt.Errorf("%s: no hub key allowed (run `personad node tailcat init --hub <key>`)", path)
	}
	return &k, nil
}

// InitNodeKey creates the identity or adds an authorized hub under an interprocess lock.
func InitNodeKey(ctx context.Context, path, hub, derpMapURL string) (*NodeKey, error) {
	var hk key.NodePublic
	if err := hk.UnmarshalText([]byte(hub)); err != nil {
		return nil, fmt.Errorf("hub key %q: %w (it is what `personad hub tailcat-key` prints on the hub's machine)", hub, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	// Lock a stable sibling: the key file itself changes inode on publication.
	unlock, err := lockNodeKey(ctx, path)
	if err != nil {
		return nil, err
	}
	defer unlock()
	var k NodeKey
	if err := readJSON(path, &k); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if k.Key.IsZero() {
		k.Key = key.NewNode()
	}
	if k.PresharedKey.IsZero() {
		k.PresharedKey = tailcat.NewPresharedKey()
	}
	if derpMapURL != "" && derpMapURL != k.DERPMapURL {
		k.DERPMapURL, k.RegionID = derpMapURL, 0 // another relay map: its regions are not the old ones
	}
	if k.RegionID == 0 {
		var opts []any
		if k.DERPMapURL != "" {
			opts = append(opts, tailcat.DERPMapURL(k.DERPMapURL))
		}
		dm, err := tailcat.FetchDERPMap(ctx, append(opts, tailcat.ExpandForServer)...)
		if err != nil {
			return nil, fmt.Errorf("fetch the DERP map: %w", err)
		}
		region, err := tailcat.PickBestRegion(ctx, dm)
		if err != nil {
			return nil, fmt.Errorf("pick a DERP region: %w", err)
		}
		if region == 0 {
			return nil, errors.New("no DERP region answered: is this machine online?")
		}
		k.RegionID = int(region)
	}
	if !slices.Contains(k.Hubs, hk) {
		k.Hubs = append(k.Hubs, hk)
	}
	if err := publishKey(path, &k, os.Rename); err != nil {
		return nil, err
	}
	return &k, nil
}

func lockNodeKey(ctx context.Context, path string) (func(), error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		unlock, err := link.LockFile(path+".lock", false)
		if !errors.Is(err, link.ErrLocked) {
			return unlock, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}

// Addr names a stable region ID so relay changes do not invalidate the address.
func (k *NodeKey) Addr() tailcat.Addr {
	ci := tailcat.ConnInfo{ServerPublic: tailcat.NodePublic{NodePublic: k.Key.Public()}, ServerDiscoPublic: tailcat.DiscoPublicForNode(k.Key),
		PresharedKey: k.PresharedKey, RegionID: tailcfg.DERPRegionID(k.RegionID)}
	return ci.Addr()
}

// Server is the node's tailcat endpoint: only the listed hubs get a reply, and only the node's two ports are served.
func (k *NodeKey) Server(logf logger.Logf) *tailcat.Server {
	return &tailcat.Server{Key: k.Key, PresharedKey: k.PresharedKey, RegionID: tailcfg.DERPRegionID(k.RegionID), DERPMapURL: k.DERPMapURL,
		AllowedClients: slices.Clone(k.Hubs), ServedTCPPorts: []filter.PortRange{{First: NodePort, Last: UploadPort}}, Logf: logf}
}

// LoadOrCreateHubKey atomically publishes the first key and reads the winner on concurrent creation.
func LoadOrCreateHubKey(path string) (*HubKey, error) {
	var k HubKey
	err := readJSON(path, &k)
	if errors.Is(err, os.ErrNotExist) {
		k.Key = key.NewNode()
		err = publishKey(path, &k, os.Link)
		if errors.Is(err, os.ErrExist) {
			k = HubKey{}
			err = readJSON(path, &k)
		}
	}
	if err != nil {
		return nil, err
	}
	if k.Key.IsZero() {
		return nil, fmt.Errorf("%s: no key in it", path)
	}
	return &k, nil
}

// Public is what a node's `personad node tailcat init --hub` takes.
func (k *HubKey) Public() string { return k.Key.Public().String() }

// Logf enables tailcat logging only when PERSONA_TAILCAT_DEBUG is set to 1.
func Logf(to logger.Logf) logger.Logf {
	if identity.Getenv("PERSONA_TAILCAT_DEBUG") == "1" && to != nil {
		return to
	}
	return logger.Discard
}

// readJSON reads a key file, making it the owner's only if it was not (one copied in by hand keeps cp's 0644).
func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if fi, err := os.Stat(path); err == nil && osproc.PosixFileMode && fi.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(path, 0o600); err != nil {
			return fmt.Errorf("%s is readable by others and cannot be made private: %w", path, err)
		}
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	return nil
}

// publishKey preserves the guarded key-name prefix for temporary files until atomic publication.
func publishKey(path string, v any, publish func(string, string) error) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(append(b, '\n'))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return publish(f.Name(), path)
}

type tunnelClient interface {
	DialTCPPort(ctx context.Context, port uint16) (net.Conn, error)
	path(ctx context.Context) (string, error)
	Close() error
}

type tailcatAdapter struct{ *tailcat.Client }

func (a tailcatAdapter) path(ctx context.Context) (string, error) {
	r, err := a.DiscoPing(ctx)
	if err != nil {
		return "", err
	}
	if r.Endpoint != "" {
		return "direct", nil
	}
	return "relay", nil
}

type dialEntry struct {
	c      tunnelClient
	ctx    context.Context
	cancel context.CancelFunc
	closed bool
	active int
}

// Dialer reuses one tailcat client per node address.
type Dialer struct {
	Key        key.NodePrivate
	DERPMapURL string
	Logf       logger.Logf

	newClient func(addr tailcat.Addr) tunnelClient // tests only; nil constructs a tailcat.Client

	mu      sync.Mutex
	closed  bool
	clients map[tailcat.Addr]*dialEntry
}

func (d *Dialer) acquire(addr tailcat.Addr) (*dialEntry, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return nil, net.ErrClosed
	}
	e := d.clients[addr]
	if e == nil {
		var c tunnelClient
		if d.newClient != nil {
			c = d.newClient(addr)
		} else {
			c = tailcatAdapter{&tailcat.Client{Server: addr, Key: d.Key, DERPMapURL: d.DERPMapURL, Logf: Logf(d.Logf)}}
		}
		ctx, cancel := context.WithCancel(context.Background())
		e = &dialEntry{c: c, ctx: ctx, cancel: cancel}
		if d.clients == nil {
			d.clients = map[tailcat.Addr]*dialEntry{}
		}
		d.clients[addr] = e
	}
	e.active++
	return e, nil
}

// release closes a retired backend only after its last active caller returns.
func (d *Dialer) release(e *dialEntry) bool {
	d.mu.Lock()
	e.active--
	closed := e.closed
	shouldClose := closed && e.active == 0
	d.mu.Unlock()
	if shouldClose {
		_ = e.c.Close()
	}
	return closed
}

// withClient fences both operations against retirement of their generation.
func withClient[T any](d *Dialer, ctx context.Context, addr string, run func(tunnelClient, context.Context) (T, error), discard func(T)) (value T, err error) {
	var zero T
	e, err := d.acquire(tailcat.Addr(addr))
	if err != nil {
		return zero, err
	}
	defer func() {
		if !d.release(e) {
			return
		}
		// discard releases a resource the run successfully obtained. A failed run owns no connection, and its
		// result may be a typed-nil concrete value boxed into T (see normalizeDialConn): closing that interface
		// dispatches to a nil receiver and panics. Only a successful result is discarded here.
		if err == nil && discard != nil {
			discard(value)
		}
		value = zero
		if err == nil || ctx.Err() == nil {
			err = net.ErrClosed
		}
	}()
	if e.ctx.Err() != nil {
		return zero, net.ErrClosed
	}
	var call context.Context
	var cancel context.CancelFunc
	if ctx == context.Background() || ctx == context.TODO() {
		call, cancel = context.WithCancel(e.ctx)
	} else {
		call, cancel = context.WithCancel(ctx)
		stop := context.AfterFunc(e.ctx, cancel)
		defer stop()
	}
	defer cancel()
	return run(e.c, call)
}

// Dial opens a TCP connection to port on the node at addr.
func (d *Dialer) Dial(ctx context.Context, addr string, port uint16) (net.Conn, error) {
	return withClient(d, ctx, addr, func(c tunnelClient, call context.Context) (net.Conn, error) {
		conn, err := c.DialTCPPort(call, port)
		return normalizeDialConn(conn, err)
	}, func(conn net.Conn) {
		if conn != nil {
			_ = conn.Close()
		}
	})
}

// normalizeDialConn removes the Go typed-nil interface trap at the DialTCPPort boundary. The tailcat dial chain
// returns gVisor's *gonet.TCPConn as a concrete pointer; on a failed connect that pointer is nil, and an adapter
// closure whose result is declared net.Conn boxes it into a non-nil interface holding a typed-nil pointer. Callers'
// `conn != nil` checks then pass and conn.Close() reaches (*gonet.TCPConn).Close on a nil receiver and crashes the
// process. A dial with an error never owns a connection, and a typed-nil connection is no connection at all, so both
// become an untyped nil here.
func normalizeDialConn(conn net.Conn, err error) (net.Conn, error) {
	if err != nil {
		return nil, err
	}
	if conn == nil {
		return nil, nil
	}
	v := reflect.ValueOf(conn)
	switch v.Kind() {
	case reflect.Ptr, reflect.Interface, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
		if v.IsNil() {
			return nil, nil
		}
	}
	return conn, nil
}

// Path probes the current route and reports direct or relay.
func (d *Dialer) Path(ctx context.Context, addr string) (string, error) {
	return withClient(d, ctx, addr, tunnelClient.path, nil)
}

// retire cancels users under d.mu; the caller closes idle backends after unlocking.
func (e *dialEntry) retire() bool {
	e.closed = true
	e.cancel()
	return e.active == 0
}

// Reset retires the address’s client so the next dial creates a fresh tunnel.
func (d *Dialer) Reset(addr string) {
	d.mu.Lock()
	e := d.clients[tailcat.Addr(addr)]
	delete(d.clients, tailcat.Addr(addr))
	closeNow := e != nil && e.retire()
	d.mu.Unlock()
	if closeNow {
		_ = e.c.Close()
	}
}

// Close ends every tunnel and prevents future Dial/Path calls from opening new ones.
func (d *Dialer) Close() {
	d.mu.Lock()
	d.closed = true
	var idle []tunnelClient
	for _, e := range d.clients {
		if e.retire() {
			idle = append(idle, e.c)
		}
	}
	d.clients = nil
	d.mu.Unlock()
	for _, c := range idle {
		_ = c.Close()
	}
}
