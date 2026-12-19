package rpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"io"
	"math"
	"math/bits"
	"sync"
	"sync/atomic"
	"time"
	"weak"
)

const (
	lineStart            = 16 << 10
	linePiece            = lineStart << 6
	partPiece            = lineStart << 2
	pingFrameMiddleBytes = lineStart
)

// lineSource lends its token until the next Scan unless Owned reports a transferable buffer.
type lineSource interface {
	Scan() bool
	Bytes() []byte
	verified() bool // canonical envelope validated while looking ahead
	Owned() bool
	Err() error
	// aheadActivity: input already read after the current line holds a reply, or the start of one (PingActivity).
	aheadActivity() bool
	// Only the same unfinished line can extend the activity recorded for its middle.
	holding() bool
}

func (s *readBuffer) Bytes() []byte { return s.token }
func (s *readBuffer) Owned() bool   { return s.owned }
func (s *readBuffer) Err() error {
	if s.err == io.EOF {
		return nil
	}
	return s.err
}

func (s *lineReader) aheadActivity() bool { return s.lastActivity > s.start }
func (s *lineReader) holding() bool       { return false }

// readBuffer retains both the bytes and the error from the final physical read.
type readBuffer struct {
	token           []byte
	owned           bool
	err             error
	r               io.Reader
	buf             []byte
	start, end, max int
	lastActivity    int
	middle          func()
}

func (b *readBuffer) buffered() []byte { return b.buf[b.start:b.end] }

func (b *readBuffer) compact() {
	b.end = copy(b.buf, b.buffered())
	b.start, b.lastActivity = 0, 0
}

func (b *readBuffer) readMore() (int, error) {
	dst := b.buf[b.end:]
	for range 101 {
		n, err := b.r.Read(dst)
		if n < 0 || n > len(dst) {
			return 0, bufio.ErrBadReadCount
		}
		if n != 0 || err != nil {
			b.end += n
			return n, err
		}
	}
	return 0, io.ErrNoProgress
}

// pieces holds full line chunks until their final, independently owned copy.
type pieces struct {
	parts [][]byte
	held  int
}

func (p *pieces) join(tail []byte) []byte {
	return bytes.Join(append(p.parts, tail), nil)
}

// lineReader returns Scanner-compatible lines with bounded, reusable growth buffers.
type lineReader struct {
	readBuffer
	pieces
	piece                           int    // linePiece; smaller in tests
	first                           []byte // the first buffer, kept
	grown                           bool   // buf is not first
	verifiedFrom, verifiedTo, width int    // canonical lines validated by the latest look-ahead
	seen                            int    // how much of the unread part has no newline: a line read in several reads is searched once
	spent                           bool   // buf was the last piece of a line of many: it can be reused through weakPieces

}

func newLineReader(r io.Reader, maximum int) *lineReader {
	return newLineReaderSize(r, min(lineStart, maximum), maximum)
}

func newLineReaderSize(r io.Reader, size, maximum int) *lineReader {
	b := make([]byte, size)
	return &lineReader{readBuffer: readBuffer{r: r, buf: b, max: maximum}, piece: linePiece, first: b}
}

