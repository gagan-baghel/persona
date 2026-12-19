// Package streams multiplexes byte-windowed RPC streams with negotiated directional EOF.
package streams

import (
	"container/list"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/rpc"
)

// Events between the two Muxes.
const (
	EventData  = "stream.data"
	EventAck   = "stream.ack"
	EventClose = "stream.close"
	EventEOF   = "stream.eof"
)

// HalfCloseConn is a stream endpoint that can deliver EOF to its reader while still accepting bytes to send.
type HalfCloseConn interface {
	io.ReadWriteCloser
	CloseWrite() error
}

const (
	chunk = 32 << 10
	// window bounds unacknowledged bytes in each direction.
	window = 512 << 10
	// goneFor fences IDs closed before a slow dial completes.
	goneFor = 2 * time.Minute
	// maxGone bounds the ids remembered; the oldest go first.
	maxGone = 1024
)

// goneID is an id the peer closed or wrote to while this side held no stream by it.
type goneID struct {
	id     string
	at     time.Time
	closed bool // the peer closed it (data alone only means this side answered it once)
}

// Mux holds the streams of one RPC connection.
type Mux struct {
	send func(event string, params any) error

	mu      sync.Mutex
	streams map[string]*stream // includes IDs reserved until their last control send returns
	active  int
	closed  bool
	gone    map[string]*list.Element
	expiry  list.List // oldest first, elements hold *goneID
}

// New makes a Mux with send bound to one connection (normally rpc.Peer.Notify). The sender
// can return rpc.NotSent for an ACK it refused before writing any bytes.
func New(send func(event string, params any) error) *Mux {
	return &Mux{send: send, streams: map[string]*stream{}}
}

type stream struct {
	id     string
	prefix string // prefix of the common stream.data JSON object
	m      *Mux

	mu            sync.Mutex
	cond          sync.Cond
	inflight      int        // bytes sent and not yet acknowledged
	queue         chunkQueue // bytes from the peer, not yet written to conn
	queued        int
	credit        int // delivered bytes waiting for an ACK
	creditTimer   *time.Timer
	creditDue     time.Time // earliest flush of the current batch
	creditRetry   time.Duration
	sendingCredit bool
	afterCredit   func() // retires the ID after an admitted ACK returns
	peerDone      bool   // the peer sent close: write what is queued, then close conn
	aborted       bool   // window exceeded in Event: finish runs in its own goroutine
	done          bool   // finished: nothing more is read, written or sent
	conn          io.ReadWriteCloser

	halfConn     HalfCloseConn
	peerEOF      bool // the peer sent its last byte
	readDone     bool // local EOF sent to the peer
	writeDone    bool // peer EOF delivered to conn
	reportClosed bool // the dialing node reports completion to its manager
}

type dataMsg struct {
	ID    string `json:"id"`
	Data  []byte `json:"data,omitempty"`
	N     int    `json:"n,omitempty"`
	Err   string `json:"error,omitempty"`
	Abort bool   `json:"abort,omitempty"`
}

type closeMode uint8

const (
	closeLocal closeMode = iota
	closePeer
	abortPeer
	sendFailed
)

// Open reserves an ID before dialing and refuses unexpired early closes.
func (m *Mux) Open(id string) error {
	if id == "" {
		return errors.New("streams: empty stream id")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return errors.New("streams: connection closed")
	}
	if m.streams[id] != nil {
		return errors.New("streams: " + id + " is already open")
	}
	if e := m.gone[id]; e != nil {
		g := e.Value.(*goneID)
		if g.closed && time.Since(g.at) < goneFor {
			return errors.New("streams: " + id + " was closed before it opened")
		}
		m.expiry.Remove(e)
		delete(m.gone, id)
	}
	s := &stream{id: id, prefix: dataPrefix(id), m: m}
	s.cond.L = &s.mu
	m.streams[id] = s
	m.active++
	return nil
}

