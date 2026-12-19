package rpc

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
)

const (
	resumeMethod = "rpc.resume"
	// CodeResumeRefused identifies a rejected resume handshake.
	CodeResumeRefused = "resume_refused"
	resumeLineMax     = 64 << 10
)

// Keep replayable frames within both a size and an age limit.
var (
	resumeKeepMax = 16 << 20
	resumeKeepAge = time.Minute
	// Unacknowledged frames and an outstanding read must both be stale.
	resumeStale = 15 * time.Second
	resumeCheck = time.Second
)

// ErrResumeRefused tells the caller to reconnect.
var ErrResumeRefused = errors.New("rpc: resume refused")

// errResumed discards an incomplete frame from the previous transport.
var errResumed = errors.New("rpc: transport replaced")

// Peer.mu protects the resume token, transport generation and loss window.
type resumeState struct {
	window    time.Duration
	on        bool
	token     string
	gen       uint64
	lost      bool
	timer     *time.Timer
	timerGen  uint64 // incremented under p.mu whenever timer is armed, disarmed, or closed
	accepting bool
	asking    chan struct{} // serializes live candidates through installation
	// Keep the previous token until a byte confirms the peer received the grant.
	prev             string
	finalPoint       resumeRequest // handover cursor after Close releases the transport readers
	sr               *swapReader
	fr               *frameReader
	testWindowExpire func(expire func())
}

type resumeRequest struct {
	Token string `json:"token"`
	Read  uint64 `json:"read"`
}

type resumeAnswer struct {
	Read  uint64 `json:"read"`
	Token string `json:"token"`
}

type resumeGrant struct {
	Token string `json:"token"`
}

// EnableResume negotiates a bounded replay window on framed connections. Configure before Serve.
func (p *Peer) EnableResume(window time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.resume = &resumeState{window: window}
}

// Resumable: the connection was agreed resumable and what this side kept would resume it now.
func (p *Peer) Resumable() bool {
	p.mu.Lock()
	rs, lw := p.resume, p.lw
	on := !p.isClosed() && rs != nil && rs.on
	p.mu.Unlock()
	return on && lw != nil && lw.resumable()
}

// Lost: the transport was lost and the peer waits to be resumed (not SuspendCalls' suspension).
func (p *Peer) Lost() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return !p.isClosed() && p.resume != nil && p.resume.lost
}

// TransportEpoch identifies the current generation and whether it is live.
func (p *Peer) TransportEpoch() (epoch uint64, live bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.isClosed() {
		return 0, false
	}
	if p.resume == nil {
		return 0, true
	}
	return p.resume.gen, !p.resume.lost
}

// Lose retires the current transport if the connection can resume.
func (p *Peer) Lose(err error) bool {
	p.mu.Lock()
	rs := p.resume
	var gen uint64
	if rs != nil {
		gen = rs.gen
	}
	p.mu.Unlock()
	return rs != nil && p.lose(err, gen)
}

// ResumeRequest is an rpc.resume read as the first line of a new transport (ParseResume).
type ResumeRequest struct {
	ID    MessageID
	Token string
	Read  uint64
}

// ParseResume reads line, the first a new transport brought, as an rpc.resume; ok false for anything else.
func ParseResume(line []byte) (ResumeRequest, bool) {
	var m message
	if !bytes.HasSuffix(line, newline) || json.Unmarshal(line, &m) != nil || m.Method != resumeMethod || m.ID == "" {
		return ResumeRequest{}, false
	}
	var req resumeRequest
	if json.Unmarshal(m.Params, &req) != nil || req.Token == "" {
		return ResumeRequest{}, false
	}
	return ResumeRequest{ID: m.ID, Token: req.Token, Read: req.Read}, true
}

func newResumeToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// resumeGranted: the other side's answer to this side's rpc.lanes, which asked for resuming, granted it.
func (p *Peer) resumeGranted(token string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if rs := p.resume; rs != nil && token != "" {
		rs.on, rs.token = true, token
	}
}