func (s *lineReader) Scan() bool {
	s.token, s.owned = nil, false
	// Refill already located every delimiter in this uniform-width run.
	if s.width > 0 && s.start >= s.verifiedFrom && s.start < s.verifiedTo {
		from := s.start
		s.start += s.width
		s.token = dropCR(s.buf[from : s.start-1])
		return true
	}
	for {
		data := s.buffered()
		if i := bytes.IndexByte(data[s.seen:], '\n'); i >= 0 {
			s.token = s.line(data[:s.seen+i])
			s.start += s.seen + i + 1
			s.seen = 0
			return true
		}
		// A single physical read cannot establish progress through the middle of a line.
		if s.middle != nil && len(data) > s.seen && (s.seen > 0 || s.held > 0) && s.held+len(data) > pingFrameMiddleBytes {
			s.middle()
		}
		s.seen = len(data)
		// No complete line remains in this window. Retire its offsets before
		// returning a partial line, moving the buffer, or attempting a refill.
		s.lastActivity, s.verifiedFrom, s.verifiedTo, s.width = 0, 0, 0, 0
		if s.err != nil && (len(data) > 0 || s.held > 0) {
			s.token = s.line(data)
			s.start, s.seen = s.end, 0
			return true
		}
		if s.err != nil {
			s.start, s.end, s.seen = 0, 0, 0
			s.dropParts()
			s.shrink()
			return false
		}
		// A long line is through once what is left fits the first buffer again.
		if s.grown && s.held == 0 && s.end-s.start < len(s.first) {
			s.shrink()
		}
		if s.start > 0 && (s.end == len(s.buf) || s.start > len(s.buf)/2) {
			s.compact()
		}
		if s.end == len(s.buf) { // full of one line's start (s.start is 0): the line needs more room
			// The line so far is what a Scanner's one buffer would hold: too long at the same length.
			if size := s.held + len(s.buf); size >= s.max || size > math.MaxInt/2 {
				s.dropParts()
				s.err = bufio.ErrTooLong
				return false
			}
			if s.held > 0 || (s.grown && len(s.buf) >= s.piece) {
				// Retain full chunks separately so a jumbo line needs just one final copy.
				s.parts = append(s.parts, s.buf)
				s.held += len(s.buf)
				s.buf = takeGrown(min(s.piece, s.max-s.held))
				s.start, s.end, s.seen = 0, 0, 0
			} else {
				// The first growth skips one size class to fit common session lists.
				size := len(s.buf) * 2
				if !s.grown && len(s.buf) <= math.MaxInt/4 {
					size *= 2
				}
				grown := takeGrown(min(size, s.max))
				copy(grown, s.buf[s.start:s.end])
				if s.grown {
					s.release(s.buf)
				}
				s.buf, s.grown = grown, true
			}
		}
		from := s.end
		_, s.err = s.readMore()
		s.scanAhead(from)
	}
}

func (s *lineReader) scanAhead(from int) {
	b := s.buf[from:s.end]
	first := bytes.IndexByte(b, '\n')
	if first < 0 {
		return
	}
	base := from + first + 1
	at, start, end, width := inspectAhead(b[first+1:])
	if at != 0 {
		s.lastActivity = base + at
	}
	s.verifiedFrom, s.verifiedTo, s.width = base+start, base+end, width
}

// Track the last contiguous run of validated envelopes for the decoder.
func inspectAhead(b []byte) (mark, start, end, width int) {
	var eventPrefix, previous []byte
	for at := 0; at < len(b); {
		n := bytes.IndexByte(b[at:], '\n')
		if n < 0 {
			if tailActivity(b[at:]) {
				mark = at + 1
			}
			break
		}
		line := dropCR(b[at : at+n])
		kind := envEvent
		if (len(previous) == 0 || !bytes.Equal(line, previous)) && eventPayload(line, eventPrefix, false) == nil {
			var raw []byte
			kind, _, _, raw = canonicalEnvelope(line, false)
			if kind == envEvent && raw != nil {
				eventPrefix = line[:len(line)-len(raw)-1]
			}
		}
		previous = nil
		if kind == envEvent {
			previous = line
		}
		if kind != envUnknown {
			if at == 0 || end != at {
				start, width = at, n+1
			} else if width != n+1 {
				width = 0
			}
			end = at + n + 1
		}
		if kind == envResult || kind == envUnknown && decodedActivity(line) {
			mark = at + 1
		}
		at += n + 1
	}
	return
}

func (s *lineReader) verified() bool { return s.start > s.verifiedFrom && s.start <= s.verifiedTo }

func (s *lineReader) line(tail []byte) []byte {
	if s.held == 0 {
		return dropCR(tail)
	}
	whole := s.join(tail)
	s.dropParts()
	s.owned = true
	return dropCR(whole)
}

// Use weak references for jumbo transfers so one GC can reclaim their pieces.
func (s *lineReader) dropParts() {
	switch len(s.parts) {
	case 0:
	case 1:
		s.release(s.parts[0])
	default:
		for _, piece := range s.parts {
			giveWeakPiece(piece)
		}
		s.spent = true
	}
	s.parts, s.held = nil, 0
}

func (s *lineReader) release(b []byte) {
	if s.spent {
		giveWeakPiece(b)
	} else {
		giveGrown(b)
	}
	s.spent = false
}