// markGoneLocked evicts in expiry order and reuses the oldest record at capacity.
func (m *Mux) markGoneLocked(id string, closed bool) bool {
	for e := m.expiry.Front(); e != nil; e = m.expiry.Front() {
		g := e.Value.(*goneID)
		if time.Since(g.at) < goneFor {
			break
		}
		delete(m.gone, g.id)
		m.expiry.Remove(e)
	}
	if e := m.gone[id]; e != nil {
		if g := e.Value.(*goneID); closed && !g.closed {
			g.closed, g.at = true, time.Now()
			m.expiry.MoveToBack(e)
		}
		return false
	}
	if m.gone == nil {
		m.gone = make(map[string]*list.Element)
	}
	var e *list.Element
	if len(m.gone) == maxGone {
		e = m.expiry.Front()
		delete(m.gone, e.Value.(*goneID).id)
		m.expiry.MoveToBack(e)
	} else {
		e = m.expiry.PushBack(new(goneID))
	}
	*e.Value.(*goneID) = goneID{id: id, at: time.Now(), closed: closed}
	m.gone[id] = e
	return true
}

func (m *Mux) lookup(id string) *stream {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.streams[id]
}

// Start pumps stream id to and from conn with legacy full-close semantics. It returns at once.
func (m *Mux) Start(id string, conn io.ReadWriteCloser) {
	m.start(id, conn, nil, false)
}

// StartHalfClose delivers negotiated TCP FINs. reportClosed retires the dialing node’s tracking.
func (m *Mux) StartHalfClose(id string, conn HalfCloseConn, reportClosed bool) {
	m.start(id, conn, conn, reportClosed)
}

func (m *Mux) start(id string, conn io.ReadWriteCloser, halfConn HalfCloseConn, reportClosed bool) {
	if s := m.lookup(id); s != nil {
		s.mu.Lock()
		if !s.done && !s.aborted && s.conn == nil {
			s.conn, s.halfConn, s.reportClosed = conn, halfConn, reportClosed
			s.mu.Unlock()
			go s.read()
			go s.write()
			return
		}
		s.mu.Unlock()
	}
	_ = conn.Close()
}

// Abort ends stream id from this side (the dial failed, the caller went away), telling the peer.
func (m *Mux) Abort(id string, why error) {
	if s := m.lookup(id); s != nil {
		s.finish(why, abortPeer)
	}
}

// Event takes the Mux's events off the RPC connection; it reports whether event was one. It never blocks.
func (m *Mux) Event(event string, params json.RawMessage) bool {
	switch event {
	case EventData, EventAck, EventClose, EventEOF:
	default:
		return false
	}
	var p dataMsg
	if !decodeMessage(event, params, &p) {
		return true
	}
	m.mu.Lock()
	s := m.streams[p.ID]
	if s == nil {
		// Fence early closes and answer unknown data once without blocking the RPC reader.
		tell := p.ID != "" && !m.closed && event != EventAck && m.markGoneLocked(p.ID, event == EventClose) && event != EventClose
		m.mu.Unlock()
		releaseChunk(p.Data)
		if tell {
			go m.sendClose(nil, dataMsg{ID: p.ID, Err: "streams: no such stream", Abort: event == EventEOF})
		}
		return true
	}
	m.mu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	switch event {
	case EventData:
		if len(p.Data) == 0 || s.done || s.peerDone || s.aborted || s.peerEOF {
			releaseChunk(p.Data)
			return true
		}
		if len(p.Data) > window-s.queued {
			releaseChunk(p.Data)
			s.abortLocked()
			go s.finish(errors.New("streams: window exceeded"), abortPeer)
			return true
		}
		s.queue.push(p.Data)
		s.queued += len(p.Data)
		if s.queue.count == 1 {
			s.cond.Broadcast()
		}
	case EventAck:
		if p.N > 0 {
			waiting := s.inflight > window-chunk
			s.inflight = max(0, s.inflight-p.N)
			if waiting {
				s.cond.Broadcast()
			}
		}
	case EventClose:
		s.peerDone = true
		if p.Abort {
			s.abortLocked()
		}
		s.cond.Broadcast()
		if p.Abort || s.writeDone {
			go s.finish(nil, closeLocal)
		}
	case EventEOF:
		s.peerEOF = true
		s.cond.Broadcast()
	}
	return true
}

