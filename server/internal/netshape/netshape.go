// Package netshape simulates a rate-limited, delayed, backpressured link in memory.
package netshape

import (
	"io"
	"math"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// Config shapes one direction of a Pipe.
type Config struct {
	Rate  float64       // bytes a second leaving the bottleneck; 0 sends them at once
	Delay time.Duration // one way: a byte can be read this long after it left the bottleneck
	Queue int           // bytes the bottleneck holds before Write blocks; 0 is DefaultQueue
}

// DefaultQueue is the queue of a Config that names none.
const DefaultQueue = 64 << 10

// tick is about how long a piece the bottleneck sends at a time takes at its rate: timers in pieces, not per byte.
const tick = 4 * time.Millisecond

// maxFlight bounds unpaced traffic and is the minimum window for a paced link.
const maxFlight = 16 << 20

// Pipe connects two independently shaped directions and releases their pumps on close.
func Pipe(ab, ba Config) (a, b net.Conn) {
	toB, toA := newLink(ab, flightWindow(ab)), newLink(ba, flightWindow(ba))
	return &conn{in: toA, out: toB, local: "a", remote: "b"}, &conn{in: toB, out: toA, local: "b", remote: "a"}
}

func flightWindow(cfg Config) int {
	if !(cfg.Rate > 0) || math.IsInf(cfg.Rate, 1) {
		return maxFlight
	}
	// Allow one bandwidth-delay product, a piece being serialized and the receiver's queue.
	queue := cfg.Queue
	if queue <= 0 {
		queue = DefaultQueue
	}
	window := math.Ceil(cfg.Rate*(max(0, cfg.Delay).Seconds()+tick.Seconds())) + float64(queue)
	if window >= float64(math.MaxInt) {
		return math.MaxInt
	}
	return max(maxFlight, int(window))
}

// link is one direction: its writing end's queue at the bottleneck, and what left it on the way to the reading end.
type link struct {
	cfg         Config
	flightLimit int
	wmu         sync.Mutex // one Write at a time, so that concurrent writes do not interleave

	mu      sync.Mutex
	cond    sync.Cond
	queue   []byte        // waiting at the bottleneck
	transit []segment     // left it, in order, each readable from its time
	flight  int           // emitted bytes, including those admitted to the receiver
	ready   int           // admitted, unread receiver bytes (at most Queue)
	pending int           // first transit segment still awaiting admission
	readOff int           // bytes consumed from the first segment
	free    time.Time     // when the bottleneck has sent the last piece it took
	wclosed bool          // the writing end closed: the reader gets io.EOF once everything has arrived
	rclosed bool          // the reading end closed: what was on its way is dropped, and writes fail
	rdl     time.Time     // the reading end's read deadline
	wdl     time.Time     // the writing end's write deadline
	pumped  chan struct{} // closed when pump returns
}

type segment struct {
	b        []byte
	at       time.Time // end of propagation, earliest receiver admission
	admitted int       // prefix that has entered the receive queue
}

func newLink(cfg Config, flightLimit int) *link {
	if cfg.Queue <= 0 {
		cfg.Queue = DefaultQueue
	}
	if !(cfg.Rate > 0) || math.IsInf(cfg.Rate, 1) {
		cfg.Rate = 0
	}
	cfg.Delay = max(0, cfg.Delay)
	l := &link{cfg: cfg, flightLimit: flightLimit, pumped: make(chan struct{})}
	l.cond.L = &l.mu
	go l.pump()
	return l
}

func pacedChunkSize(rate float64) int {
	n := rate * tick.Seconds()
	if !(n >= 1) {
		return 1
	}
	if n >= float64(math.MaxInt) {
		return math.MaxInt
	}
	return int(n)
}

func pacedDuration(bytes int, rate float64) time.Duration {
	ns := float64(bytes) / rate * float64(time.Second)
	if !(ns > 0) {
		return 0
	}
	const maxDur = float64(math.MaxInt64 / 2)
	if ns >= maxDur {
		return time.Duration(math.MaxInt64 / 2)
	}
	return time.Duration(ns)
}

// wait releases l.mu until a state change or a deadline. The timer takes the
// same lock so its broadcast cannot race ahead of Wait releasing it.
func (l *link) wait(until time.Time) {
	if !until.IsZero() {
		d := time.Until(until)
		if d <= 0 {
			return
		}
		timer := time.AfterFunc(d, func() {
			l.mu.Lock()
			l.cond.Broadcast()
			l.mu.Unlock()
		})
		defer timer.Stop()
	}
	l.cond.Wait()
}

// earliest is the earlier of two times, a zero one being none.
func earliest(a, b time.Time) time.Time {
	if a.IsZero() || !b.IsZero() && b.Before(a) {
		return b
	}
	return a
}

// admit advances the receiver cursor through due bytes up to the queue limit.
func (l *link) admit(now time.Time) {
	for l.ready < l.cfg.Queue && l.pending < len(l.transit) {
		s := &l.transit[l.pending]
		if s.at.After(now) {
			break
		}
		n := min(l.cfg.Queue-l.ready, len(s.b)-s.admitted)
		s.admitted += n
		l.ready += n
		if s.admitted == len(s.b) {
			l.pending++
		}
	}
}

// pump serializes the send queue at the configured rate until close.
func (l *link) pump() {
	defer close(l.pumped)
	l.mu.Lock()
	defer l.mu.Unlock()
	idle := true // nothing sent yet
	for {
		if l.rclosed || len(l.queue) == 0 && l.wclosed {
			return
		}
		now := time.Now()
		l.admit(now)
		room := min(l.cfg.Queue-l.ready, l.flightLimit-l.flight)
		if len(l.queue) == 0 || room == 0 {
			l.wait(time.Time{})
			idle = true
			continue
		}
		if l.cfg.Rate <= 0 || idle && l.free.Before(now) {
			l.free = now // nothing to wait for, or the link was idle: the next piece starts now
		}
		idle = false
		if l.cfg.Rate > 0 && now.Before(l.free) {
			l.wait(l.free) // still sending the last piece
			continue
		}
		// Use the prior completion time so late timer wakes do not lower the configured rate.
		k := min(len(l.queue), room)
		if l.cfg.Rate > 0 {
			k = min(k, pacedChunkSize(l.cfg.Rate))
			l.free = l.free.Add(pacedDuration(k, l.cfg.Rate))
		}
		l.emit(k, l.free.Add(l.cfg.Delay))
		l.cond.Broadcast()
	}
}

// Transfer disjoint, owned storage. Subsequent appends cannot overwrite an emitted byte.
func (l *link) emit(n int, at time.Time) {
	l.transit = append(l.transit, segment{b: l.queue[:n:n], at: at})
	l.queue = l.queue[n:]
	if cap(l.queue) == 0 {
		l.queue = nil
	}
	l.flight += n
}

func (l *link) write(b []byte) (int, error) {
	l.wmu.Lock()
	defer l.wmu.Unlock()
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for {
		switch {
		case l.wclosed:
			return n, net.ErrClosed
		case l.rclosed:
			return n, io.ErrClosedPipe
		case !l.wdl.IsZero() && !time.Now().Before(l.wdl):
			return n, os.ErrDeadlineExceeded
		case n == len(b):
			return n, nil
		}
		if room := l.cfg.Queue - len(l.queue); room > 0 {
			k := min(room, len(b)-n)
			l.queue = append(l.queue, b[n:n+k]...)
			if l.cfg.Rate == 0 && l.cfg.Delay == 0 && l.flight == 0 {
				// An idle, unpaced link delivers immediately without a pump handoff.
				l.emit(min(len(l.queue), l.flightLimit), time.Time{})
			}
			n += k
			l.cond.Broadcast()
			if n == len(b) {
				return n, nil
			}
			continue
		}
		l.wait(l.wdl)
	}
}

func (l *link) read(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for {
		now := time.Now()
		switch {
		case l.rclosed:
			return 0, net.ErrClosed
		case !l.rdl.IsZero() && !now.Before(l.rdl):
			return 0, os.ErrDeadlineExceeded
		case len(b) == 0:
			return 0, nil
		}
		l.admit(now)
		if n := min(len(b), l.ready); n > 0 {
			for off := 0; off < n; {
				s := &l.transit[0]
				c := copy(b[off:n], s.b[l.readOff:])
				off += c
				l.readOff += c
				if l.readOff == len(s.b) {
					if len(l.queue) == 0 && cap(l.queue) < cap(s.b) && cap(s.b) <= DefaultQueue {
						l.queue = s.b[:0]
					}
					*s = segment{}
					if len(l.transit) == 1 {
						l.transit = l.transit[:0]
					} else {
						l.transit = l.transit[1:]
					}
					l.readOff = 0
					l.pending--
				}
			}
			l.ready -= n
			l.flight -= n
			l.cond.Broadcast()
			return n, nil
		}
		if len(l.transit) == 0 && len(l.queue) == 0 && l.wclosed {
			return 0, io.EOF
		}
		var next time.Time
		if len(l.transit) > 0 {
			next = l.transit[0].at
		}
		l.wait(earliest(next, l.rdl))
	}
}

// closeWriter ends the writing side: a Write under way returns, what was written still goes through.
func (l *link) closeWriter() {
	l.mu.Lock()
	l.wclosed = true
	l.cond.Broadcast()
	l.mu.Unlock()
}

// closeReader ends the reading side: what was on its way is dropped, and the pump stops.
func (l *link) closeReader() {
	l.mu.Lock()
	l.rclosed = true
	l.queue, l.transit = nil, nil
	l.flight, l.ready, l.pending, l.readOff = 0, 0, 0, 0
	l.cond.Broadcast()
	l.mu.Unlock()
	<-l.pumped
}

type conn struct {
	in, out       *link
	local, remote addr
	closed        atomic.Bool
}

func (c *conn) Read(b []byte) (int, error)  { return c.in.read(b) }
func (c *conn) Write(b []byte) (int, error) { return c.out.write(b) }

// CloseWrite lets the peer read queued bytes through EOF while the reverse direction stays open.
func (c *conn) CloseWrite() error {
	c.out.closeWriter()
	return nil
}

// Close drains outbound bytes, drops incoming bytes and returns net.ErrClosed on repeat.
func (c *conn) Close() error {
	if !c.closed.CompareAndSwap(false, true) {
		return net.ErrClosed
	}
	c.out.closeWriter()
	c.in.closeReader()
	return nil
}

func (c *conn) LocalAddr() net.Addr  { return c.local }
func (c *conn) RemoteAddr() net.Addr { return c.remote }

func (c *conn) SetDeadline(t time.Time) error {
	_ = c.SetReadDeadline(t)
	return c.SetWriteDeadline(t)
}

func (l *link) setDeadline(deadline *time.Time, t time.Time) error {
	l.mu.Lock()
	*deadline = t
	l.cond.Broadcast()
	l.mu.Unlock()
	return nil
}

func (c *conn) SetReadDeadline(t time.Time) error  { return c.in.setDeadline(&c.in.rdl, t) }
func (c *conn) SetWriteDeadline(t time.Time) error { return c.out.setDeadline(&c.out.wdl, t) }

type addr string

func (addr) Network() string  { return "netshape" }
func (a addr) String() string { return string(a) }
