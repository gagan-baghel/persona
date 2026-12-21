package runtimerelay

import (
	"errors"
	"net"
	"sync"
	"time"
)

// rejectDelay paces a flood of rejected connections so an over-bound peer
// cannot turn the accept loop into a CPU broker.
const rejectDelay = 25 * time.Millisecond

var errClosed = errors.New("runtimerelay: listener closed")

// PerPluginConns is the maximum number of relay connections one extension run
// may keep open at once. A runtime needs one long-lived connection; the bound
// exists so a misbehaving or malicious program cannot exhaust descriptors.
const PerPluginConns = 16

// GlobalConns is the maximum number of relay connections across every
// extension run of one node.
const GlobalConns = 128

// Pool is the process-wide admission semaphore shared by every Relay. Its
// capacity enforces GlobalConns.
type Pool struct {
	slots chan struct{}
}

// NewPool creates a Pool with the given global capacity.
func NewPool(capacity int) *Pool {
	if capacity <= 0 {
		capacity = GlobalConns
	}
	return &Pool{slots: make(chan struct{}, capacity)}
}

// DefaultPool is the node-wide pool the root wiring uses.
var DefaultPool = NewPool(GlobalConns)

// tryAcquire takes a global slot without blocking.
func (p *Pool) tryAcquire() bool {
	if p == nil {
		return true // tests that omit the pool get no global bound
	}
	select {
	case p.slots <- struct{}{}:
		return true
	default:
		return false
	}
}

func (p *Pool) release() {
	if p == nil {
		return
	}
	<-p.slots
}

// active returns the number of held global slots (tests and diagnostics).
func (p *Pool) active() int {
	if p == nil {
		return 0
	}
	return len(p.slots)
}

// boundedListener enforces the per-relay cap on top of the shared Pool. It
// wraps a net.Listener and only hands out connections that pass both bounds;
// rejected connections are closed immediately.
type boundedListener struct {
	net.Listener
	pool   *Pool
	perCap int

	done chan struct{}
	once sync.Once

	mu          sync.Mutex
	connections map[*relayConn]struct{}
}

func newBoundedListener(ln net.Listener, pool *Pool, perCap int) *boundedListener {
	if perCap <= 0 {
		perCap = PerPluginConns
	}
	return &boundedListener{Listener: ln, pool: pool, perCap: perCap, done: make(chan struct{}),
		connections: map[*relayConn]struct{}{}}
}

// Accept implements net.Listener. It blocks until an admitted connection is
// available or the listener is closed; over-bound connections are closed and
// the accept loop keeps draining so flood rejection does not spin forever.
func (l *boundedListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		gotGlobal := l.pool.tryAcquire()
		if !gotGlobal {
			_ = c.Close()
			if !l.throttleReject() {
				return nil, errClosed
			}
			continue
		}
		l.mu.Lock()
		closed := false
		select {
		case <-l.done:
			closed = true
		default:
		}
		if !closed && len(l.connections) < l.perCap {
			wrapped := &relayConn{Conn: c, owner: l}
			l.connections[wrapped] = struct{}{}
			l.mu.Unlock()
			return wrapped, nil
		}
		l.mu.Unlock()
		l.pool.release()
		_ = c.Close()
		if !l.throttleReject() {
			return nil, errClosed
		}
	}
}

// throttleReject paces rejected floods. It returns false when Close happened.
func (l *boundedListener) throttleReject() bool {
	timer := time.NewTimer(rejectDelay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-l.done:
		return false
	}
}

// Close closes the underlying listener and every admitted connection.
func (l *boundedListener) Close() error {
	l.once.Do(func() {
		close(l.done)
		_ = l.Listener.Close()
		l.mu.Lock()
		all := make([]*relayConn, 0, len(l.connections))
		for c := range l.connections {
			all = append(all, c)
		}
		l.mu.Unlock()
		for _, c := range all {
			_ = c.Close()
		}
	})
	return nil
}

func (l *boundedListener) remove(c *relayConn) {
	l.mu.Lock()
	delete(l.connections, c)
	l.mu.Unlock()
}

type relayConn struct {
	net.Conn
	owner *boundedListener
	once  sync.Once
}

func (c *relayConn) Close() error {
	var err error
	c.once.Do(func() {
		err = c.Conn.Close()
		c.owner.remove(c)
		c.owner.pool.release()
	})
	return err
}
