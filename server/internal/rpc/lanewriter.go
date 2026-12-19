package rpc

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"math/bits"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// laneWriter schedules one physical writer across four independently admitted traffic classes.
type laneWriter struct {
	w          io.Writer
	closed     <-chan struct{} // the peer's
	fail       func(error)     // closes the peer: a write failed, or the other side broke the protocol
	filter     func([]byte) []byte
	writeLimit func() int    // recheck the peer budget after a rewrite
	wrote      *atomic.Int64 // when a write last went through (Peer.LastWrite); nil: not kept

	mu      sync.Mutex
	wake    chan struct{}     // 1: lines queued, credit or an acknowledgement due
	busy    bool              // a write is under way
	active  [laneCount]uint16 // incomplete slots present in the current physical batch
	err     error             // why the writer stopped; nil while it goes on
	lanes   [laneCount]laneQueue
	seq     uint64 // the last data frame numbered
	ackDue  uint64 // the reader has read every frame with credit through this one, and wants it acknowledged
	ackAt   uint32 // when it read it (clockMS)
	ackSent uint64
	win     creditWindow
	totals  [laneCount]laneTotals

	highFrames     int       // interactive or event frames sent while bulk waits, capped at highFramesBeforeBulk
	lastUncredited uint64    // latest event or interactive answer put on the transport without waiting for credit
	ackAdvanced    time.Time // when the peer last acknowledged new data, on any lane

	// Keep unacknowledged frames for replay, and track the last sequence discarded at a retention limit.
	keep         bool
	kept         []keptFrame
	keptBytes    int
	gapThrough   uint64
	ackedThrough uint64
	allDue       uint64
	allAt        uint32
	allSent      uint64
	allWaiting   bool // a write for the acknowledgement of every frame read is due (ackAll)
	gen          uint64
	lost         bool
	resend       int
	resent       int64      // frames written again, every resume together
	held         []*outLine // lines whose last frame went with a write that failed, until written again (run)
	lose         func(err error, gen uint64) bool
}

// keptFrame is a data frame kept for a resume, its header and payload. Frames after a gap are kept on: once the other
// side acknowledges the gap, the connection is resumable again. start: the frame is its line's first (replay.go
// puts the lines the other side never read back together from their frames).
type keptFrame struct {
	seq   uint64
	b     []byte
	at    time.Time
	start bool
}

// A pending bulk frame gets one turn after this many interactive or event frames. Control always goes first.
const highFramesBeforeBulk = 8

// laneSlots is how many lines of one lane may be in progress at once (laneQueue.slots); a frame's slot says which.
const laneSlots = 16

var newline = []byte("\n")

var errSequenceExhausted = fmt.Errorf("%w: frame sequence exhausted", ErrFrame)

type laneQueue struct {
	lines []*outLine  // waiting or in progress, in turn order
	next  int         // whose turn it is
	slots uint16      // slots in use, one bit each
	fifo  bool        // every queued line is short and uncredited
	one   [1]*outLine // avoid an allocation for isolated writes
}

type laneTotals struct {
	frames  int64
	maxWait time.Duration
}

type outLine struct {
	group        *writeGroup
	charge       int64  // original line bytes reserved by its caller
	b            []byte // the line; once it starts, as it goes out: filtered, its newline dropped
	off          int    // written so far
	lane         Lane
	credit       bool // it waits for credit (route)
	slot         uint16
	started      bool
	keepOriginal bool // LineWritten retains the original through physical completion
	hint         int  // last rewritten body size when the first frame was deferred
	queued       time.Time
	done         chan error // told once: nil when the last frame is written, or why it never will be
}

func (l *outLine) release() {
	if l.group != nil {
		l.group.release(l.charge)
	}
}

func (l *outLine) finish(err error) { l.release(); l.done <- err }

func newLaneWriter(w io.Writer, closed <-chan struct{}, fail func(error), filter func([]byte) []byte) *laneWriter {
	return &laneWriter{w: w, closed: closed, fail: fail, filter: filter, wake: make(chan struct{}, 1), win: newCreditWindow(), resend: -1}
}

func (lw *laneWriter) poke() {
	select {
	case lw.wake <- struct{}{}:
	default:
	}
}

// enqueue records any wait for the writer and, for a control line, the uncredited traffic already ahead of it.
func (lw *laneWriter) enqueue(l *outLine) (observation writeObservation, err error) {
	lw.mu.Lock()
	defer lw.mu.Unlock()
	if lw.err != nil {
		return observation, lw.err
	}
	if _, closed := tryReceive(lw.closed); closed {
		return observation, ErrClosed
	}
	q := &lw.lanes[l.lane]
	empty := len(q.lines) == 0
	observation.delayed = !empty || lw.busy
	if !observation.delayed {
		for i := range lw.lanes {
			if len(lw.lanes[i].lines) > 0 {
				observation.delayed = true
				break
			}
		}
	}
	if l.lane == LaneControl && lw.lastUncredited > lw.ackedThrough {
		observation.writer = lw
		observation.acked, observation.ahead = lw.ackedThrough, lw.lastUncredited
	}
	if empty {
		q.lines = q.one[:0]
		q.fifo = true
	}
	q.fifo = q.fifo && !l.credit && l.left() <= framePayloadMax
	q.lines = append(q.lines, l)
	if empty || !q.fifo {
		lw.poke()
	}
	return observation, nil
}