func (s *lineReader) shrink() {
	if !s.grown {
		return
	}
	n := copy(s.first, s.buf[s.start:s.end])
	s.release(s.buf)
	s.buf, s.grown, s.start, s.end = s.first, false, 0, n
}

func dropCR(b []byte) []byte { return bytes.TrimSuffix(b, []byte("\r")) }

// Pool power-of-two buffers from 64 KiB to 1 MiB.
var grownBufs [5]sync.Pool

func grownPool(size int) *sync.Pool {
	if size >= partPiece && size <= linePiece && size&(size-1) == 0 {
		return &grownBufs[bits.TrailingZeros(uint(size/partPiece))]
	}
	return nil
}

func takeGrown(size int) []byte {
	if p := grownPool(size); p != nil {
		if b, ok := p.Get().(*[]byte); ok {
			return *b
		}
	}
	if size == linePiece {
		weakPieces.Lock()
		for len(weakPieces.free) > 0 {
			last := len(weakPieces.free) - 1
			ref := weakPieces.free[last]
			weakPieces.free[last] = weak.Pointer[[linePiece]byte]{}
			weakPieces.free = weakPieces.free[:last]
			if piece := ref.Value(); piece != nil {
				weakPieces.Unlock()
				return piece[:]
			}
		}
		weakPieces.Unlock()
	}
	return make([]byte, size)
}

func giveGrown(b []byte) {
	if p := grownPool(len(b)); p != nil {
		p.Put(&b)
	}
}

// The bounded weak cache allows reuse without keeping a jumbo transfer alive.
var weakPieces struct {
	sync.Mutex
	free []weak.Pointer[[linePiece]byte]
}

func giveWeakPiece(b []byte) {
	if len(b) != linePiece {
		return
	}
	weakPieces.Lock()
	defer weakPieces.Unlock()
	if len(weakPieces.free) < 32 {
		weakPieces.free = append(weakPieces.free, weak.Make((*[linePiece]byte)(b)))
	}
}

type readActivity struct {
	r  io.Reader
	at int64 // unix nanoseconds
}

func (r *readActivity) Read(b []byte) (int, error) {
	n, err := r.r.Read(b)
	if n > 0 {
		r.at = time.Now().UnixNano()
	}
	return n, err
}

func deadlineMessage(m message) bool {
	return m.ID != "" && m.Error != nil && m.Error.Code == "" && m.Error.Message == context.DeadlineExceeded.Error()
}

func replyMessage(m message) bool {
	return m.ID != "" && m.Method == "" && m.Event == "" && (m.Result != nil || m.Error != nil)
}

func replyActivity(m message) bool { return replyMessage(m) && !deadlineMessage(m) }

// decodedActivity: a whole line its envelope does not tell shows ping activity when it is a reply but not a deadline,
// or when it does not decode. A line of nothing but JSON whitespace never decodes ("unexpected end of JSON input"), so
// it is activity without the decode: a run of empty lines read ahead costs no failed decode each (#23343).
func decodedActivity(b []byte) bool {
	if jsonBlank(b) {
		return true
	}
	var m message
	return json.Unmarshal(b, &m) != nil || replyActivity(m)
}

// jsonBlank: b holds nothing but JSON's whitespace (space, tab, CR, LF), or nothing at all.
func jsonBlank(b []byte) bool {
	for _, c := range b {
		if c != ' ' && c != '\t' && c != '\r' && c != '\n' {
			return false
		}
	}
	return true
}

func tailActivity(b []byte) bool {
	tail := bytes.TrimSpace(b)
	if len(tail) == 0 {
		return false
	}
	if tail[len(tail)-1] == '}' {
		if kind, _, _, _ := canonicalEnvelope(tail, false); kind != envUnknown {
			return kind == envResult
		}
		var m message
		if json.Unmarshal(tail, &m) == nil {
			return replyActivity(m)
		}
	}
	// Ignore reply-like keys nested inside a partial params field.
	head := tail
	if i := bytes.Index(tail, []byte(`"params"`)); i >= 0 {
		head = tail[:i]
	}
	return bytes.Contains(head, []byte(`"id"`)) && bytes.Contains(head, []byte(`"result"`)) &&
		!bytes.Contains(head, []byte(`"method"`)) && !bytes.Contains(head, []byte(`"event"`))
}