// CloseAll ends every stream without telling the peer (the RPC connection is gone).
func (m *Mux) CloseAll() {
	m.mu.Lock()
	m.closed = true
	all := m.streams
	m.streams, m.gone = nil, nil
	m.active = 0
	m.expiry.Init()
	m.mu.Unlock()
	for _, s := range all {
		s.finish(nil, closeLocal)
	}
}

// Len reports the open streams that count toward admission.
func (m *Mux) Len() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.active
}

// read sends what conn says to the peer, holding back while a window's worth is unacknowledged.
func (s *stream) read() {
	buf := chunkBuffers.Get().(*[chunk]byte)
	defer chunkBuffers.Put(buf)
	for {
		n, err := s.conn.Read(buf[:])
		if n > 0 {
			s.mu.Lock()
			for s.inflight+n > window && !s.done && !s.aborted && !s.peerDone {
				s.cond.Wait()
			}
			if s.done || s.aborted || s.peerDone {
				s.mu.Unlock()
				return
			}
			s.inflight += n
			s.mu.Unlock()
			if !s.send(EventData, s.dataParams(buf[:n])) {
				return
			}
		}
		if err == nil {
			continue
		}
		if !errors.Is(err, io.EOF) {
			s.finish(err, abortPeer)
		} else if s.halfConn == nil {
			s.finish(nil, closePeer)
		} else {
			s.mu.Lock()
			closed := s.done || s.peerDone
			s.mu.Unlock()
			if !closed && s.send(EventEOF, dataMsg{ID: s.id}) {
				s.halfDone(true)
			}
		}
		return
	}
}

// write delivers queued bytes and only then applies the peer's EOF or close.
func (s *stream) write() {
	for {
		s.mu.Lock()
		for s.queue.count == 0 && !s.peerDone && !s.done && !s.aborted && !(s.peerEOF && s.halfConn != nil) {
			s.cond.Wait()
		}
		if s.done || s.aborted {
			s.mu.Unlock()
			return
		}
		if s.queue.count == 0 {
			// An ordered EOF still needs its CloseWrite when a graceful close follows it.
			half := s.halfConn != nil && s.peerEOF
			s.mu.Unlock()
			if !half {
				s.finish(nil, closeLocal)
			} else if err := s.halfConn.CloseWrite(); err != nil {
				s.finish(err, abortPeer)
			} else {
				s.halfDone(false)
			}
			return
		}
		b := s.queue.pop()
		s.queued -= len(b)
		s.mu.Unlock()
		n, err := s.conn.Write(b[:len(b):len(b)])
		releaseChunk(b)
		if err == nil && n != len(b) {
			err = io.ErrShortWrite
		}
		if err != nil {
			s.finish(err, abortPeer)
			return
		}
		s.mu.Lock()
		if s.aborted || s.done {
			s.mu.Unlock()
			return
		}
		if s.peerDone {
			s.mu.Unlock()
			continue // finish writing bytes already accepted from the peer
		}
		first := s.credit == 0
		s.credit += n
		if s.sendingCredit || s.creditRetry > 0 {
			s.mu.Unlock()
			continue
		}
		if s.queued == 0 || s.credit >= window/4 {
			if s.creditTimer != nil {
				s.creditTimer.Stop()
			}
			s.sendCreditLocked()
			continue
		}
		// Credit must reach the peer even if the next local write blocks.
		if first {
			s.scheduleCreditLocked(creditDelay)
		}
		s.mu.Unlock()
	}
}

const creditDelay = 2 * time.Millisecond

func (s *stream) scheduleCreditLocked(delay time.Duration) {
	s.creditDue = time.Now().Add(delay)
	if s.creditTimer == nil {
		s.creditTimer = time.AfterFunc(delay, s.flushCredit)
	} else {
		s.creditTimer.Reset(delay)
	}
}

func (s *stream) flushCredit() {
	s.mu.Lock()
	if s.aborted || s.done || s.peerDone {
		s.credit = 0
		s.mu.Unlock()
		return
	}
	// Stop cannot recall an AfterFunc callback already waiting for this lock.
	if s.credit == 0 || s.sendingCredit || time.Now().Before(s.creditDue) {
		s.mu.Unlock()
		return
	}
	s.sendCreditLocked()
}