// withdraw takes l back if none of it went out yet.
func (lw *laneWriter) withdraw(l *outLine) bool {
	lw.mu.Lock()
	defer lw.mu.Unlock()
	if !l.started && lw.lanes[l.lane].drop(l) {
		l.release()
		return true
	}
	return false
}

// drop takes l out of the turn order, which goes on with the line after it.
func (q *laneQueue) drop(l *outLine) bool {
	i := slices.Index(q.lines, l)
	if i < 0 {
		return false
	}
	if i == 0 {
		q.lines[0] = nil
		q.lines = q.lines[1:]
	} else {
		q.lines = slices.Delete(q.lines, i, i+1)
	}
	q.one[0] = nil
	if i < q.next {
		q.next--
	}
	if q.next >= len(q.lines) {
		q.next = 0
	}
	if len(q.lines) == 0 {
		q.lines = nil
	}
	return true
}

// ack asks for an acknowledgement of every frame read through seq, read at at (clockMS).
func (lw *laneWriter) ack(seq uint64, at uint32) {
	lw.mu.Lock()
	if seq > lw.ackDue {
		lw.ackDue, lw.ackAt = seq, at
		lw.poke()
	}
	lw.mu.Unlock()
}

// Coalesce resume acknowledgements but flush them even when no outgoing data is queued.
func (lw *laneWriter) ackAll(seq uint64, at uint32) {
	lw.mu.Lock()
	defer lw.mu.Unlock()
	if seq <= lw.allDue {
		return
	}
	lw.allDue, lw.allAt = seq, at
	if !lw.allWaiting {
		lw.allWaiting = true
		time.AfterFunc(allAckDelay, func() {
			lw.mu.Lock()
			lw.allWaiting = false
			lw.mu.Unlock()
			lw.poke()
		})
	}
}

var allAckDelay = 500 * time.Millisecond

func (lw *laneWriter) acked(seq uint64, at uint32) error {
	lw.mu.Lock()
	defer lw.mu.Unlock()
	if seq > lw.seq {
		return fmt.Errorf("%w: acknowledges frame %d, %d sent", ErrFrame, seq, lw.seq)
	}
	now := time.Now()
	lw.dropKeptLocked(seq, now)
	lw.win.acked(seq, at, now)
	if len(lw.lanes[LaneInteractive].lines)+len(lw.lanes[LaneBulk].lines) > 0 { // what may wait for credit
		lw.poke()
	}
	return nil
}

func (lw *laneWriter) run() {
	buf := make([]byte, 0, frameMax)
	var finished []*outLine
	for {
		if _, closed := tryReceive(lw.closed); closed {
			lw.stop(ErrClosed)
			return
		}
		lw.mu.Lock()
		var batch []byte
		if !lw.lost && lw.err == nil {
			if lw.resend >= 0 && lw.resend < len(lw.kept) {
				// In-progress slots and held replies can depend on this replay.
				for i := range lw.lanes {
					lw.active[i] = lw.lanes[i].slots
				}
				batch, finished = lw.resendLocked(buf[:0]), finished[:0]
			} else {
				lw.resend = -1
				lw.releaseHeldLocked()
				batch, finished = lw.fillLocked(buf[:0], finished[:0], time.Now())
			}
		}
		if len(batch) == 0 {
			err := lw.err
			lw.mu.Unlock()
			if err != nil {
				lw.stop(err)
				if err == errSequenceExhausted && lw.fail != nil {
					lw.fail(err)
				}
				return
			}
			select {
			case <-lw.wake:
			case <-lw.closed:
				lw.stop(ErrClosed)
				return
			}
			continue
		}
		w, gen := lw.w, lw.gen
		lw.busy = true
		lw.mu.Unlock()
		err := writeWhole(w, batch)
		if err == nil && lw.wrote != nil {
			lw.wrote.Store(time.Now().UnixNano())
		}
		resuming := err != nil && lw.lose != nil && lw.lose(err, gen)
		lw.mu.Lock()
		lw.busy = false
		if resuming && lw.err == nil {
			// Complete these lines only after their retained frames are replayed or the peer closes.
			lw.held = append(lw.held, finished...)
			err = nil
		} else {
			doneErr := droppedWith(err)
			for _, l := range finished {
				l.finish(doneErr)
			}
			if err == nil && lw.err == nil && lw.resend < 0 {
				lw.releaseHeldLocked()
			}
		}
		clear(finished)
		lw.mu.Unlock()
		if err != nil {
			lw.stop(err)
			lw.fail(err)
			return
		}
	}
}