// frameReader reassembles interleaved lines and classifies activity once per physical read.
type frameReader struct {
	readBuffer
	seq        uint64               // the last data frame read
	lastRead   atomic.Uint64        // seq, for a resume asked from another goroutine (resume.go)
	resumed    bool                 // the transport was replaced: frames read already come again, and are dropped
	creditSeq  uint64               // the last of them
	creditAt   uint32               // when it was read (clockMS)
	readAt     uint32               // when the latest read came in (clockMS)
	partial    map[uint32]*partLine // lines in progress, by lane<<16 | slot
	held       int                  // their bytes
	reads      int                  // reads made so far
	middleLine uint64               // the first frame of the line whose middle counted last (holding)

	partialReplies int // unfinished answers begun in this physical read
	aheadScratch   []aheadLine
	aheadSlots     map[uint32]int // one-based index in aheadScratch

	ack    func(seq uint64, at uint32)       // ask for an acknowledgement of every frame read through seq, read at at
	acked  func(seq uint64, at uint32) error // the other side read every frame this side sent through seq, the last at at
	ackAll func(seq uint64, at uint32)       // resuming: ask for an acknowledgement of every frame read through seq
}

const maxPartialLines = int(laneCount) * laneSlots

const frameReadBuf = 2 * frameMax

func newFrameReader(r io.Reader, maximum int) *frameReader {
	return &frameReader{readBuffer: readBuffer{r: r, max: maximum, buf: make([]byte, frameReadBuf)}}
}

func (s *frameReader) verified() bool { return false }

func (s *frameReader) Scan() bool {
	s.token, s.owned = nil, false
	for {
		b := s.buffered()
		if len(b) >= frameHeader {
			h, err := parseHead(b)
			if err == nil && len(b) >= frameHeader+h.size {
				s.start += frameHeader + h.size
				var ok bool
				s.token, ok, err = s.frame(h, b[frameHeader:frameHeader+h.size])
				if ok {
					return true
				}
				if err == nil {
					continue
				}
			}
			if err != nil {
				if s.err == nil || s.err == io.EOF {
					s.err = err
				}
				return false
			}
		}
		if s.err != nil {
			if s.err == io.EOF && len(b) > 0 {
				s.err = fmt.Errorf("%w: the connection ended inside a frame", io.ErrUnexpectedEOF)
			}
			return false
		}
		s.fill()
	}
}

func (s *frameReader) frame(h frameHead, payload []byte) ([]byte, bool, error) {
	if h.kind == frameAck {
		if s.acked == nil {
			return nil, false, nil
		}
		return nil, false, s.acked(h.seq, binary.BigEndian.Uint32(payload))
	}
	if s.resumed && h.seq <= s.seq {
		return nil, false, nil // written again after a resume, read already over the old transport
	}
	if h.seq == 0 || h.seq != s.seq+1 {
		return nil, false, fmt.Errorf("%w: frame %d after %d", ErrFrame, h.seq, s.seq)
	}
	s.resumed = false
	s.seq = h.seq
	s.lastRead.Store(h.seq)
	if s.ackAll != nil {
		// Acknowledge replayable frames as they are consumed, even while a handler holds the read loop.
		s.ackAll(s.seq, s.readAt)
	}
	if creditLane(h.lane) {
		s.creditSeq, s.creditAt = h.seq, s.readAt
	}
	key := frameKey(h)
	part, going := s.partial[key]
	// Limit each partial line to max, all unfinished lines to twice max, and occupied slots separately.
	if h.size > s.max || going && part.held > s.max-h.size || !h.fin && (s.held-s.max > s.max-h.size || s.held > math.MaxInt-h.size) {
		return nil, false, bufio.ErrTooLong
	}
	if !going {
		if h.fin {
			return payload, true, nil // in the read buffer: valid until the next Scan, as a short line's is
		}
		if len(s.partial) >= maxPartialLines {
			return nil, false, fmt.Errorf("%w: more than %d lines in progress", ErrFrame, maxPartialLines)
		}
		part = &partLine{first: h.seq, read: s.reads, reply: replyEnvelope(payload)}
		if s.partial == nil {
			s.partial = make(map[uint32]*partLine)
		}
		s.partial[key] = part
		if part.reply {
			s.partialReplies++
		}
	}
	if h.fin {
		delete(s.partial, key)
		if part.reply && part.read == s.reads {
			s.partialReplies--
		}
		s.held -= part.held
		s.owned = true
		return part.complete(payload), true, nil
	}
	part.add(payload)
	s.held += h.size
	return nil, false, nil
}