// resumeTokenOf is the token granted in m, the answer to this side's rpc.lanes; "" when it grants none.
// A failure from an old generation cannot retire its replacement.
func (p *Peer) lose(err error, gen uint64) bool {
	p.mu.Lock()
	rs, lw := p.resume, p.lw
	if p.isClosed() || rs == nil || !rs.on || lw == nil {
		p.mu.Unlock()
		return false
	}
	if gen != rs.gen || rs.lost {
		p.mu.Unlock()
		return true // a resume already took over, or this loss is known
	}
	if rs.sr == nil || !lw.resumable() { // input not read through a transport a resume can replace, or a gap
		p.mu.Unlock()
		return false
	}
	tell := p.loseLocked(err)
	p.mu.Unlock()
	tell()
	return true
}

func (p *Peer) loseLocked(err error) func() {
	lw := p.lw
	lw.mu.Lock()
	defer lw.mu.Unlock()
	return p.markLostLocked(err)
}

// markLostLocked commits a loss with p.mu and the writer lock held.
func (p *Peer) markLostLocked(err error) func() {
	rs, lw := p.resume, p.lw
	rs.lost, lw.lost = true, true
	w := lw.w
	p.armWindowLocked(err)
	onLost := p.OnLost
	return func() {
		if c, ok := w.(io.Closer); ok {
			_ = c.Close()
		}
		if onLost != nil {
			go onLost(err)
		}
	}
}

func (p *Peer) armWindowLocked(err error) {
	rs := p.resume
	rs.stopTimer()
	gen, tgen, window, hook := rs.gen, rs.timerGen, rs.window, rs.testWindowExpire
	expire := func() {
		p.closeIf(fmt.Errorf("rpc: not resumed within %s: %w", window, err), func() bool {
			return p.resume == rs && rs.lost && rs.gen == gen && rs.timerGen == tgen
		})
	}
	rs.timer = time.AfterFunc(window, func() {
		if hook != nil {
			hook(expire)
			return
		}
		expire()
	})
}