// releaseHeldLocked completes lines held across a lost transport once nothing remains to resend.
func (lw *laneWriter) releaseHeldLocked() {
	for _, l := range lw.held {
		l.finish(nil)
	}
	lw.held = nil
}

func (lw *laneWriter) stop(err error) {
	lw.mu.Lock()
	defer lw.mu.Unlock()
	lw.stopLocked(err)
}

// A filter can call Close under the scheduler lock; finish transport cleanup outside that call.
func (lw *laneWriter) closeTransport() {
	finish := func() {
		w, busy := lw.w, lw.busy
		lw.stopLocked(ErrClosed)
		lw.mu.Unlock()
		if busy {
			interruptWrite(w)
		}
	}
	if lw.mu.TryLock() {
		finish()
	} else {
		go func() { lw.mu.Lock(); finish() }()
	}
}

func (lw *laneWriter) stopLocked(err error) {
	if lw.err == nil {
		lw.err = err
	}
	for i := range lw.lanes {
		q := &lw.lanes[i]
		for _, l := range q.lines {
			if l.started && lw.busy && lw.active[i]&(1<<l.slot) != 0 {
				lw.held = append(lw.held, l)
			} else if l.started {
				l.finish(droppedWith(lw.err))
			} else {
				l.finish(NotSent(lw.err)) // none of it went out
			}
		}
		*q = laneQueue{}
	}
	if !lw.busy {
		for _, l := range lw.held {
			l.finish(droppedWith(lw.err))
		}
		lw.held = nil
	}
	lw.kept, lw.keptBytes = nil, 0
}

// Bound the whole batch and the credited bytes in it, so coalescing cannot strand slow-link pings.
func (lw *laneWriter) fillLocked(batch []byte, finished []*outLine, now time.Time) ([]byte, []*outLine) {
	lw.active = [laneCount]uint16{}
	batch = lw.acksLocked(batch)
	creditBudget := frameMax
	if lw.win.rate > 0 {
		creditBudget = frameHeader + lw.win.frameSize()
	}
	creditBytes := 0
	for {
		if lw.seq == ^uint64(0) {
			lw.err = errSequenceExhausted
			break
		}
		l, n := lw.pickLocked(frameMax-len(batch), creditBudget-creditBytes, len(batch) == 0, now)
		if l == nil {
			break
		}
		lw.seq++
		fin := l.off+n == len(l.b)
		at := len(batch)
		batch = append(batch, make([]byte, frameHeader)...)
		putHead(batch[at:], frameHead{kind: frameData, lane: l.lane, fin: fin, slot: l.slot, size: n, seq: lw.seq})
		batch = append(batch, l.b[l.off:l.off+n]...)
		if frame := lw.keepLocked(lw.seq, batch[at:], now); frame != nil {
			frame.start = l.off == 0
		}
		l.off += n
		lw.totals[l.lane].frames++
		switch {
		case l.lane == LaneBulk || len(lw.lanes[LaneBulk].lines) == 0:
			lw.highFrames = 0
		case l.lane != LaneControl && lw.highFrames < highFramesBeforeBulk:
			lw.highFrames++
		}
		if !l.credit && (l.lane == LaneEvents || l.lane == LaneInteractive) {
			lw.lastUncredited = lw.seq
		}
		if l.credit {
			lw.win.wrote(lw.seq, n, now, n == lw.most(l))
			creditBytes += frameHeader + n
		}
		if fin {
			q := &lw.lanes[l.lane]
			q.slots &^= 1 << l.slot
			q.drop(l)
			finished = append(finished, l)
		} else {
			lw.active[l.lane] |= 1 << l.slot
		}
	}
	return batch, finished
}

