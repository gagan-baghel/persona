package runtimerelay

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"time"
)

// dialTimeout bounds establishing the upstream connection. The node's
// runtime.sock is local; a longer wait only ties up a relay goroutine.
const dialTimeout = 5 * time.Second

// Config starts one extension run's relay. Required fields are set through
// NewConfig; the remaining knobs default in Start and are overridable by
// in-package tests.
type Config struct {
	extID      string
	installID  string
	revision   int64
	socketPath string
	target     func(context.Context) (net.Conn, error)

	auth      *Authority
	pool      *Pool
	now       func() time.Time
	ticketTTL time.Duration
	perPlugin int
}

// NewConfig builds the required relay configuration. target dials the
// RuntimeHost endpoint for every accepted connection so a restarted host is
// reached; it is called per connection.
func NewConfig(extID, installID, socketPath string, revision int64, target func(context.Context) (net.Conn, error)) Config {
	return Config{extID: extID, installID: installID, revision: revision, socketPath: socketPath, target: target}
}

// Relay is one live extension run's relay listener and its ticket.
type Relay struct {
	cfg     Config
	auth    *Authority
	pool    *Pool
	ln      *boundedListener
	attempt int64
	ticket  string

	closeOnce sync.Once
	done      chan struct{}
	wg        sync.WaitGroup
}

// Start creates the 0600 relay endpoint, registers the active grant, mints the
// run ticket and begins accepting. The returned ticket is passed to the child
// via PERSONA_RUNTIME_TICKET and presented in runtime.hello.
func Start(cfg Config) (*Relay, string, error) {
	if cfg.extID == "" {
		return nil, "", errors.New("runtimerelay: missing extension id")
	}
	if cfg.socketPath == "" {
		return nil, "", errors.New("runtimerelay: missing socket path")
	}
	if cfg.target == nil {
		return nil, "", errors.New("runtimerelay: missing target dialer")
	}
	if err := validateEndpointPath(cfg.socketPath); err != nil {
		return nil, "", err
	}
	auth := cfg.auth
	if auth == nil {
		auth = DefaultAuthority
	}
	pool := cfg.pool
	if pool == nil {
		pool = DefaultPool
	}
	now := cfg.now
	if now == nil {
		now = time.Now
	}

	_ = os.Remove(cfg.socketPath) // a stale socket from a crashed prior run
	ln, err := listenEndpoint(cfg.socketPath)
	if err != nil {
		return nil, "", fmt.Errorf("runtimerelay: listen %s: %w", cfg.socketPath, err)
	}
	if err := hardenEndpoint(cfg.socketPath); err != nil {
		_ = ln.Close()
		return nil, "", err
	}

	attempt := auth.BeginRun(cfg.extID, cfg.installID, cfg.revision)
	ticket, _, err := auth.Mint(cfg.extID, cfg.installID, cfg.revision, attempt, cfg.ticketTTL)
	if err != nil {
		auth.EndRun(cfg.extID, attempt)
		_ = ln.Close()
		removeEndpoint(cfg.socketPath)
		return nil, "", err
	}

	r := &Relay{cfg: cfg, auth: auth, pool: pool, attempt: attempt, ticket: ticket, done: make(chan struct{})}
	r.ln = newBoundedListener(ln, pool, cfg.perPlugin)
	r.wg.Add(1)
	go r.acceptLoop()
	return r, ticket, nil
}

// Ticket is the signed run ticket the child must present in hello.
func (r *Relay) Ticket() string { return r.ticket }

// SocketPath is the endpoint the child should connect to.
func (r *Relay) SocketPath() string { return r.cfg.socketPath }

// Attempt is the run attempt bound into the ticket.
func (r *Relay) Attempt() int64 { return r.attempt }

// Renew extends the live attempt's ticket window by ttl. It is called by the
// plugin lease renewal path so the fixed env ticket survives a reconnect after
// its original short lifetime. It is nil-safe and reports false when the run
// was stopped or replaced.
func (r *Relay) Renew(ttl time.Duration) bool {
	if r == nil {
		return false
	}
	return r.auth.Renew(r.cfg.extID, r.attempt, ttl)
}

// RenewUntil extends the live attempt's ticket window to the absolute lease
// deadline. It is nil-safe and reports false when the run was stopped/replaced.
func (r *Relay) RenewUntil(until time.Time) bool {
	if r == nil {
		return false
	}
	return r.auth.RenewUntil(r.cfg.extID, r.attempt, until)
}

// RenewDeadline extends the ticket to until and returns until, so a lease
// assignment can tie the ticket window to the same deadline in one expression.
// It is nil-safe: a run without an agent-runtime relay just gets until back.
func (r *Relay) RenewDeadline(until time.Time) time.Time {
	r.RenewUntil(until)
	return until
}

func (r *Relay) acceptLoop() {
	defer r.wg.Done()
	for {
		c, err := r.ln.Accept()
		if err != nil {
			return
		}
		r.wg.Add(1)
		go func(c net.Conn) {
			defer r.wg.Done()
			r.serveConn(c)
		}(c)
	}
}

// serveConn joins one plugin connection to one RuntimeHost connection with
// plain bidirectional copying. It parses no protocol.
func (r *Relay) serveConn(c net.Conn) {
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), dialTimeout)
	up, err := r.cfg.target(ctx)
	cancel()
	if err != nil {
		return
	}
	defer up.Close()
	// Either direction ending ends both: the runtime protocol has no half-open
	// state across this bridge.
	done := make(chan struct{}, 2)
	pipe := func(dst, src net.Conn) {
		_, _ = io.Copy(dst, src)
		done <- struct{}{}
	}
	go pipe(up, c)
	go pipe(c, up)
	<-done
}

// Close stops the listener, closes every in-flight relay connection, withdraws
// the active grant and removes the endpoint file. It is idempotent and waits for
// forwarded goroutines to unwind.
func (r *Relay) Close() error {
	if r == nil {
		return nil
	}
	r.closeOnce.Do(func() {
		close(r.done)
		_ = r.ln.Close()
		r.auth.EndRun(r.cfg.extID, r.attempt)
		removeEndpoint(r.cfg.socketPath)
	})
	r.wg.Wait()
	return nil
}