func frameKey(h frameHead) uint32 { return uint32(h.lane)<<16 | uint32(h.slot) }

type partLine struct {
	pieces
	first uint64 // its first frame's sequence number: which line it is, a slot carrying one line after another
	read  int    // the read its first frame came in
	// An unfinished reply counts as activity only in its first physical read.
	reply bool
}

// replyEnvelope recognizes an opening id followed by result or error, even in a partial frame.
func replyEnvelope(first []byte) bool {
	if e := envelopeOf(first); e != envUnknown {
		return e == envResult || e == envError
	}
	dec := jsontext.NewDecoder(bytes.NewReader(first))
	if t, err := dec.ReadToken(); err != nil || t.Kind() != '{' {
		return false
	}
	if t, err := dec.ReadToken(); err != nil || t.String() != "id" {
		return false
	}
	if _, err := dec.ReadValue(); err != nil {
		return false
	}
	t, err := dec.ReadToken()
	return err == nil && (t.String() == "result" || t.String() == "error")
}

func (p *partLine) add(b []byte) {
	for len(b) > 0 {
		k := len(p.parts) - 1
		if k < 0 || len(p.parts[k]) == cap(p.parts[k]) {
			p.parts = append(p.parts, takeGrown(partPiece)[:0])
			k++
		}
		c := min(len(b), cap(p.parts[k])-len(p.parts[k]))
		p.parts[k] = append(p.parts[k], b[:c]...)
		p.held += c
		b = b[c:]
	}
}

// complete transfers the assembled line and returns its scratch pieces to the pool.
func (p *partLine) complete(tail []byte) []byte {
	line := p.join(tail)
	for _, piece := range p.parts {
		giveGrown(piece[:cap(piece)])
	}
	return line
}

func (s *frameReader) fill() {
	carried := s.end > s.start // a frame begun in an earlier read: this one goes on with it
	if s.creditSeq != 0 && s.ack != nil {
		// Through the last frame with credit, not every frame read: its time is what the other side measures by.
		s.ack(s.creditSeq, s.creditAt)
		s.creditSeq = 0
	}
	if s.start > 0 && (s.start == s.end || len(s.buf)-s.end < frameMax) {
		s.compact()
	}
	for {
		n, err := s.readMore()
		if err == errResumed {
			s.end, s.lastActivity = s.start, 0
			s.resumed, carried = true, false
			continue
		}
		if n > 0 {
			s.partialReplies = 0
			s.reads++
			s.readAt = clockMS(time.Now())
			s.scan(carried)
		} else if err == bufio.ErrBadReadCount {
			s.lastActivity, s.partialReplies, s.middleLine = 0, 0, 0
		}
		s.err = err
		return
	}
}

type aheadLine struct {
	key   uint32
	start uint64 // its first frame's sequence number
	size  int    // its bytes so far, those before these frames included
	first bool   // its first frame is among these
	lead  bool   // the first of these frames is its
	ended bool   // its last frame is among these, whole
	reply bool   // its first frame opens an answer (replyEnvelope)
}

// envelope is what a line is, as its first bytes say.
type envelope uint8

const (
	envUnknown envelope = iota
	envEvent
	envRequest
	envResult
	envError
)

var (
	envEventHead, envIDHead                 = []byte(`{"event":`), []byte(`{"id":"`)
	envMethodKey, envResultKey, envErrorKey = []byte(`,"method":`), []byte(`,"result":`), []byte(`,"error":`)
)