// Share a lane between short lines and its oldest long line; a stalled request must let an uncredited reply pass.
func (lw *laneWriter) pickLocked(room, creditRoom int, first bool, now time.Time) (*outLine, int) {
	order := [laneCount]Lane{LaneControl, LaneInteractive, LaneEvents, LaneBulk}
	if lw.highFrames >= highFramesBeforeBulk {
		order = [laneCount]Lane{LaneControl, LaneBulk, LaneInteractive, LaneEvents}
	}
choose:
	for _, lane := range order {
		q := &lw.lanes[lane]
		if len(q.lines) == 0 {
			continue
		}
		if q.fifo && lw.filter == nil {
			// Every queued line completes in a single uncredited frame, so slot zero is free between writes.
			l := q.lines[0]
			body := bytes.TrimSuffix(l.b, newline)
			if !first && frameHeader+len(body) > room {
				return nil, 0
			}
			l.b, l.started, l.slot = body, true, 0
			lw.totals[lane].maxWait = max(lw.totals[lane].maxWait, now.Sub(l.queued))
			return l, len(body)
		}
		var long, beside *outLine
		if !q.fifo {
			long = q.long(lw.most, false)
		}
		if long != nil && long.credit && !lw.win.room(min(long.left(), lw.most(long))) {
			// An uncredited reply can progress beside a credit-stalled request.
			beside = q.long(lw.most, true)
		}
		for k, i := 0, q.next; k < len(q.lines); k++ {
			l := q.lines[i]
			i++
			if i == len(q.lines) {
				i = 0
			}
			most, left := lw.most(l), l.left()
			if l != long && l != beside && left > most {
				continue // a long line behind the one going out
			}
			if !l.started && q.slots == 1<<laneSlots-1 {
				continue // every slot is busy with a line in progress: this one waits for its turn
			}
			n := min(left, most)
			var filtered []byte
			if !l.started && lw.filter != nil {
				if !first && (frameHeader+n > room || l.credit && frameHeader+n > creditRoom) {
					return nil, 0 // filter the deferred line with the rules in effect in its next batch
				}
				if l.hint == 0 && l.credit && !lw.win.canSend(n) {
					continue
				}
				var err error
				input := l.b
				// A deferred line is filtered again at dispatch, when the rules may have changed.
				// Give speculative filters their own bytes, including filters that rewrite in place.
				competing := long != nil && l != long && l != beside
				if l.keepOriginal || competing || !first && frameHeader+most > room ||
					l.credit && (!lw.win.room(most) || !first && frameHeader+most > creditRoom) {
					input = bytes.Clone(input)
				}
				filtered, err = lw.filterLine(input)
				if err != nil {
					q.drop(l)
					l.finish(err)
					goto choose
				}
				l.hint = len(bytes.TrimSuffix(filtered, newline))
				if l.hint > most && l != long && l != beside {
					q.fifo = false
					if competing {
						goto choose
					}
				}
				n = min(l.hint, most)
			}
			if l.credit && !lw.win.canSend(n) {
				continue // an uncredited line of the lane can still go
			}
			if !first && (frameHeader+n > room || l.credit && frameHeader+n > creditRoom) {
				return nil, 0 // the next frame in priority goes first in the next write
			}
			if !l.started {
				if lw.filter != nil {
					l.commitFilter(filtered)
				}
				l.b = bytes.TrimSuffix(l.b, newline)
				n = min(len(l.b), most)
				l.slot = uint16(bits.TrailingZeros16(^q.slots)) // a free one: not every slot is busy (above)
				q.slots |= 1 << l.slot
				l.started = true
				lw.totals[lane].maxWait = max(lw.totals[lane].maxWait, now.Sub(l.queued))
			}
			q.next = i
			return l, n
		}
	}
	return nil, 0
}

func (lw *laneWriter) filterLine(line []byte) (b []byte, err error) {
	defer catchWritePanic(&err)
	b = lw.filter(line)
	if lw.writeLimit != nil {
		if limit := lw.writeLimit(); limit > 0 && len(b) > limit {
			return nil, writeLimitError{size: len(b), limit: limit}
		}
	}
	return b, nil
}

// Admission accounts for the replacement only when its first frame commits.
func (l *outLine) commitFilter(b []byte) {
	if l.group != nil {
		charge := int64(len(b))
		if len(b) > 0 && len(l.b) > 0 && &b[0] == &l.b[0] {
			charge = max(charge, l.charge)
		} else if l.keepOriginal {
			charge += l.charge
		}
		if charge != l.charge {
			l.group.adjust(charge - l.charge)
			l.charge = charge
		}
	}
	l.b = b
}

// left is what of l is still to go; before it starts, before filter, which may change it a little: a hint is enough.
func (l *outLine) left() int {
	if l.started {
		return len(l.b) - l.off
	}
	if l.hint > 0 {
		return l.hint
	}
	return len(bytes.TrimSuffix(l.b, newline))
}

func (q *laneQueue) long(most func(*outLine) int, uncredited bool) *outLine {
	var oldest *outLine
	for _, l := range q.lines {
		if uncredited && l.credit {
			continue
		}
		if l.started {
			return l // a line started and not through is a long one: a short one starts and ends in one frame
		}
		if oldest == nil && l.left() > most(l) {
			oldest = l
		}
	}
	return oldest
}

// LaneStats is a framed connection's writer as it is now (Peer.LaneStats).
type LaneStats struct {
	Framed   bool // this side's output is framed
	Lanes    [laneCount]LaneCounters
	Window   int           // bytes of the lanes with credit (interactive, bulk) that may be in flight
	InFlight int           // those sent and not acknowledged
	RTT      time.Duration // the latest round trip of such a frame
	Queued   time.Duration // how long the latest such frame spent queued on its way
	// Keep unacknowledged frames for replay, and track the last sequence discarded at a retention limit.
	Resume bool
	Kept   int
	Resent int64
}