// Resume exchanges replay frontiers on an independently owned candidate transport. Cancellation may close it.
func (p *Peer) Resume(ctx context.Context, r io.Reader, w io.Writer) error {
	p.mu.Lock()
	rs := p.resume
	for rs != nil && rs.asking != nil {
		previous := rs.asking
		p.mu.Unlock()
		if _, err := await(ctx, p.closed, previous); err != nil {
			return err
		}
		p.mu.Lock()
		rs = p.resume
	}
	if p.isClosed() {
		p.mu.Unlock()
		return ErrClosed
	}
	if err := ctx.Err(); err != nil {
		p.mu.Unlock()
		return err
	}
	if rs == nil || !rs.on || rs.fr == nil {
		p.mu.Unlock()
		return fmt.Errorf("%w: nothing to resume", ErrResumeRefused)
	}
	if !rs.lost {
		p.mu.Unlock()
		return errors.New("rpc: the connection is not lost")
	}
	finished := make(chan struct{})
	rs.asking = finished
	// A successor may start once both this caller and its physical write have finished.
	// An abandoned read can only return an answer to its own caller.
	var oneFinished atomic.Bool
	release := func() {
		if oneFinished.Swap(true) {
			p.mu.Lock()
			rs.asking = nil
			close(finished)
			p.mu.Unlock()
		}
	}
	defer release()
	gen, token, read := rs.gen, rs.token, rs.fr.lastRead.Load()
	id := p.nextCallID()
	p.mu.Unlock()
	type answered struct {
		m    message
		rest io.Reader
		err  error
	}
	done := make(chan answered, 1)
	var reading atomic.Bool
	go func() {
		var a answered
		if a.err = p.beforeWrite(ctx); a.err == nil {
			params, _ := Marshal(resumeRequest{Token: token, Read: read})
			a.err = writeHandshake(w, message{ID: MessageID(id), Method: resumeMethod, Params: params})
		}
		reading.Store(true)
		release()
		if a.err == nil {
			a.err = p.beforeWrite(ctx)
		}
		if a.err == nil {
			var line []byte
			line, a.rest, a.err = ReadFirstLine(r, resumeLineMax)
			if a.err == nil {
				if err := json.Unmarshal(line, &a.m); err != nil {
					a.err = fmt.Errorf("rpc: answer to %s: %w", resumeMethod, err)
				}
			}
		}
		done <- a // only the live caller can install this candidate
	}()
	a, err := await(ctx, p.closed, done)
	if err != nil {
		go interruptHandshake(r, w, reading.Load())
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.err != nil {
		return a.err
	}
	if string(a.m.ID) != id {
		return fmt.Errorf("rpc: answer to %s: id %q", resumeMethod, a.m.ID)
	}
	if a.m.Error != nil {
		return fmt.Errorf("%w: %s", ErrResumeRefused, a.m.Error.Message)
	}
	var ans resumeAnswer
	if err := json.Unmarshal(a.m.Result, &ans); err != nil || ans.Token == "" {
		return fmt.Errorf("rpc: answer to %s: %s", resumeMethod, a.m.Result)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.isClosed() {
		return ErrClosed
	}
	if rs.gen != gen || !rs.lost {
		return errors.New("rpc: the connection changed while it resumed")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !p.lw.canResume(ans.Read) {
		// The other side took it back already; this side cannot: the connection ends here.
		return fmt.Errorf("%w: frames after %d are no longer kept", ErrResumeRefused, ans.Read)
	}
	rs.token = ans.Token
	p.installLocked(a.rest, w, ans.Read)
	return nil
}

// Closing the candidate can release wrappers without deadline support.
func interruptHandshake(r io.Reader, w io.Writer, reading bool) {
	if reading {
		if c, ok := r.(io.Closer); ok {
			_ = c.Close()
		} else if d, ok := r.(interface{ SetReadDeadline(time.Time) error }); ok {
			_ = d.SetReadDeadline(time.Now())
		}
	} else if c, ok := w.(io.Closer); ok {
		_ = c.Close()
	} else {
		interruptWrite(w)
	}
}

// AcceptResume authenticates the token and installs the transport after writing the grant.
func (p *Peer) AcceptResume(req ResumeRequest, r io.Reader, w io.Writer) error {
	p.mu.Lock()
	rs, lw := p.resume, p.lw
	ok := rs != nil && rs.on && !rs.accepting && rs.fr != nil && lw != nil && (tokenIs(req.Token, rs.token) || tokenIs(req.Token, rs.prev))
	if p.isClosed() || !ok || !lw.canResume(req.Read) {
		p.mu.Unlock()
		return ErrResumeRefused
	}
	tell := func() {}
	if !rs.lost { // its transport not seen failing (half open): lost now, as if it had
		tell = p.loseLocked(errTakenOver)
	}
	rs.accepting = true // one at a time: the token stays this one's until the answer is out
	next := newResumeToken()
	answer := struct {
		ID     MessageID    `json:"id,omitempty"`
		Result resumeAnswer `json:"result"`
	}{req.ID, resumeAnswer{Read: rs.fr.lastRead.Load(), Token: next}}
	p.mu.Unlock()
	tell()
	err := writeHandshake(w, answer)
	p.mu.Lock()
	defer p.mu.Unlock()
	rs.accepting = false
	if p.isClosed() {
		return ErrClosed
	}
	if err != nil {
		return err // the new transport failed already: still lost, its window running, a next one may come
	}
	rs.prev, rs.token = req.Token, next
	rs.sr.fresh.Store(true) // before r is read: what a read of the old one brings meanwhile confirms nothing
	p.installLocked(r, w, req.Read)
	return nil
}

// tokenIs compares a token asked with to one this side has, in constant time; "" is no token.
func tokenIs(asked, have string) bool {
	return have != "" && subtle.ConstantTimeCompare([]byte(asked), []byte(have)) == 1
}

// A byte on the new generation proves the peer received the grant; retire its previous token.
func (p *Peer) confirmResume(gen uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if rs := p.resume; rs != nil && rs.sr != nil && rs.gen == gen {
		rs.prev = ""
		rs.sr.fresh.Store(false)
	}
}

// errTakenOver is why AcceptResume lost a transport the peer had not seen fail.
var errTakenOver = errors.New("rpc: taken over by a resume on a new transport")

// RefuseResume answers req on w: this side has no connection to take back for it. The other side connects anew.
func RefuseResume(w io.Writer, req ResumeRequest) error {
	return writeHandshake(w, message{ID: req.ID, Error: &Error{Message: "rpc: resume refused", Code: CodeResumeRefused}})
}

func writeHandshake(w io.Writer, v any) error {
	line, err := encodeLine(v)
	if err != nil {
		return err
	}
	return writeWhole(w, line)
}

func (rs *resumeState) stopTimer() {
	rs.timerGen++
	if rs.timer != nil {
		rs.timer.Stop()
		rs.timer = nil
	}
}

func (p *Peer) installLocked(r io.Reader, w io.Writer, peerRead uint64) {
	rs := p.resume
	rs.gen++
	rs.lost = false
	rs.stopTimer()
	p.lw.resume(w, rs.gen, peerRead)
	rs.sr.install(r, rs.gen)
	p.lastWrite.Store(time.Now().UnixNano()) // what waits for progress counts from the new transport
}

// ReadFirstLine returns at most max bytes including LF, plus a reader that preserves all remaining input.
func ReadFirstLine(r io.Reader, max int) (line []byte, rest io.Reader, err error) {
	if max < 0 {
		return nil, r, bufio.ErrTooLong
	}
	chunk := readBuffer{r: r, buf: make([]byte, 4096)}
	for {
		chunk.end = 0
		n, readErr := chunk.readMore()
		b := chunk.buf[:n]
		end := bytes.IndexByte(b, '\n') + 1
		take := min(n, max-len(line))
		if end > 0 {
			take = min(take, end)
		}
		line = append(line, b[:take]...)
		if end == 0 || take != end {
			if take > 0 && len(line) == max && resumePrefix(line) {
				err = ErrResumeRefused
			} else if take == n {
				if readErr != nil {
					return line, r, readErr
				}
				continue
			} else {
				err = bufio.ErrTooLong
			}
		}
		rest = r
		if readErr != nil {
			rest = &pendingReadError{r, readErr}
		}
		if take < n {
			rest = io.MultiReader(bytes.NewReader(bytes.Clone(b[take:])), rest)
		}
		return line, rest, err
	}
}

// Deliver an error that accompanied prefetched bytes before reading the transport again.
type pendingReadError struct {
	io.Reader
	err error
}

func (r *pendingReadError) Read(b []byte) (int, error) {
	if err := r.err; err != nil {
		r.err = nil
		return 0, err
	}
	return r.Reader.Read(b)
}

// An oversized ordinary first message can still start a connection. An identifiable resume
// must be refused before the attach loop can replace its current peer with that connection.
func resumePrefix(line []byte) bool {
	d := jsontext.NewDecoder(bytes.NewReader(line), wireJSON)
	if tok, err := d.ReadToken(); err != nil || tok.Kind() != '{' {
		return false
	}
	var resume bool
	for d.PeekKind() == '"' {
		start := d.InputOffset()
		name, err := d.ReadToken()
		if err != nil {
			return resume || errors.Is(err, io.ErrUnexpectedEOF) && possibleString(line[start:], "method", true)
		}
		if strings.EqualFold(name.String(), "method") {
			switch d.PeekKind() {
			case '"', 0:
				start = d.InputOffset()
				method, err := d.ReadToken()
				if err != nil {
					return resume || errors.Is(err, io.ErrUnexpectedEOF) && possibleString(line[start:], resumeMethod, false)
				}
				resume = method.String() == resumeMethod
				continue
			}
		}
		if d.SkipValue() != nil {
			break
		}
	}
	return resume
}

// Compare the part of an unfinished JSON string that the decoder could verify.
func possibleString(raw []byte, want string, foldCase bool) bool {
	raw = bytes.TrimLeft(raw, ",: \t\r\n")
	if len(raw) == 0 {
		return true
	}
	if raw[0] != '"' || len(raw) > 1+6*len(want) {
		return false
	}
	s := string(raw[1:])
	for _, c := range want {
		if s == "" {
			return true
		}
		r, _, rest, err := strconv.UnquoteChar(s, '"')
		if err != nil {
			partial := strings.ToLower(s)
			return strings.HasPrefix(fmt.Sprintf(`\u%04x`, c), partial) ||
				foldCase && strings.HasPrefix(fmt.Sprintf(`\u%04x`, unicode.ToUpper(c)), partial)
		}
		if r != c && !(foldCase && unicode.ToLower(r) == c) {
			return false
		}
		s = rest
	}
	return s == ""
}

// swapReader signals generation changes before returning replacement transport bytes.
type swapReader struct {
	p    *Peer
	mu   sync.Mutex
	r    io.Reader
	gen  uint64
	seen uint64        // the generation the reader read from last: the first read after another is errResumed
	next chan struct{} // closed when the next generation is installed
	// Track the outstanding read by generation and monotonic start time.
	waitGen   uint64
	waitSince time.Time
	pending   error // returned with bytes on this generation, delivered on the next read
	// fresh: an AcceptResume installed the transport and nothing came on it yet (confirmResume).
	fresh atomic.Bool
}

func newSwapReader(p *Peer, r io.Reader) *swapReader {
	return &swapReader{p: p, r: r, next: make(chan struct{})}
}

func (s *swapReader) Read(b []byte) (int, error) {
	s.mu.Lock()
	r, gen, next := s.r, s.gen, s.next
	if s.seen != gen { // a transport installed since the last read, however that read ended: what was left of the old goes
		s.seen = gen
		s.mu.Unlock()
		return 0, errResumed
	}
	err := s.pending
	s.pending = nil
	if err == nil {
		s.waitGen, s.waitSince = gen, time.Now()
		s.mu.Unlock()
		var n int
		n, err = r.Read(b)
		s.mu.Lock()
		if s.gen == gen {
			s.waitSince = time.Time{}
			if n > 0 {
				s.pending = err
			}
		}
		s.mu.Unlock()
		if n > 0 && s.fresh.Load() {
			s.p.confirmResume(gen)
		}
		if n > 0 || err == nil {
			return n, nil
		}
	} else {
		s.mu.Unlock()
	}
	if !s.p.lose(err, gen) {
		return 0, err
	}
	select {
	case <-next:
		s.mu.Lock()
		s.seen = s.gen
		s.mu.Unlock()
		return 0, errResumed
	case <-s.p.closed:
		return 0, err
	}
}

func (s *swapReader) install(r io.Reader, gen uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.r, s.gen, s.pending = r, gen, nil
	s.waitSince = time.Time{}
	close(s.next)
	s.next = make(chan struct{})
}

// errStale is why watchStale lost a transport.
var errStale = errors.New("rpc: nothing read while frames waited to be acknowledged")

// A silent transport is stale only while a read and an unacknowledged frame both exceed the budget.
func (p *Peer) watchStale(stale, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-p.closed:
			return
		case <-tick.C:
		}
		if tell := p.staleLoss(stale); tell != nil {
			tell()
		}
	}
}

// Commit loss while the read, generation and oldest frame are protected together.
func (p *Peer) staleLoss(stale time.Duration) func() {
	p.mu.Lock()
	defer p.mu.Unlock()
	rs, lw := p.resume, p.lw
	if p.isClosed() || rs == nil || !rs.on || rs.lost || rs.sr == nil || lw == nil {
		return nil
	}
	sr := rs.sr
	sr.mu.Lock()
	defer sr.mu.Unlock()
	if !lw.mu.TryLock() { // a dispatch filter may itself need the peer lock
		return nil
	}
	defer lw.mu.Unlock()
	now := time.Now()
	if sr.waitGen != rs.gen || sr.waitSince.IsZero() || now.Sub(sr.waitSince) <= stale ||
		len(lw.kept) == 0 || now.Sub(lw.kept[0].at) <= stale || !lw.keptAfterLocked(lw.ackedThrough) {
		return nil
	}
	return p.markLostLocked(fmt.Errorf("%w for %s", errStale, now.Sub(sr.waitSince).Round(time.Second)))
}