// envelopeOf classifies encoder-shaped prefixes without parsing incomplete payloads.
func envelopeOf(b []byte) envelope {
	if bytes.HasPrefix(b, envEventHead) {
		return envEvent
	}
	if !bytes.HasPrefix(b, envIDHead) {
		return envUnknown
	}
	rest := b[len(envIDHead):]
	i := bytes.IndexByte(rest, '"')
	if i < 0 || bytes.IndexByte(rest[:i], '\\') >= 0 {
		return envUnknown
	}
	switch rest = rest[i+1:]; {
	case bytes.HasPrefix(rest, envMethodKey):
		return envRequest
	case bytes.HasPrefix(rest, envResultKey):
		return envResult
	case bytes.HasPrefix(rest, envErrorKey):
		return envError
	}
	return envUnknown
}

// A complete malformed line counts as activity. An unfinished error can still be a deadline.
func frameActivity(b []byte, whole bool) bool {
	switch envelopeOf(b) {
	case envResult:
		return true
	case envEvent, envRequest:
		return false
	case envError:
		return whole && decodedActivity(b)
	}
	if whole {
		return decodedActivity(b)
	}
	mark, _, _, _ := inspectAhead(b)
	return mark != 0
}

// Complete frames need no slot bookkeeping; fragments retain their first-frame identity.
func (s *frameReader) scan(carried bool) {
	s.lastActivity = 0
	s.aheadScratch = s.aheadScratch[:0]
	clear(s.aheadSlots)
	for at := s.start; s.end-at >= frameHeader; {
		b := s.buf[at:s.end]
		h, err := parseHead(b)
		if err != nil {
			break
		}
		n := min(len(b)-frameHeader, h.size)
		payload := b[frameHeader : frameHeader+n]
		if h.kind == frameData && s.markAhead(h, payload, at == s.start) {
			s.lastActivity = at + 1
		}
		if n < h.size {
			break
		}
		at += frameHeader + n
	}
	if s.middle != nil {
		for _, l := range s.aheadScratch {
			if (!l.first || l.lead && carried) && !l.ended && l.size > pingFrameMiddleBytes {
				s.middleLine = l.start
				s.middle()
				return
			}
		}
	}
}

func (s *frameReader) markAhead(h frameHead, payload []byte, lead bool) bool {
	whole := h.fin && len(payload) == h.size
	if whole && len(s.aheadScratch) == 0 && len(s.partial) == 0 {
		return frameActivity(payload, true)
	}
	key := frameKey(h)
	slot := 0
	switch {
	case len(s.aheadScratch) == 1 && s.aheadScratch[0].key == key:
		slot = 1
	case len(s.aheadScratch) > 1:
		slot = s.aheadSlots[key]
	}
	if slot == 0 || s.aheadScratch[slot-1].ended {
		var prior *partLine
		if slot == 0 {
			prior = s.partial[key]
		}
		if whole && prior == nil {
			return frameActivity(payload, true)
		}
		l := aheadLine{key: key, start: h.seq, first: prior == nil, lead: lead}
		if prior == nil {
			l.reply = replyEnvelope(payload)
		} else {
			l.start, l.size, l.reply = prior.first, prior.held, prior.reply
		}
		s.aheadScratch = append(s.aheadScratch, l)
		slot = len(s.aheadScratch)
		if slot > 1 {
			if slot == 2 {
				if s.aheadSlots == nil {
					s.aheadSlots = make(map[uint32]int)
				}
				s.aheadSlots[s.aheadScratch[0].key] = 1
			}
			s.aheadSlots[key] = slot
		}
	}
	l := &s.aheadScratch[slot-1]
	first := l.first && l.size == 0
	l.size += len(payload)
	l.ended = whole
	// A consecutive group of fragments needs no index and leaves no completed entry behind.
	if whole && len(s.aheadScratch) == 1 && len(s.partial) == 0 {
		s.aheadScratch = s.aheadScratch[:0]
	}
	if first {
		return frameActivity(payload, whole)
	}
	return whole && l.reply
}

func (s *frameReader) aheadActivity() bool {
	return s.partialReplies > 0 || s.lastActivity > s.start
}

// Only the same unfinished line can extend the activity recorded for its middle.
func (s *frameReader) holding() bool {
	if s.middleLine == 0 {
		return false
	}
	for _, p := range s.partial {
		if p.first == s.middleLine {
			return true
		}
	}
	if s.end-s.start >= frameHeader { // its first frame still coming in
		h, err := parseHead(s.buf[s.start:])
		return err == nil && h.kind == frameData && h.seq == s.middleLine
	}
	return false
}