// LaneCounters reports queue depth, throughput and maximum wait for one lane.
type LaneCounters struct {
	QueuedFrames int
	QueuedBytes  int64
	SentFrames   int64
	MaxWait      time.Duration
}

// String reports per-lane counters in priority order.
func (s LaneStats) String() string {
	if !s.Framed {
		return "lanes=off"
	}
	var queued, size, wait, sent [laneCount]string
	for i, c := range s.Lanes {
		queued[i] = fmt.Sprint(c.QueuedFrames)
		size[i] = sizeText(c.QueuedBytes)
		wait[i] = c.MaxWait.Round(time.Millisecond).String()
		sent[i] = fmt.Sprint(c.SentFrames)
	}
	line := fmt.Sprintf("lanes=on queued=%s bytes=%s maxwait=%s sent=%s window=%s inflight=%s rtt=%s queued=%s",
		strings.Join(queued[:], "/"), strings.Join(size[:], "/"), strings.Join(wait[:], "/"), strings.Join(sent[:], "/"),
		sizeText(int64(s.Window)), sizeText(int64(s.InFlight)), s.RTT.Round(time.Millisecond), s.Queued.Round(time.Millisecond))
	if s.Resume {
		line += fmt.Sprintf(" resume=on kept=%s resent=%d", sizeText(int64(s.Kept)), s.Resent)
	}
	return line
}

func sizeText(n int64) string {
	switch {
	case n >= 10<<20:
		return fmt.Sprintf("%dMiB", n>>20)
	case n >= 10<<10:
		return fmt.Sprintf("%dKiB", n>>10)
	}
	return fmt.Sprintf("%dB", n)
}

// most is the most a frame of l carries now: a quarter of the window when it waits for credit.
func (lw *laneWriter) most(l *outLine) int {
	if l.credit {
		return lw.win.frameSize()
	}
	return framePayloadMax
}

func (lw *laneWriter) stats() LaneStats {
	now := time.Now()
	lw.mu.Lock()
	defer lw.mu.Unlock()
	s := LaneStats{Framed: true, Window: lw.win.cwnd, InFlight: lw.win.inFlight, RTT: lw.win.rtt, Queued: lw.win.queued,
		Resume: lw.keep, Kept: lw.keptBytes, Resent: lw.resent}
	for i := range lw.lanes {
		c := &s.Lanes[i]
		c.SentFrames, c.MaxWait = lw.totals[i].frames, lw.totals[i].maxWait
		for _, l := range lw.lanes[i].lines {
			left, most := len(l.b)-l.off, lw.most(l)
			c.QueuedBytes += int64(left)
			c.QueuedFrames += max((left+most-1)/most, 1)
			if !l.started {
				c.MaxWait = max(c.MaxWait, now.Sub(l.queued))
			}
		}
	}
	return s
}

func (lw *laneWriter) acksLocked(batch []byte) []byte {
	sent := uint64(0)
	if lw.ackDue > lw.ackSent {
		batch = appendAck(batch, lw.ackDue, lw.ackAt)
		lw.ackSent, sent = lw.ackDue, lw.ackDue
	}
	if lw.allDue > lw.allSent {
		if lw.allDue > sent {
			batch = appendAck(batch, lw.allDue, lw.allAt)
		}
		lw.allSent = lw.allDue
	}
	return batch
}

func appendAck(batch []byte, seq uint64, at uint32) []byte {
	var h [frameHeader + ackPayload]byte
	putHead(h[:], frameHead{kind: frameAck, size: ackPayload, seq: seq})
	binary.BigEndian.PutUint32(h[frameHeader:], at)
	return append(batch, h[:]...)
}

// Crossing either retention bound creates a replay gap through the current sequence.
func (lw *laneWriter) keepLocked(seq uint64, b []byte, now time.Time) *keptFrame {
	if !lw.keep {
		return nil
	}
	if lw.keptBytes+len(b) > resumeKeepMax || len(lw.kept) > 0 && now.Sub(lw.kept[0].at) > resumeKeepAge {
		lw.kept, lw.keptBytes, lw.gapThrough = nil, 0, seq
		return nil
	}
	lw.kept = append(lw.kept, keptFrame{seq: seq, b: bytes.Clone(b), at: now})
	lw.keptBytes += len(b)
	return &lw.kept[len(lw.kept)-1]
}