// sendCreditLocked releases mu before calling the transport, which may reenter the mux.
func (s *stream) sendCreditLocked() {
	credit := s.credit
	s.credit = 0
	s.sendingCredit = true
	s.mu.Unlock()
	err := s.m.send(EventAck, dataMsg{ID: s.id, N: credit})
	s.mu.Lock()
	s.sendingCredit = false
	if !s.done && !s.aborted && !s.peerDone {
		switch {
		case err == nil:
			s.creditRetry = 0
		case retryCredit(err):
			// The transport refused this batch before writing it. It is still owed in full.
			s.credit += credit
			s.creditRetry = min(max(creditDelay, 2*s.creditRetry), 250*time.Millisecond)
			err = nil
		}
		if err == nil && s.credit > 0 {
			s.scheduleCreditLocked(max(creditDelay, s.creditRetry))
		}
	}
	after := s.afterCredit
	s.afterCredit = nil
	s.mu.Unlock()
	if after != nil {
		after()
	}
	if err != nil {
		s.finish(err, sendFailed)
	}
}

func retryCredit(err error) bool {
	return errors.Is(err, rpc.ErrNotSent) && !errors.Is(err, rpc.ErrClosed) && !errors.Is(err, net.ErrClosed) &&
		!errors.Is(err, io.ErrClosedPipe) && !errors.Is(err, io.EOF) && !errors.Is(err, rpc.ErrMessageTooLarge)
}

// An ambiguous send failure retires the stream without replaying data or credit.
func (s *stream) send(event string, params any) bool {
	if err := s.m.send(event, params); err != nil {
		s.finish(err, sendFailed)
		return false
	}
	return true
}

// halfDone keeps the stream open until the outgoing EOF is sent and the incoming EOF reaches the local socket.
func (s *stream) halfDone(read bool) {
	s.mu.Lock()
	if read {
		s.readDone = true
	} else {
		s.writeDone = true
	}
	closed, complete := s.peerDone && s.writeDone, s.readDone && s.writeDone
	s.mu.Unlock()
	if complete && s.reportClosed {
		s.finish(nil, closePeer)
	} else if closed || complete {
		s.finish(nil, closeLocal)
	}
}

func (s *stream) abortLocked() {
	s.aborted = true
	s.discardLocked()
}

func (s *stream) discardLocked() {
	s.queue, s.queued, s.credit = chunkQueue{}, 0, 0
	if s.creditTimer != nil {
		s.creditTimer.Stop()
	}
}

// finish ends the stream once and reports the close if requested and the peer has not already closed.
func (s *stream) finish(why error, mode closeMode) {
	s.mu.Lock()
	// Only the writer may retire a gracefully closed stream with accepted bytes still queued.
	if s.done || s.peerDone && (mode == sendFailed || mode == closePeer && !s.writeDone) {
		s.mu.Unlock()
		return
	}
	s.done = true
	peerDone, conn := s.peerDone, s.conn
	s.m.mu.Lock()
	if !s.m.closed {
		s.m.active--
	}
	s.m.mu.Unlock()
	s.discardLocked()
	s.cond.Broadcast()
	s.mu.Unlock()

	if conn != nil {
		_ = conn.Close()
	}
	var msg *dataMsg
	if mode != closeLocal && !peerDone {
		msg = &dataMsg{ID: s.id, Abort: s.halfConn != nil && (mode == abortPeer || mode == sendFailed)}
		if why != nil {
			msg.Err = why.Error()
		}
	}
	s.mu.Lock()
	if s.sendingCredit {
		s.afterCredit = func() { s.retire(msg) }
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	s.retire(msg)
}

// An ID with an outstanding ACK stays reserved until its close can be sent.
func (s *stream) retire(msg *dataMsg) {
	if msg != nil {
		s.m.sendClose(s, *msg)
	}
	s.m.mu.Lock()
	delete(s.m.streams, s.id)
	s.m.mu.Unlock()
}

// Admit the close only while this connection still owns the original reservation.
// A nil stream is the asynchronous reply for an unknown ID.
func (m *Mux) sendClose(s *stream, msg dataMsg) {
	m.mu.Lock()
	current := !m.closed && m.streams[msg.ID] == s
	m.mu.Unlock()
	if current {
		_ = m.send(EventClose, msg)
	}
}