// dropKeptLocked lets go what the other side read, every frame through seq.
func (lw *laneWriter) dropKeptLocked(seq uint64, now time.Time) {
	if seq > lw.ackedThrough {
		lw.ackedThrough, lw.ackAdvanced = seq, now
	}
	i := 0
	for i < len(lw.kept) && lw.kept[i].seq <= seq {
		lw.keptBytes -= len(lw.kept[i].b)
		i++
	}
	if i > 0 {
		clear(lw.kept[:i]) // the frames' bytes go; the slice moves on (append makes it anew when it outgrows its end)
		lw.kept = lw.kept[i:]
		if lw.resend >= 0 {
			if len(lw.kept) == 0 {
				lw.resend = -1
			} else {
				lw.resend = max(lw.resend-i, 0)
			}
		}
	}
}

func (lw *laneWriter) resumable() bool {
	lw.mu.Lock()
	defer lw.mu.Unlock()
	return lw.keptAfterLocked(lw.ackedThrough)
}

func (lw *laneWriter) canResume(peerRead uint64) bool {
	lw.mu.Lock()
	defer lw.mu.Unlock()
	return lw.keptAfterLocked(peerRead)
}

func (lw *laneWriter) keptAfterLocked(seq uint64) bool {
	return lw.keep && max(lw.gapThrough, lw.ackedThrough) <= seq && seq <= lw.seq
}

// Reset path measurements and replay retained frames and ACKs on the new transport.
func (lw *laneWriter) resume(w io.Writer, gen, peerRead uint64) {
	lw.mu.Lock()
	defer lw.mu.Unlock()
	lw.dropKeptLocked(peerRead, time.Now())
	lw.w, lw.gen, lw.lost = w, gen, false
	lw.resend = -1
	if len(lw.kept) > 0 {
		lw.resend = 0
	}
	lw.ackSent, lw.allSent = 0, 0
	lw.win.resumed(peerRead, time.Now())
	lw.poke()
}

func (lw *laneWriter) resendLocked(batch []byte) []byte {
	batch = lw.acksLocked(batch)
	for lw.resend >= 0 && lw.resend < len(lw.kept) {
		f := lw.kept[lw.resend]
		if len(batch) > 0 && len(batch)+len(f.b) > frameMax {
			break
		}
		batch = append(batch, f.b...)
		lw.resend++
		lw.resent++
	}
	if lw.resend >= len(lw.kept) {
		lw.resend = -1
	}
	return batch
}

// Bound encoders, outstanding lines and bytes per class; one oversized permitted line can occupy it alone.
const (
	queuedLines      = 256
	queuedBytes      = 64 << 20
	encodersPerGroup = 4
)

type writeGroup struct {
	mu              sync.Mutex
	count, encoding int
	bytes           int64
	changed         chan struct{} // allocated only during contention
}

func (g *writeGroup) reserve(ctx context.Context, p *Peer, obs *writeObservation) error {
	if err := p.beforeWrite(ctx); err != nil {
		return err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	for g.count >= queuedLines || g.encoding >= encodersPerGroup || g.bytes >= queuedBytes {
		if err := g.wait(ctx, p, obs); err != nil {
			return err
		}
	}
	g.count++
	g.encoding++
	return nil
}

func (g *writeGroup) charge(ctx context.Context, p *Peer, obs *writeObservation, n int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	for g.bytes > 0 && int64(n) > queuedBytes-g.bytes {
		if err := g.wait(ctx, p, obs); err != nil {
			return err
		}
	}
	g.encoding--
	g.bytes += int64(n)
	g.signal()
	return nil
}

func (g *writeGroup) wait(ctx context.Context, p *Peer, obs *writeObservation) error {
	if g.changed == nil {
		g.changed = make(chan struct{})
	}
	c := g.changed
	obs.delayed = true
	p.writeWaiters.Add(1)
	g.mu.Unlock()
	defer g.mu.Lock()
	defer p.writeWaiters.Add(-1)
	_, err := await(ctx, p.closed, c)
	return err
}

func (g *writeGroup) signal() {
	if g.changed != nil {
		close(g.changed)
		g.changed = nil
	}
}

func (g *writeGroup) abort() {
	g.mu.Lock()
	g.encoding--
	g.count--
	g.signal()
	g.mu.Unlock()
}

func (g *writeGroup) release(n int64) {
	g.mu.Lock()
	g.count--
	g.bytes -= n
	g.signal()
	g.mu.Unlock()
}

func (g *writeGroup) adjust(delta int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.bytes += delta
	if delta < 0 {
		g.signal()
	}
}

// creditWindow adapts in-flight bytes to forward queue delay and receiver delivery rate.
type creditWindow struct {
	cwnd               int
	inFlight           int
	sent               []sentFrame  // sent and not acknowledged, oldest first; one entry per frame
	limited            bool         // a frame waited for the window since it last grew
	base               [2]baseDelay // the link's own delay as short frames [0] and full ones [1] see it (sentFrame.full)
	lastCut            time.Time
	rtt                time.Duration // the latest round trip: how often the window may shrink
	queued             time.Duration // the time the latest sample spent queued on its way
	done               int64         // bytes acknowledged so far
	mark               rateMark      // where the delivery rate is measured from
	rates              [rateSlots]rateSample
	rate               float64 // bytes a second the other side has read, the most of the last rateFor (0: not known yet)
	paths              [rateSlots]pathSample
	lastRecv           uint32 // when the latest sample's frame was read, by the other side's clock
	nextPath, nextRate uint8
	lastRecvSet        bool
}

// pathSample measures the ACK path with forward queueing excluded.
type pathSample struct {
	d  time.Duration
	at time.Time
}

// Full and short frames use separate delay baselines to account for serialization time.
type sentFrame struct {
	seq   uint64
	bytes int
	at    time.Time
	full  bool
}

const (
	windowInit     = 32 << 10
	windowMin      = 8 << 10
	windowMax      = 4 << 20
	bulkFrameMin   = 4 << 10
	queueTarget    = 100 * time.Millisecond
	maxSentEntries = 4096
)

func newCreditWindow() creditWindow { return creditWindow{cwnd: windowInit} }

// rateMark is a sample the next delivery rate is measured from: bytes acknowledged through the frame, read at recv.
type rateMark struct {
	acked     int64
	recv      uint32
	set       bool
	saturated bool // forward queue was busy at this mark and stayed in flight, so the next sample reflects bottleneck rate
}

type rateSample struct {
	rate float64
	at   time.Time
}

const (
	rateSlots = 16
	rateFor   = 10 * time.Second
	// rateSpan: samples closer than this in the other side's time (one read can bring several) are not a rate.
	rateSpan = 50
)

// Only the recent peak matters; overwriting the oldest sample avoids moving the other fifteen on each ACK.
func remember[T any](samples *[rateSlots]T, next *uint8, value T) {
	*next = (*next + rateSlots - 1) % rateSlots
	samples[*next] = value
}

func (w *creditWindow) bytesAtRate(seconds float64) int {
	return int(min(w.rate*seconds, float64(windowMax)))
}

func addDuration(a, b time.Duration) time.Duration {
	return min(a, time.Duration(math.MaxInt64)-b) + b
}

func (w *creditWindow) frameSize() int {
	n := w.cwnd / 4
	if w.rate > 0 {
		n = min(n, w.bytesAtRate(queueTarget.Seconds()))
	}
	return min(max(n, bulkFrameMin), framePayloadMax)
}

func (w *creditWindow) canSend(n int) bool {
	if w.room(n) {
		return true
	}
	w.limited = true
	return false
}

func (w *creditWindow) room(n int) bool { return w.inFlight == 0 || w.inFlight+n <= w.cwnd }

func (w *creditWindow) wrote(seq uint64, n int, at time.Time, full bool) {
	w.inFlight += n
	if k := len(w.sent); k >= maxSentEntries {
		// Merge with the newest frame's timestamp so transmission time does not appear as queueing.
		e := &w.sent[k-1]
		e.seq, e.bytes, e.at, e.full = seq, e.bytes+n, at, full
		return
	}
	w.sent = append(w.sent, sentFrame{seq: seq, bytes: n, at: at, full: full})
}

func (w *creditWindow) acked(seq uint64, recv uint32, now time.Time) {
	if len(w.sent) == 0 || w.sent[0].seq > seq {
		return
	}
	oldest := w.sent[0].at
	freed, sample := w.releaseThrough(seq)
	at, full := sample.at, sample.full
	if at.IsZero() { // the frame it names is not one of these: no sample
		if w.inFlight == 0 {
			w.mark.saturated = false
		}
		return
	}
	rtt := max(now.Sub(at), 0)
	w.rtt = rtt
	base := &w.base[0]
	if full {
		base = &w.base[1]
	}
	delay := recv - clockMS(at) // one way, plus the clocks' difference: only differences of it mean anything
	base.add(delay, now)
	baseMS := base.min()
	queued := time.Duration(int32(delay-baseMS)) * time.Millisecond
	w.queued = queued
	w.noteRate(recv, now, queued, w.inFlight > 0)
	// Size for the longest recent ACK path to keep the link busy through a slow return path.
	from := clockMS(oldest) + baseMS
	if w.lastRecvSet && before(from, w.lastRecv) {
		from = w.lastRecv
	}
	var span time.Duration
	if before(from, recv) {
		span = time.Duration(recv-from) * time.Millisecond
	}
	w.lastRecv, w.lastRecvSet = recv, true
	latest := addDuration(max(rtt-queued, 0), span)
	remember(&w.paths, &w.nextPath, pathSample{d: latest, at: now})
	need, limit := 0, windowMax
	if w.rate > 0 {
		var path time.Duration
		for _, p := range w.paths {
			if !p.at.IsZero() && now.Sub(p.at) < rateFor {
				path = max(path, p.d)
			}
		}
		need = w.bytesAtRate(addDuration(path, queueTarget).Seconds())
		limit = max(min(need+w.bytesAtRate(queueTarget.Seconds()), windowMax), w.cwnd)
	}
	switch {
	case queued > queueTarget:
		if now.Sub(w.lastCut) >= rtt {
			cut := w.cwnd / 4 // a quarter off, half when the queue is far over
			if queued > 4*queueTarget {
				cut = w.cwnd / 2
			}
			w.cwnd = max(w.cwnd-cut, windowMin)
			w.lastCut = now
		}
	case !w.limited:
		// The window was not what held these lines back: growing it would only allow a burst later.
	case queued < queueTarget/2:
		w.cwnd = min(w.cwnd+freed, limit) // about doubling each round trip
	default:
		w.cwnd = min(w.cwnd+max(int(int64(freed)*framePayloadMax/int64(w.cwnd)), 1), limit) // about a frame each round trip
	}
	w.limited = false
	w.cwnd = max(w.cwnd, need)
	// When the return queue drains, cap forward queueing against the latest path sample.
	if queued > queueTarget && w.rate > 0 {
		w.cwnd = max(min(w.cwnd, w.bytesAtRate(addDuration(latest, 2*queueTarget).Seconds())), windowMin)
	}
}

// Sample delivery on the receiver clock; sustained queueing after a rate drop invalidates older peaks.
func (w *creditWindow) noteRate(recv uint32, now time.Time, queued time.Duration, inFlight bool) {
	m := &w.mark
	busy := queued > queueTarget && inFlight
	if !m.set || before(recv, m.recv) {
		*m = rateMark{acked: w.done, recv: recv, set: true, saturated: busy}
		return
	}
	span := recv - m.recv
	if span < rateSpan {
		if !busy {
			m.saturated = false
		}
		return
	}
	r := float64(w.done-m.acked) / (float64(span) / 1000)
	saturated := m.saturated && busy
	*m = rateMark{acked: w.done, recv: recv, set: true, saturated: busy}
	remember(&w.rates, &w.nextRate, rateSample{rate: r, at: now})
	if saturated && queued > 4*queueTarget && r < w.rate {
		for i := range w.rates {
			w.rates[i].rate = min(w.rates[i].rate, r)
		}
	}
	w.rate = 0
	for _, s := range w.rates {
		if !s.at.IsZero() && now.Sub(s.at) < rateFor {
			w.rate = max(w.rate, s.rate)
		}
	}
}

// baseDelay tracks the minimum wrapping delay over the most recent five minutes.
type baseDelay struct {
	slot [baseSlots]uint32
	at   [baseSlots]int64 // the minute each slot is for
	set  [baseSlots]bool
}

const baseSlots = 5

// before: a is less than b, as wrapping millisecond counts are (they never differ by half their range here).
func before(a, b uint32) bool { return int32(a-b) < 0 }

func (b *baseDelay) add(d uint32, now time.Time) {
	minute := now.Unix() / 60
	i := int((minute%baseSlots + baseSlots) % baseSlots)
	if !b.set[i] || b.at[i] != minute {
		b.slot[i], b.at[i], b.set[i] = d, minute, true
	} else if before(d, b.slot[i]) {
		b.slot[i] = d
	}
}

func (b *baseDelay) min() uint32 {
	newest := int64(-1 << 63)
	for i, m := range b.at {
		if b.set[i] {
			newest = max(newest, m)
		}
	}
	var out uint32
	found := false
	for i, d := range b.slot {
		if b.set[i] && newest-b.at[i] < baseSlots && (!found || before(d, out)) {
			out, found = d, true
		}
	}
	return out
}

func (w *creditWindow) resumed(peerRead uint64, now time.Time) {
	w.releaseThrough(peerRead)
	for i := range w.sent {
		w.sent[i].at = now
	}
	sent, inFlight, done := w.sent, w.inFlight, w.done
	*w = newCreditWindow()
	w.sent, w.inFlight, w.done = sent, inFlight, done
}

// Advance the cumulative ACK frontier without shifting the remaining frames.
func (w *creditWindow) releaseThrough(seq uint64) (freed int, sample sentFrame) {
	n := 0
	for n < len(w.sent) && w.sent[n].seq <= seq {
		f := w.sent[n]
		freed += f.bytes
		if f.seq == seq {
			sample = f
		}
		n++
	}
	if n == len(w.sent) {
		w.sent = w.sent[:0]
	} else {
		w.sent = w.sent[n:]
	}
	w.inFlight -= freed
	if w.done > (1<<63-1)-int64(freed) {
		// Start a fresh delivery-rate sample at counter exhaustion.
		w.done, w.mark = 0, rateMark{}
	}
	w.done += int64(freed)
	return
}
