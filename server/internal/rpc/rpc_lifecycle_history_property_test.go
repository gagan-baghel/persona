package rpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// The fake peer's single read stream and write callback let a trace schedule
// reply publication, cancellation, physical loss and logical closure separately.
func historyPeer(t *testing.T, w io.Writer, setup func(*Peer)) (*Peer, *io.PipeWriter, func()) {
	t.Helper()
	r, in := io.Pipe()
	p := New("h", w)
	if setup != nil {
		setup(p)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- p.Serve(ctx, r) }()
	return p, in, func() { p.Close(io.EOF); cancel(); _ = in.Close(); _ = r.Close(); <-served }
}

func historyReply(t *testing.T, w io.Writer, id string, result any) {
	t.Helper()
	raw, err := Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	b, err := encodeLine(message{ID: MessageID(id), Result: raw})
	if err != nil {
		t.Fatal(err)
	}
	if err = writeWhole(w, b); err != nil {
		t.Fatal(err)
	}
}

func TestLifecycleHistory(t *testing.T) {
	historyClock(t, "RPC-CANCEL-GRACE", 0x708f0331035af94e, func(t *testing.T, r *rand.Rand, i int) { // #21701, #7642
		sent := make(chan message, 2)
		w := scriptWriter{func(b []byte) (int, error) {
			var m message
			if err := json.Unmarshal(b, &m); err != nil {
				return 0, err
			}
			sent <- m
			return len(b), nil
		}}
		p, in, stop := historyPeer(t, w, func(p *Peer) { p.Cancels = map[string]bool{"save": true} })
		defer stop()
		ctx, cancel := context.WithCancel(context.Background())
		grace := time.Duration(1+r.IntN(25)) * time.Millisecond
		if i%3 == 1 {
			grace = 0
		}
		done := make(chan error, 1)
		var got int
		go func() { done <- p.CallWithCancelGrace(ctx, "save", nil, &got, grace) }()
		req := <-sent
		synctest.Wait()
		cancel()
		c := <-sent
		if req.Method != "save" || c.Event != cancelEvent {
			t.Fatal(req, c)
		}
		if i%3 == 0 {
			historyReply(t, in, string(req.ID), i+1)
		}
		err := <-done
		if i%3 == 0 {
			if err != nil || got != i+1 {
				t.Fatal(got, err)
			}
		} else if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if p.Pending() != 0 || len(sent) != 0 {
			t.Fatal("duplicate dispatch or retained waiter")
		}
	})
	historyClock(t, "RPC-CONNECTION-LIFETIME", 0x47d2659b2fcba5a9, func(t *testing.T, r *rand.Rand, i int) { // #3219
		seen := make(chan [2]context.Context, 1)
		p, in, stop := historyPeer(t, io.Discard, func(p *Peer) {
			p.Limits.ConcurrentRequests = 2
			p.OnRequest = func(ctx context.Context, _ string, _ json.RawMessage) (any, error) {
				seen <- [2]context.Context{ctx, ConnContext(ctx)}
				return i, nil
			}
		})
		_, _ = fmt.Fprintf(in, "{\"id\":\"%d\",\"method\":\"watch\"}\n", r.Uint32())
		ctxs := <-seen
		synctest.Wait()
		if ctxs[0].Err() == nil || ctxs[1].Err() != nil {
			t.Fatal("watch lifetime")
		}
		if err := p.Notify("watch.changed", i); err != nil {
			t.Fatal(err)
		}
		stop()
		if ctxs[1].Err() == nil {
			t.Fatal("connection context survived close")
		}
	})
	historyClock(t, "RPC-DRAIN", 0x7c2fb12e28718da8, func(t *testing.T, r *rand.Rand, i int) { // #5356
		p, in, stop := historyPeer(t, io.Discard, nil)
		defer stop()
		done := make(chan error, 1)
		var out int
		go func() { done <- p.Call(context.Background(), "before", nil, &out) }()
		synctest.Wait()
		p.SuspendCalls()
		wait := make(chan error, 1)
		go func() { wait <- p.WaitPending(context.Background()) }()
		synctest.Wait()
		if len(wait) != 0 || p.Pending() != 1 || !errors.Is(p.Call(context.Background(), "after", nil, nil), ErrSuspended) {
			t.Fatal("drain admitted work or returned early")
		}
		n := r.Int()
		historyReply(t, in, "h1", n)
		if err := <-wait; err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil || out != n || p.Pending() != 0 {
			t.Fatal(out, n, err)
		}
	})
	historyClock(t, "RPC-REPLY-WINS", 0x0924ae2f5d36b85e, func(t *testing.T, r *rand.Rand, i int) { // #5356
		w := newStuckWriter()
		release := w.release
		p, in, stop := historyPeer(t, w, nil)
		defer stop()
		want := r.Int()
		var got int
		done := make(chan error, 1)
		go func() { done <- p.Call(context.Background(), "write", nil, &got) }()
		<-w.started
		historyReply(t, in, "h1", want)
		synctest.Wait()
		if p.Pending() != 0 {
			t.Fatal("reply not published")
		}
		p.Close(io.EOF)
		close(release)
		if err := <-done; err != nil || got != want {
			t.Fatal(got, want, err)
		}
	})
	for _, tc := range []struct {
		id   string
		seed uint64
	}{
		{"RPC-REQUEST-CANCEL", 0x9657c46df375ce13},           // #2722
		{"RPC-SYNCHRONOUS-CANCEL-CLASS", 0x68d028f468a209a9}, // #6374
	} {
		historyClock(t, tc.id, tc.seed, func(t *testing.T, r *rand.Rand, i int) {
			requests := make(chan context.Context, 2)
			release := make(chan struct{})
			var written bytes.Buffer
			p, in, stop := historyPeer(t, &written, func(p *Peer) {
				p.OnRequest = func(ctx context.Context, method string, _ json.RawMessage) (any, error) {
					if method != "barrier" {
						requests <- ctx
						<-release
					}
					return method, nil
				}
			})
			_, _ = io.WriteString(in, "{\"id\":\"a\",\"method\":\"held\"}\n")
			a := <-requests
			_, _ = io.WriteString(in, "{\"id\":\"b\",\"method\":\"ordinary\"}\n")
			b := <-requests
			canceled := a
			other := b
			id := "a"
			if r.IntN(2) == 0 {
				id = "b"
				canceled, other = b, a
			}
			_, _ = fmt.Fprintf(in, "{\"event\":\"rpc.cancel\",\"params\":{\"id\":\"%s\"}}\n{\"id\":\"c\",\"method\":\"barrier\"}\n", id)
			synctest.Wait()
			if canceled.Err() != context.Canceled || other.Err() != nil || !strings.Contains(written.String(), `"result":"barrier"`) {
				t.Fatal("cancel crossed IDs or barrier")
			}
			close(release)
			synctest.Wait()
			stop()
			// The sender opts in per method. A detached legacy operation never
			// receives a cancel; a following write provides the ordered barrier.
			var wire bytes.Buffer
			p = New("h", &wire)
			p.Cancels = map[string]bool{"held": true}
			method := []string{"held", "ordinary"}[i%2]
			ctx, cancel := context.WithCancel(context.Background())
			ch := make(chan error, 1)
			go func() { ch <- p.Call(ctx, method, nil, nil) }()
			synctest.Wait()
			cancel()
			if err := <-ch; !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			if err := p.Notify("barrier", nil); err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSpace(wire.String()), "\n")
			if strings.Contains(wire.String(), cancelEvent) != (method == "held") || !strings.Contains(lines[len(lines)-1], "barrier") {
				t.Fatal(wire.String())
			}
			p.Close(nil)
		})
	}
	historyClock(t, "RPC-WRITER-CANCEL", 0xf41aa0832294c978, func(t *testing.T, r *rand.Rand, i int) { // #1594, #3135
		w := newStuckWriter()
		p := New("h", w)
		first := make(chan error, 1)
		go func() { first <- p.Notify("first", i) }()
		<-w.started
		ctx, cancel := context.WithCancel(context.Background())
		ch := make(chan error, 1)
		go func() { ch <- p.Call(ctx, "second", r.Uint32(), nil) }()
		synctest.Wait()
		if i%2 == 0 {
			cancel()
		} else {
			p.Close(io.EOF)
		}
		if err := <-ch; !errors.Is(err, ErrNotSent) || errors.Is(err, ErrDropped) {
			t.Fatal(err)
		}
		close(w.release)
		<-first
		cancel()
		p.Close(nil)
		if p.Pending() != 0 || strings.Contains(w.String(), "second") {
			t.Fatal("late dispatch or waiter")
		}
	})
	historyClock(t, "RPC-TRANSPORT-ERROR", 0xe19d5cac44942b32, func(t *testing.T, r *rand.Rand, i int) { // #19177, #7642, #5514
		errWire := errors.New("transport failed")
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var writes int
		p := New("h", scriptWriter{func(b []byte) (int, error) {
			writes++
			if writes > 1 {
				return len(b), nil
			}
			n := 1 + r.IntN(len(b)-1)
			switch i % 3 {
			case 0:
				return n, context.Canceled
			case 1:
				return n, nil
			default:
				return len(b), errWire
			}
		}})
		err := p.Call(ctx, "write", nil, nil)
		want := []error{context.Canceled, io.ErrShortWrite, errWire}[i%3]
		if !errors.Is(err, want) || !errors.Is(err, ErrDropped) || errors.Is(err, ErrNotSent) || errors.Is(err, ErrNotWritten) {
			t.Fatalf("delivery %v, cause %v", err, want)
		}
		err = p.Notify("next", true)
		synctest.Wait() // terminal close wakes the caller before the failed writer releases its ID
		if i%3 == 2 {
			requireOK(t, err)
			requireEqual(t, writes, 2)
		} else if !errors.Is(err, ErrNotSent) || writes != 1 || p.Pending() != 0 {
			t.Fatal("poisoned stream reused", err, writes)
		}
	})
}

func historyResumable() *Peer {
	p := New("h", io.Discard)
	p.EnableLanes(nil, nil)
	p.EnableResume(time.Second)
	p.resume.on = true
	p.resume.token = "current"
	lw := p.frameWriter()
	lw.keep = true
	p.out.Store(lw)
	p.resume.fr = newFrameReader(nil, 2048)
	p.resume.sr = newSwapReader(p, strings.NewReader(""))
	return p
}

func TestResumeHistory(t *testing.T) {
	history(t, "RPC-RESUME-GAP", 0xfb9a8a416aea47e5, func(t *testing.T, r *rand.Rand, i int) { // #10829
		n := 2 + r.IntN(12)
		var first, replay []byte
		for seq := 1; seq <= n; seq++ {
			first = append(first, oneFrame(LaneEvents, 0, true, uint64(seq), []byte{byte(seq)})...)
		}
		for seq := 1 + r.IntN(n); seq <= n; seq++ {
			replay = append(replay, oneFrame(LaneEvents, 0, true, uint64(seq), []byte{byte(seq)})...)
		}
		next := n + 1 + i%2
		replay = append(replay, oneFrame(LaneEvents, 0, true, uint64(next), []byte{byte(next)})...)
		fr := newFrameReader(&resumedReader{parts: [][]byte{first, replay}}, 128)
		count := 0
		for fr.Scan() {
			count++
			if !bytes.Equal(fr.Bytes(), []byte{byte(count)}) {
				t.Fatal("duplicated frame", count, fr.Bytes())
			}
		}
		if count != n+1-i%2 || errors.Is(fr.Err(), ErrFrame) != (i%2 == 1) {
			t.Fatal(count, fr.Err())
		}
	})
	history(t, "RPC-RESUME-ONCE", 0xd7361ee0f2d6f0f1, func(t *testing.T, r *rand.Rand, i int) { // #10829
		// Lose the cumulative ACK after delivery. The sender replays exactly
		// its suffix; the receiver may already have dispatched part of it.
		lw := newLaneWriter(io.Discard, nil, nil, nil)
		lw.keep = true
		n := 4 + r.IntN(16)
		received := 1 + r.IntN(n)
		ack := r.IntN(received)
		var first []byte
		want := make([][]byte, n)
		for k := range n {
			m := message{Event: "event", Params: Marshaled("true")}
			if k%2 == 0 {
				m = message{ID: MessageID(fmt.Sprint(k)), Method: "call", Params: Marshaled("null")}
			}
			want[k], _ = encodeLine(m)
			f := oneFrame(LaneInteractive, 0, true, uint64(k+1), want[k])
			lw.seq++
			lw.keepLocked(lw.seq, f, time.Now())
			if k < received {
				first = append(first, f...)
			}
		}
		lw.resume(io.Discard, 1, uint64(ack))
		again := lw.resendLocked(nil)
		if lw.resent != int64(n-ack) {
			t.Fatal("incorrect replay suffix", lw.resent)
		}
		fr := newFrameReader(&resumedReader{parts: [][]byte{first, again}}, 1024)
		var decoder envelopeDecoder
		for k := range n {
			var m message
			if !fr.Scan() || !bytes.Equal(fr.Bytes(), want[k]) || decoder.decodeEnvelope(bytes.TrimSpace(fr.Bytes()), false, false, &m) != nil || k%2 == 0 && m.Method != "call" {
				t.Fatal("dispatch", k)
			}
		}
		if fr.Scan() || fr.Err() != nil {
			t.Fatal("extra dispatch", fr.Err())
		}
	})
	historyClock(t, "RPC-RESUME-ACK", 0x9e89daecf2ceff93, func(t *testing.T, r *rand.Rand, i int) { // #10829
		p := historyResumable()
		defer p.Close(nil)
		var wire bytes.Buffer
		lw := p.lw
		lw.w = &wire
		lw.start()
		f := oneFrame(LaneBulk, uint16(r.Uint32()), true, 1, []byte("one"))
		fr := newFrameReader(bytes.NewReader(f), 1024)
		fr.ackAll = lw.ackAll
		if !fr.Scan() {
			t.Fatal(fr.Err())
		}
		// Application takes no further read while the ACK timer expires.
		<-time.After(allAckDelay + time.Millisecond)
		synctest.Wait()
		h, _ := heads(t, wire.Bytes())
		if len(h) != 1 || h[0].kind != frameAck || h[0].seq != 1 {
			t.Fatal("missing timed ACK", h)
		}
	})
	historyClock(t, "RPC-RESUME-LIFECYCLE", 0x5d83bbe4c53547e9, func(t *testing.T, r *rand.Rand, i int) { // #10829
		p := historyResumable()
		span := time.Duration(10+r.IntN(100)) * time.Millisecond
		p.resume.window = 2 * span
		if !p.Lose(io.EOF) || !p.Lost() {
			t.Fatal("not waiting for resume")
		}
		<-time.After(span)
		if p.isClosed() || !p.Resumable() {
			t.Fatal("premature close")
		}
		if i%2 == 0 {
			p.Close(io.EOF)
		} else {
			<-time.After(2 * span)
			synctest.Wait()
		}
		if !p.isClosed() || p.Lost() || p.Resumable() {
			t.Fatal("terminal advertised resumption")
		}
		var attempted bytes.Buffer
		if err := p.Resume(context.Background(), strings.NewReader(""), &attempted); !errors.Is(err, ErrClosed) || attempted.Len() != 0 {
			t.Fatal("I/O after terminal close", err)
		}
	})
	historyClock(t, "RPC-RESUME-TIMER", 0x2af50478c60b1194, func(t *testing.T, r *rand.Rand, i int) { // #17371
		p := historyResumable()
		defer p.Close(nil)
		expired := make(chan func(), 1)
		p.resume.window = time.Duration(1+r.IntN(10)) * time.Millisecond
		p.resume.testWindowExpire = func(expire func()) { expired <- expire }
		if !p.Lose(io.EOF) {
			t.Fatal("loss")
		}
		old := <-expired
		p.mu.Lock()
		p.installLocked(strings.NewReader(""), io.Discard, 0)
		p.mu.Unlock()
		if i%2 == 0 {
			p.Lose(io.ErrClosedPipe)
		}
		old()
		if p.isClosed() {
			t.Fatal("old expiry killed new generation")
		}
		p.Close(nil)
		if p.resume.timer != nil {
			t.Fatal("terminal timer retained")
		}
	})
	historyClock(t, "RPC-RESUME-STALE", 0xe227dfbd46132e10, func(t *testing.T, r *rand.Rand, i int) { // #17422, #10829
		p := historyResumable()
		defer p.Close(nil)
		age := time.Duration(1+r.IntN(20)) * time.Millisecond
		then := time.Now().Add(-3 * age)
		p.lw.seq = 1
		p.lw.keepLocked(1, []byte("frame"), then)
		sr := p.resume.sr
		p.resume.gen, p.lw.gen, sr.gen = 1, 1, 1
		sr.waitGen, sr.waitSince = 0, then
		if p.staleLoss(age) != nil {
			t.Fatal("unwinding old read lost new transport")
		}
		sr.waitGen = 1
		sr.waitSince = time.Time{}
		if p.staleLoss(age) != nil {
			t.Fatal("completed read counted as blocked")
		}
		sr.waitSince = time.Now()
		if p.staleLoss(age) != nil {
			t.Fatal("new read inherited prior age")
		}
		sr.waitSince = then
		if i%2 != 0 {
			p.lw.dropKeptLocked(1, time.Now())
		}
		loss := p.staleLoss(age)
		if (loss != nil) != (i%2 == 0) {
			t.Fatal("stale verdict")
		}
		if loss != nil {
			loss()
		}
	})
	historyClock(t, "RPC-RESUME-TOKEN", 0x4b23932091f86d5d, func(t *testing.T, r *rand.Rand, i int) { // #10829
		p := historyResumable()
		defer p.Close(nil)
		accept := func(token string, read uint64) error {
			return p.AcceptResume(ResumeRequest{ID: "x", Token: token, Read: read}, strings.NewReader("x"), io.Discard)
		}
		if err := accept("foreign", 0); !errors.Is(err, ErrResumeRefused) {
			t.Fatal("foreign token", err)
		}
		if err := accept("current", 0); err != nil {
			t.Fatal(err)
		}
		if err := accept("current", 0); err != nil {
			t.Fatal("lost confirmation", err)
		}
		token, gen := p.resume.token, p.resume.gen
		p.confirmResume(gen - 1)
		if p.resume.prev == "" {
			t.Fatal("old generation confirmed")
		}
		var b [1]byte
		_, err := p.resume.sr.Read(b[:])
		if err != errResumed {
			t.Fatal(err)
		}
		if n, err := p.resume.sr.Read(b[:]); n != 1 || err != nil {
			t.Fatal(n, err)
		}
		if err = accept("current", 0); !errors.Is(err, ErrResumeRefused) {
			t.Fatal("retired token", err)
		}
		if err = accept(token, 1+uint64(r.IntN(5))); !errors.Is(err, ErrResumeRefused) {
			t.Fatal("future read watermark", err)
		}
	})
	history(t, "RPC-RESUME-RELEASE", 0x0abcc72bf2019db1, func(t *testing.T, r *rand.Rand, i int) { // #17022
		lw := newLaneWriter(io.Discard, nil, nil, nil)
		lw.keep = true
		now := time.Now()
		var held []*outLine
		for n := 1 + r.IntN(16); n > 0; n-- {
			lw.seq++
			lw.keepLocked(lw.seq, []byte("frame"), now)
			held = append(held, &outLine{done: make(chan error, 2)})
		}
		lw.held = slices.Clone(held)
		lw.resume(io.Discard, 1, lw.seq-uint64(i%2))
		if i%2 != 0 {
			if err := lw.acked(lw.seq, 0); err != nil {
				t.Fatal(err)
			}
		}
		lw.releaseHeldLocked()
		lw.releaseHeldLocked()
		for _, l := range held {
			if len(l.done) != 1 || <-l.done != nil {
				t.Fatal("incorrect release count")
			}
		}
		if lw.keptBytes != 0 || lw.resend != -1 || len(lw.held) != 0 {
			t.Fatal("replay retained")
		}
	})
}

func TestFirstLineAndReaderErrors(t *testing.T) {
	for _, limit := range []int{0, 1, 4095, 4096, 4097, resumeLineMax} {
		for _, delta := range []int{-1, 0, 1, 4096} {
			n := max(1, limit+delta)
			input := strings.Repeat("a", n-1) + "\nrest"
			line, rest, err := ReadFirstLine(strings.NewReader(input), limit)
			tail, rerr := io.ReadAll(rest)
			if (n > limit) != errors.Is(err, bufio.ErrTooLong) || len(line) > limit || rerr != nil || string(line)+string(tail) != input {
				t.Fatalf("Z12: limit=%d, n=%d, got %d %v %v", limit, n, len(line), err, rerr)
			}
		}
	}
	readOnce := func(data string) io.Reader {
		return readerFunc(func(b []byte) (int, error) {
			if data == "" {
				return 0, io.EOF
			}
			n := copy(b, data)
			data = data[n:]
			return n, io.ErrClosedPipe
		})
	}
	_, rest, err := ReadFirstLine(readOnce("a\nsuffix"), 32)
	tail, err2 := io.ReadAll(rest)
	if err != nil || string(tail) != "suffix" || err2 != io.ErrClosedPipe {
		t.Fatal(err, string(tail), err2)
	}
	s := newSwapReader(New("h", io.Discard), readOnce("abc"))
	all, err := io.ReadAll(s)
	if string(all) != "abc" || err != io.ErrClosedPipe {
		t.Fatal(string(all), err)
	}
}

type deadlineWriter struct {
	*stuckWriter
	deadlines int
}

func (w *deadlineWriter) SetWriteDeadline(time.Time) error { w.deadlines++; return nil }

func TestActiveWriteCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, framed := range []bool{false, true} {
			w := &deadlineWriter{stuckWriter: newStuckWriter()}
			p := New("h", w)
			if framed {
				p.EnableLanes(nil, nil)
				lw := p.frameWriter()
				p.out.Store(lw)
				lw.start()
			}
			ctx, cancel := context.WithCancel(context.Background())
			done := async(func() error { return p.Call(ctx, "save", 1, nil) })
			<-w.started
			p.SuspendCalls()
			cancel()
			err := <-done
			if !errors.Is(err, context.Canceled) || errors.Is(err, ErrClosed) || errors.Is(err, ErrNotSent) || w.deadlines != 0 {
				t.Fatal("caller's cancellation affected the transport", framed, err, w.deadlines)
			}
			drained := async(func() error { return p.WaitPending(t.Context()) })
			synctest.Wait()
			require(t, !ready(drained) && p.Pending() == 1, "drained during a physical write")
			close(w.release)
			requireOK(t, <-drained)
			requireOK(t, p.Notify("next", nil))
			p.Close(nil)
		}
	})
}

type interruptibleWrite struct {
	entered, stop chan struct{}
	once          sync.Once
	count         int
}

func (w *interruptibleWrite) Write(b []byte) (int, error) {
	w.count++
	if w.count == 1 && w.entered == nil {
		return len(b), nil
	}
	close(w.entered)
	<-w.stop
	return 1, io.ErrClosedPipe
}
func (w *interruptibleWrite) InterruptWrite() { w.once.Do(func() { close(w.stop) }) }

func TestBoundedControlAndTeardown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, activeCancel := range []bool{false, true} {
			w := &interruptibleWrite{stop: make(chan struct{})}
			if !activeCancel {
				w.entered = make(chan struct{})
			}
			p := New("h", w)
			p.Cancels = map[string]bool{"wait": true}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			start := time.Now()
			go func() { done <- p.CallWithCancelGrace(ctx, "wait", nil, nil, 20*time.Millisecond) }()
			synctest.Wait()
			if activeCancel {
				w.entered = make(chan struct{})
			}
			cancel()
			err := <-done
			synctest.Wait()
			if activeCancel {
				requireErrorIs(t, err, context.Canceled)
				requireEqual(t, time.Since(start), 250*time.Millisecond)
				require(t, !p.isClosed(), "cancel delivery timed out the live transport")
				p.Close(io.EOF)
				synctest.Wait()
			}
			require(t, p.isClosed() && p.Pending() == 0 && len(p.wsem) == 0, "partial write or writer survived teardown")
		}
		// A queued cancel outlives the caller's wait and precedes the next write.
		var wire bytes.Buffer
		p := New("h", &wire)
		p.Cancels = map[string]bool{"wait": true}
		ctx, cancel := context.WithCancel(context.Background())
		ch := make(chan error, 1)
		go func() { ch <- p.CallWithCancelGrace(ctx, "wait", nil, nil, 5*time.Millisecond) }()
		synctest.Wait()
		p.wsem <- struct{}{}
		cancel()
		if err := <-ch; !errors.Is(err, context.Canceled) || p.Pending() != 1 {
			t.Fatal(err)
		}
		<-p.wsem
		requireOK(t, p.WaitPending(t.Context()))
		requireOK(t, p.Notify("barrier", nil))
		body := wire.String()
		require(t, strings.Count(body, cancelEvent) == 1 && strings.Index(body, cancelEvent) < strings.Index(body, "barrier"), "cancel order: %s", body)
		p.Close(nil)
	})
}

func TestOutgoingAdmissionAndNegotiation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Drive the real admission transitions with byte counts, without
		// allocating a 64 MiB fixture. A control message has an independent class.
		p := New("h", io.Discard)
		defer p.Close(nil)
		g := &p.outgoing[LaneEvents]
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		if err := g.reserve(ctx, p, &writeObservation{}); err != nil {
			t.Fatal(err)
		}
		if err := g.charge(ctx, p, &writeObservation{}, queuedBytes); err != nil {
			t.Fatal(err)
		}
		var encoded bool
		done := make(chan error, 1)
		go func() {
			done <- p.NotifyContext(ctx, "next", callMarshalFunc(func() ([]byte, error) { encoded = true; return []byte("1"), nil }))
		}()
		synctest.Wait()
		if encoded {
			t.Fatal("encoded before capacity available")
		}
		if err := p.Notify(cancelEvent, nil); err != nil {
			t.Fatal("control blocked behind ordinary traffic", err)
		}
		cancel()
		if err := <-done; !errors.Is(err, ErrNotSent) || encoded {
			t.Fatal("canceled before encoding", err)
		}
		g.release(queuedBytes)
		for range queuedLines {
			if err := g.reserve(context.Background(), p, &writeObservation{}); err != nil {
				t.Fatal(err)
			}
			if err := g.charge(context.Background(), p, &writeObservation{}, 1); err != nil {
				t.Fatal(err)
			}
		}
		if err := p.NotifyContext(ctx, "next", 1); !errors.Is(err, ErrNotSent) {
			t.Fatal("message ceiling", err)
		}
		for range queuedLines {
			g.release(1)
		}
		if err := p.Notify("after", true); err != nil {
			t.Fatal(err)
		}
		p.EnableLanes(nil, nil)
		p.Limits.PendingCalls = 1
		id, _, err := p.register("held", "", false)
		if err != nil {
			t.Fatal(err)
		}
		if err = p.UpgradeLanes(context.Background()); err == nil || p.Pending() != 1 {
			t.Fatal("negotiation bypassed pending cap", err)
		}
		p.retire(id, nil)
		p.SuspendCalls()
		if err = p.UpgradeLanes(context.Background()); !errors.Is(err, ErrSuspended) {
			t.Fatal(err)
		}
	})
}

func TestTerminalAndLateCallbacks(t *testing.T) {
	p := New("h", io.Discard)
	p.EnableLanes(nil, nil)
	lw := p.frameWriter()
	p.out.Store(lw)
	lw.keep = true
	lw.keepLocked(1, []byte("kept"), time.Now())
	p.Close(nil)
	if _, err := lw.enqueue(&outLine{b: []byte("late"), lane: LaneEvents}); !errors.Is(err, ErrClosed) || len(lw.kept) != 0 {
		t.Fatal(err, len(lw.kept))
	}
	var seen bool
	p.OnEvent = func(string, json.RawMessage) { seen = true }
	if err := p.Serve(context.Background(), strings.NewReader("{\"event\":\"late\"}\n")); !errors.Is(err, ErrClosed) || seen {
		t.Fatal("terminal dispatch", err)
	}
	h := &replyHooks{}
	ctx := context.WithValue(context.Background(), replyKey{}, h)
	calls := 0
	if !AfterReply(ctx, func() { calls++ }) {
		t.Fatal("early hook rejected")
	}
	h.run()
	if AfterReply(ctx, func() { calls++ }) || calls != 1 {
		t.Fatal("late hook stranded")
	}
	if err := RefuseResume(scriptWriter{func([]byte) (int, error) { return 1, nil }}, ResumeRequest{ID: "x"}); !errors.Is(err, io.ErrShortWrite) {
		t.Fatal("short handshake write", err)
	}
}

func TestActiveRequestFinishesBeforeItsCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		entered, release := make(chan struct{}), make(chan struct{})
		var wire []message
		p, in, stop := historyPeer(t, scriptWriter{func(b []byte) (int, error) {
			var m message
			if err := json.Unmarshal(b, &m); err != nil {
				return 0, err
			}
			wire = append(wire, m)
			if len(wire) == 1 {
				close(entered)
				<-release
			}
			return len(b), nil
		}}, func(p *Peer) { p.Cancels = map[string]bool{"update": true} })
		defer stop()
		ctx, cancel := context.WithCancel(context.Background())
		var result int
		done := make(chan error, 1)
		go func() { done <- p.CallWithCancelGrace(ctx, "update", nil, &result, 20*time.Millisecond) }()
		<-entered
		cancel()
		synctest.Wait()
		if len(wire) != 1 {
			t.Fatal("cancel overtook active request")
		}
		<-time.After(30 * time.Millisecond)
		close(release)
		synctest.Wait()
		if len(wire) != 2 || wire[0].Method != "update" || wire[1].Event != cancelEvent {
			t.Fatal(wire)
		}
		<-time.After(15 * time.Millisecond)
		historyReply(t, in, "h1", 42)
		if err := <-done; err != nil || result != 42 {
			t.Fatal("lost authoritative reply", result, err)
		}
	})
}

func TestAbandonedResumeOwnsItsHandshake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, reading := range []bool{false, true} {
			p, remote := historyResumable(), historyResumable()
			p.Lose(io.EOF)
			remote.Lose(io.EOF)
			accept := func(b []byte, grant io.Writer) (int, error) {
				req, ok := ParseResume(b)
				if !ok {
					return 0, ErrResumeRefused
				}
				return len(b), remote.AcceptResume(req, strings.NewReader(""), grant)
			}
			entered, release := make(chan struct{}), make(chan struct{})
			block := func() { close(entered); <-release }
			var w io.Writer = scriptWriter{func(b []byte) (int, error) { block(); return accept(b, failingWriter{}) }}
			var r io.Reader = strings.NewReader("")
			if reading {
				w = io.Discard
				r = readerFunc(func([]byte) (int, error) { block(); return 0, io.EOF })
			}
			ctx, cancel := context.WithCancel(t.Context())
			done := async(func() error { return p.Resume(ctx, r, w) })
			<-entered
			cancel()
			requireErrorIs(t, <-done, context.Canceled)
			var grant bytes.Buffer
			next := async(func() error {
				return p.Resume(t.Context(), &grant, scriptWriter{func(b []byte) (int, error) { return accept(b, &grant) }})
			})
			synctest.Wait()
			if !reading {
				require(t, remote.Lost(), "replacement reached responder before the old Write exited")
				close(release)
			}
			requireOK(t, <-next)
			if reading {
				close(release)
			}
			synctest.Wait()
			for _, peer := range []*Peer{p, remote} {
				gen, live := peer.TransportEpoch()
				require(t, gen == 1 && live, "replacement epoch %d, live %t", gen, live)
			}
			p.Close(nil)
			remote.Close(nil)
		}
	})
}

// TestNotifyZeroByteWriteErrorKeepsPeerOpen verifies that a transport write
// returning (0, err) without writing any bytes onto the stream leaves the peer
// open and reusable for subsequent Notify calls (matching pre-overhaul behavior
// required by hub task-viewer retry logic).
func TestNotifyZeroByteWriteErrorKeepsPeerOpen(t *testing.T) {
	var attempts int
	failing := true
	errTemp := io.ErrNoProgress
	p := New("h", scriptWriter{func(b []byte) (int, error) {
		attempts++
		if failing {
			return 0, errTemp
		}
		return len(b), nil
	}})
	defer p.Close(nil)
	if err := p.Notify("stream.ack", 3); !errors.Is(err, errTemp) || !errors.Is(err, ErrNotSent) || errors.Is(err, ErrDropped) {
		t.Fatalf("zero-byte ACK refusal = %v", err)
	}
	if p.isClosed() {
		t.Fatal("zero-byte write error closed peer")
	}
	failing = false
	if err := p.Notify("ev", "second"); err != nil {
		t.Fatalf("retry notify after zero-byte failure = %v", err)
	}
	if attempts != 2 {
		t.Fatalf("attempts = %d, want 2", attempts)
	}
}

func TestLateCancelDelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, answered := range []bool{false, true} {
			w := newStuckWriter()
			p, in, stop := historyPeer(t, w, func(p *Peer) { p.Cancels = map[string]bool{"save": true} })
			ctx, cancel := context.WithCancel(t.Context())
			call := async(func() error { return p.Call(ctx, "save", nil, nil) })
			<-w.started
			cancel()
			requireErrorIs(t, <-call, context.Canceled)
			p.SuspendCalls()
			if answered {
				historyReply(t, in, "h1", true)
				requireOK(t, p.WaitPending(t.Context()))
			}
			close(w.release)
			requireOK(t, p.WaitPending(t.Context()))
			synctest.Wait()
			lines := strings.Fields(w.String())
			require(t, len(lines) > 0 && strings.Contains(lines[0], `"method":"save"`), "missing request: %s", lines)
			if answered {
				requireEqual(t, len(lines), 1)
			} else {
				requireEqual(t, len(lines), 2)
				requireEqual(t, lines[1], `{"event":"rpc.cancel","params":{"id":"h1"}}`)
			}
			stop()
		}
	})
}

func TestCancelRetriesWhileRemoteCallIsPending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var requests *io.PipeWriter
		var attempts []time.Time
		p, replies, stop := historyPeer(t, scriptWriter{func(b []byte) (int, error) {
			if bytes.Contains(b, []byte(cancelEvent)) {
				attempts = append(attempts, time.Now())
				switch len(attempts) {
				case 1, 3, 5, 7:
					return 0, NotSent(io.ErrNoProgress)
				case 2, 4, 6:
					return 0, io.ErrNoProgress
				}
			}
			return requests.Write(b)
		}}, func(p *Peer) { p.Cancels = map[string]bool{"held": true} })
		defer stop()
		handling := make(chan context.Context, 1)
		_, requests, stopRemote := historyPeer(t, replies, func(p *Peer) {
			p.OnRequest = func(ctx context.Context, method string, _ json.RawMessage) (any, error) {
				if method == "held" {
					handling <- ctx
					<-ctx.Done()
				}
				return true, nil
			}
		})
		defer stopRemote()
		ctx, cancel := context.WithCancel(t.Context())
		call := async(func() error { return p.Call(ctx, "held", nil, nil) })
		remote := <-handling
		cancel()
		requireErrorIs(t, <-call, context.Canceled)
		require(t, p.Pending() == 1 && remote.Err() == nil, "cancel was retired on refusal")
		<-remote.Done()
		requireOK(t, p.WaitPending(t.Context()))
		requireOK(t, p.Call(t.Context(), "next", nil, nil))
		requireEqual(t, len(attempts), 8)
		for i := 1; i < len(attempts); i++ {
			gap := attempts[i].Sub(attempts[i-1])
			require(t, gap > 0 && gap <= 250*time.Millisecond, "cancel retry gap %s", gap)
		}
	})
}

func TestTerminalCloseKeepsDetachedWritePending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, optedIn := range []bool{false, true} {
			w := newStuckWriter()
			p := New("h", w)
			p.Cancels = map[string]bool{"save": optedIn}
			ctx, cancel := context.WithCancel(t.Context())
			call := async(func() error { return p.Call(ctx, "save", nil, nil) })
			<-w.started
			cancel()
			requireErrorIs(t, <-call, context.Canceled)
			p.Close(io.EOF)
			synctest.Wait()
			requireEqual(t, p.Pending(), 1)
			requireErrorIs(t, p.WaitPending(t.Context()), ErrClosed)
			close(w.release)
			synctest.Wait()
			requireOK(t, p.WaitPending(t.Context()))
		}
	})
}

func TestCancelRetryStopsOnReplyOrClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, reply := range []bool{false, true} {
			attempts := 0
			p, in, stop := historyPeer(t, scriptWriter{func(b []byte) (int, error) {
				if bytes.Contains(b, []byte(cancelEvent)) {
					attempts++
					return 0, io.ErrNoProgress
				}
				return len(b), nil
			}}, func(p *Peer) { p.Cancels = map[string]bool{"save": true} })
			ctx, cancel := context.WithCancel(t.Context())
			call := async(func() error { return p.Call(ctx, "save", nil, nil) })
			synctest.Wait()
			cancel()
			synctest.Wait()
			if reply {
				historyReply(t, in, "h1", true)
			} else {
				p.Close(io.EOF)
			}
			requireErrorIs(t, <-call, context.Canceled)
			<-time.After(time.Second)
			synctest.Wait()
			requireEqual(t, attempts, 1)
			requireEqual(t, p.Pending(), 0)
			stop()
		}
	})
}

func TestDetachedRefusalEndsCancelGrace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		writes := 0
		p := New("h", scriptWriter{func([]byte) (int, error) { writes++; <-release; return 0, NotSent(io.ErrNoProgress) }})
		defer p.Close(nil)
		p.Cancels = map[string]bool{"save": true}
		ctx, cancel := context.WithCancel(t.Context())
		call := async(func() error { return p.CallWithCancelGrace(ctx, "save", nil, nil, time.Second) })
		synctest.Wait()
		cancel()
		synctest.Wait()
		at := time.Now()
		close(release)
		err := <-call
		requireErrorIs(t, err, ErrNotSent)
		requireErrorIs(t, err, io.ErrNoProgress)
		requireEqual(t, time.Since(at), time.Duration(0))
		requireEqual(t, writes, 1)
	})
}

func TestCancelGraceStartsBeforeLineWrittenReturns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, framed := range []bool{false, true} {
			for _, reply := range []bool{false, true} {
				w := newGate()
				entered, release := make(chan struct{}), make(chan struct{})
				p, in, stop := historyPeer(t, w, func(p *Peer) {
					p.Cancels = map[string]bool{"save": true}
					p.LineWritten = func(b []byte) {
						if bytes.Contains(b, []byte(cancelEvent)) {
							close(entered)
							<-release
						}
					}
					if framed {
						lw := p.frameWriter()
						p.out.Store(lw)
						lw.start()
					}
				})
				ctx, cancel := context.WithCancel(t.Context())
				var value int
				call := async(func() error { return p.CallWithCancelGrace(ctx, "save", nil, &value, 100*time.Millisecond) })
				w.waitWrite(t)
				w.release(1)
				synctest.Wait()
				cancel()
				w.waitWrite(t)
				<-time.After(240 * time.Millisecond)
				w.release(1)
				<-entered
				at := time.Now()
				<-time.After(20 * time.Millisecond)
				if reply {
					historyReply(t, in, "h1", 7)
					requireOK(t, <-call)
					requireEqual(t, value, 7)
				} else {
					requireErrorIs(t, <-call, context.Canceled)
					requireEqual(t, time.Since(at), 100*time.Millisecond)
				}
				close(release)
				stop()
			}
		}
	})
}

func TestMidWritePingDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, framed := range []bool{false, true} {
			for _, held := range []int{queuedBytes, queuedBytes - 1, 0} {
				w := &deadlineWriter{stuckWriter: newStuckWriter()}
				p := New("h", w)
				p.EnableLanes([]string{"ping"}, nil)
				if framed {
					lw := p.frameWriter()
					if held == 0 {
						lw.seq, lw.lastUncredited = 1, 1
					}
					p.out.Store(lw)
					lw.start()
				}
				g := &p.outgoing[LaneControl]
				if held > 0 {
					requireOK(t, g.reserve(t.Context(), p, &writeObservation{}))
					requireOK(t, g.charge(t.Context(), p, &writeObservation{}, held))
				}
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				call := async(func() error { return p.Call(ctx, "ping", nil, nil) })
				if held > 0 {
					synctest.Wait()
					requireEqual(t, p.WriteWaiters(), int64(1))
					g.release(int64(held))
				}
				<-w.started
				if held == 0 && framed {
					requireOK(t, p.lw.acked(1, 0))
				}
				err := <-call
				requireErrorIs(t, err, context.DeadlineExceeded)
				require(t, !errors.Is(err, ErrClosed) && !errors.Is(err, ErrNotWritten), "open writer timeout: %v", err)
				_, delayed := WriteDelayRemaining(err)
				requireEqual(t, delayed, held > 0 || framed)
				requireEqual(t, errors.Is(err, ErrWriteDelayed), delayed)
				requireEqual(t, p.WriteWaiters(), int64(0))
				requireEqual(t, w.deadlines, 0)
				close(w.release)
				requireOK(t, p.WaitPending(t.Context()))
				requireOK(t, p.Notify("next", nil))
				cancel()
				p.Close(nil)
			}
		}
	})
}

func TestLegacyReusedRequestIDs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, id := range []string{"same", ""} {
			started := make(chan context.Context, 2)
			visible, release := make(chan struct{}), make(chan struct{})
			var wire bytes.Buffer
			w := scriptWriter{func(b []byte) (int, error) {
				n, err := wire.Write(b)
				if wire.Len() == n {
					close(visible)
					<-release
				}
				return n, err
			}}
			_, in, stop := historyPeer(t, w, func(p *Peer) {
				p.OnRequest = func(ctx context.Context, method string, _ json.RawMessage) (any, error) {
					started <- ctx
					if method == "second" {
						<-ctx.Done()
					}
					return method, nil
				}
			})
			write := func(m message) {
				b, err := encodeLine(m)
				requireOK(t, err)
				requireOK(t, writeWhole(in, b))
			}
			write(message{ID: MessageID(id), Method: "first"})
			old := <-started
			<-visible // the sender may already reuse its ID, even while Write is returning
			write(message{ID: MessageID(id), Method: "second"})
			current := <-started
			close(release)
			synctest.Wait()
			require(t, old.Err() == context.Canceled && current.Err() == nil, "old request retired its successor")
			body, err := Marshal(cancellation{MessageID(id)})
			requireOK(t, err)
			write(message{Event: cancelEvent, Params: body})
			synctest.Wait()
			require(t, current.Err() == context.Canceled && strings.Count(wire.String(), `"result"`) == 2, "missing dispatch or cancellation: %s", &wire)
			stop()
		}
	})
}

func TestNegotiationUsesControlCapacity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var wire bytes.Buffer
		release := make(chan struct{})
		p, in, stop := historyPeer(t, &wire, func(p *Peer) {
			p.EnableLanes(nil, nil)
			p.EnableResume(time.Minute)
			p.Limits.ConcurrentRequests, p.WriteLimit = 1, 64
			p.OnRequest = func(context.Context, string, json.RawMessage) (any, error) { <-release; return nil, nil }
		})
		_, err := io.WriteString(in, "{\"id\":\"x\",\"method\":\"slow\"}\n")
		requireOK(t, err)
		req := message{ID: "offer", Method: lanesMethod, Params: Marshaled(`{"versions":[1],"resume":1}`)}
		line, err := encodeLine(req)
		requireOK(t, err)
		requireOK(t, writeWhole(in, line))
		synctest.Wait()
		var m message
		requireOK(t, json.Unmarshal(wire.Bytes(), &m))
		grant, ok := lanesGrant(m)
		require(t, ok && m.ID == req.ID && grant.Resume == nil && p.Framed() && !p.resume.on, "version-only grant: %s", &wire)
		close(release)
		synctest.Wait()
		stop()

		p = New("h", io.Discard)
		p.EnableLanes(nil, nil)
		p.Limits.FrameBytes = 1
		var rejected rejectionLog
		p.OnWriteRejected = rejected.record
		p.answerLanes(req)
		requireErrorIs(t, p.Err(), errFrameBudget)
		rs := rejected.snapshot()
		require(t, len(rs) == 1 && rs[0].kind == "reply" && rs[0].op == lanesMethod && !p.lanesAsked, "negotiation rejection: %v", rs)
	})
}

func TestOfferRetryAfterZeroBytes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, detach := range []bool{false, true} {
			temporary := errors.New("temporary")
			release := make(chan struct{})
			attempts := 0
			p := New("h", scriptWriter{func([]byte) (int, error) { attempts++; <-release; return 0, temporary }})
			p.EnableLanes(nil, nil)
			ctx, cancel := context.WithCancel(t.Context())
			offer := async(func() error { return p.UpgradeLanes(ctx) })
			synctest.Wait()
			if detach {
				cancel()
				requireErrorIs(t, <-offer, context.Canceled)
				require(t, p.lanesCall != "", "unresolved offer retired")
			}
			close(release)
			if !detach {
				requireErrorIs(t, <-offer, temporary)
			}
			requireOK(t, p.WaitPending(t.Context()))
			requireErrorIs(t, p.UpgradeLanes(t.Context()), temporary)
			requireEqual(t, attempts, 2)
			cancel()
			p.Close(nil)
		}
	})
}

func TestWriteRefusalFollowsByteCount(t *testing.T) {
	cause := errors.New("refused")
	for _, tc := range []struct {
		progress string
		mark     error
	}{
		{"zero", ErrNotSent}, {"partial", ErrNotSent}, {"complete", ErrNotSent},
		{"partial", ErrNotWritten}, {"complete", ErrNotWritten},
	} {
		p := New("h", scriptWriter{func(b []byte) (int, error) {
			n := 0
			switch tc.progress {
			case "partial":
				n = 1
			case "complete":
				n = len(b)
			}
			return n, fmt.Errorf("transport: %w", markError(cause, tc.mark))
		}})
		err := p.Call(t.Context(), "save", nil, nil)
		requireErrorIs(t, err, cause)
		requireEqual(t, errors.Is(err, ErrNotSent), tc.progress == "zero")
		requireEqual(t, errors.Is(err, ErrDropped), tc.progress != "zero")
		requireEqual(t, errors.Is(err, ErrNotWritten), false)
		requireEqual(t, p.isClosed(), tc.progress == "partial")
		p.Close(nil)
	}
	for _, full := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		writes := 0
		p := New("h", scriptWriter{func(b []byte) (int, error) {
			writes++
			if writes > 1 {
				return len(b), nil
			}
			cancel()
			if full {
				return len(b), ctx.Err()
			}
			return 0, ctx.Err()
		}})
		p.Cancels = map[string]bool{"save": true}
		err := p.Call(ctx, "save", nil, nil)
		require(t, errors.Is(err, context.Canceled) && !errors.Is(err, ErrClosed) && !errors.Is(err, ErrNotSent), "active cancellation: %v", err)
		requireOK(t, p.WaitPending(t.Context()))
		requireEqual(t, writes == 2, full)
		p.Close(nil)
	}
}

func TestCallbackPanicReleasesWriter(t *testing.T) {
	p := New("h", io.Discard)
	panicValue := errors.New("callback")
	expectPanic := func(f func()) {
		t.Helper()
		defer func() { requireEqual(t, recover(), any(panicValue)) }()
		f()
	}
	expectPanic(func() {
		_ = p.Call(t.Context(), "save", Appended{Size: 1, Append: func([]byte) []byte { panic(panicValue) }}, nil)
	})
	p.WriteLimit = 1
	p.OnWriteRejected = func(string, string, int, int) { panic(panicValue) }
	expectPanic(func() { _ = p.Notify("reject", nil) })
	p.WriteLimit = 0
	p.LineWritten = func([]byte) { panic(panicValue) }
	expectPanic(func() { _ = p.Notify("notify", nil) })
	expectPanic(func() { _ = p.Call(t.Context(), "call", nil, nil) })
	p.LineWritten = nil
	requireOK(t, p.Notify("after", nil))
	for i := range p.outgoing {
		g := &p.outgoing[i]
		require(t, g.count == 0 && g.encoding == 0 && g.bytes == 0, "group %d retained a reservation", i)
	}
	requireEqual(t, p.Pending(), 0)
}

func TestResumeRequiresDelimitedFirstLine(t *testing.T) {
	m := message{ID: "r", Method: resumeMethod, Params: Marshaled(`{"token":"current","read":0}`)}
	line, err := encodeLine(m)
	requireOK(t, err)
	wire := append(bytes.Clone(line[:len(line)-1]), bytes.Repeat([]byte(" "), resumeLineMax-len(line)+1)...)
	wire = append(wire, '\n')
	wire = append(wire, oneFrame(LaneEvents, 0, true, 1, []byte("next"))...)
	first, rest, err := ReadFirstLine(bytes.NewReader(wire), resumeLineMax)
	requireErrorIs(t, err, ErrResumeRefused)
	require(t, !errors.Is(err, bufio.ErrTooLong), "attach would admit a replacement")
	_, ok := ParseResume(first)
	require(t, !ok, "accepted an unterminated prefix")
	tail, err := io.ReadAll(rest)
	requireOK(t, err)
	require(t, bytes.Equal(append(first, tail...), wire), "lost oversized first-line bytes")
	first, rest, err = ReadFirstLine(bytes.NewReader(wire), resumeLineMax+1)
	requireOK(t, err)
	req, ok := ParseResume(first)
	require(t, ok && req.ID == "r", "valid resume not recognized")
	fr := newFrameReader(rest, 256)
	require(t, fr.Scan() && string(fr.Bytes()) == "next", "resume did not start on a frame boundary")
}

func TestOversizedFirstLineMethodPrefix(t *testing.T) {
	for _, tc := range []struct {
		prefix, rest string
		want         error
	}{
		{`"meTh`, `od":"rpc.resume"}`, ErrResumeRefused},
		{`"m\u0065thod"`, `:"rpc.resume"}`, ErrResumeRefused},
		{`"method": `, `"rpc.resume"}`, ErrResumeRefused},
		{`"method":"rpc.res`, `ume"}`, ErrResumeRefused},
		{`"METHOD":"rpc.\u00`, `72esume"}`, ErrResumeRefused},
		{`"method":"rpc.resume`, `"}`, ErrResumeRefused},
		{`"method":"rpc.other`, `"}`, bufio.ErrTooLong},
		{`"method":"rpc.\u0078`, `"}`, bufio.ErrTooLong},
		{`"method":"rpc.\u9`, `000"}`, bufio.ErrTooLong},
		{`"method":"ordinary","params":{"method":"rpc.res`, `ume"}}`, bufio.ErrTooLong},
	} {
		prefix := `{"id":"r",` + tc.prefix
		wire := strings.Repeat(" ", resumeLineMax-len(prefix)) + prefix + tc.rest + "\nnext"
		line, rest, err := ReadFirstLine(strings.NewReader(wire), resumeLineMax)
		requireErrorIs(t, err, tc.want)
		tail, err := io.ReadAll(rest)
		requireOK(t, err)
		require(t, string(line)+string(tail) == wire, "lost bytes after %q", tc.prefix)
		if tc.want == ErrResumeRefused {
			_, _, err = ReadFirstLine(strings.NewReader(wire[:resumeLineMax]), resumeLineMax)
			requireErrorIs(t, err, ErrResumeRefused)
		}
	}
}

func TestFirstLineReleasesLookahead(t *testing.T) {
	reads := 0
	r := readerFunc(func(b []byte) (int, error) {
		reads++
		if reads == 1 {
			return copy(b, "first\na"), nil
		}
		requireEqual(t, len(b), 1)
		return copy(b, "b"), nil
	})
	_, rest, err := ReadFirstLine(r, 32)
	requireOK(t, err)
	var b [1]byte
	for _, want := range []byte("ab") {
		_, err := io.ReadFull(rest, b[:])
		requireOK(t, err)
		requireEqual(t, b[0], want)
	}
	// A transport may return its terminal error alongside a delimiter or an oversized suffix.
	for _, limit := range []int{1, 8} {
		for _, terminal := range []error{io.EOF, io.ErrClosedPipe} {
			reads = 0
			r := readerFunc(func(b []byte) (int, error) {
				reads++
				if reads > 1 {
					return 0, errors.New("read past terminal error")
				}
				return copy(b, "abc\nrest"), terminal
			})
			line, rest, err := ReadFirstLine(r, limit)
			requireEqual(t, errors.Is(err, bufio.ErrTooLong), limit == 1)
			tail, err := io.ReadAll(rest)
			requireEqual(t, string(line)+string(tail), "abc\nrest")
			if terminal == io.EOF {
				requireOK(t, err)
			} else {
				requireErrorIs(t, err, terminal)
			}
			requireEqual(t, reads, 1)
		}
	}
}

func TestServeTerminalCauseAndSuspension(t *testing.T) {
	cause := errors.New("connection refused")
	for _, preclosed := range []bool{false, true} {
		p := New("h", io.Discard)
		p.OnEvent = func(string, json.RawMessage) { p.Close(cause) }
		p.SuspendCalls()
		if preclosed {
			p.Close(cause)
		}
		err := p.Serve(t.Context(), strings.NewReader("{\"event\":\"one\"}\n{\"event\":\"two\"}\n"))
		requireErrorIs(t, err, cause)
		requireErrorIs(t, p.Call(t.Context(), "next", nil, nil), ErrSuspended)
	}
}

func TestPublicCancelWaitsForPhysicalWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, framed := range []bool{false, true} {
			w := newStuckWriter()
			p := New("h", w)
			if framed {
				p.EnableLanes(nil, nil)
				lw := p.frameWriter()
				p.out.Store(lw)
				lw.start()
			}
			for _, notify := range []func(context.Context, string, any) error{p.NotifyContext, p.NotifyBulk} {
				for _, params := range []any{cancellation{"r"}, json.RawMessage(`{"id":"r"}`), Marshaled(`{"id":"r"}`)} {
					w.release = make(chan struct{})
					ctx, cancel := context.WithCancel(t.Context())
					done := async(func() error { return notify(ctx, cancelEvent, params) })
					<-w.started
					cancel()
					synctest.Wait()
					require(t, !ready(done), "public notification detached from Write")
					close(w.release)
					requireOK(t, <-done)
				}
			}
			p.Close(nil)
		}
	})
}

func TestCancelReplyRequiresGrace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, grace := range []time.Duration{0, time.Second} {
			w := newGate()
			p, in, stop := historyPeer(t, w, func(p *Peer) { p.Cancels = map[string]bool{"save": true} })
			ctx, cancel := context.WithCancel(t.Context())
			var out int
			call := async(func() error { return p.CallWithCancelGrace(ctx, "save", nil, &out, grace) })
			w.waitWrite(t)
			w.release(1)
			synctest.Wait()
			cancel()
			w.waitWrite(t)
			historyReply(t, in, "h1", 7)
			w.release(1)
			if grace == 0 {
				requireErrorIs(t, <-call, context.Canceled)
			} else {
				requireOK(t, <-call)
				requireEqual(t, out, 7)
			}
			stop()
		}
	})
}

func TestDetachedWriterPanicReachesOwner(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		entered, release := make(chan struct{}), make(chan struct{})
		p := New("h", scriptWriter{func([]byte) (int, error) { close(entered); <-release; panic("writer") }})
		ctx, cancel := context.WithCancel(t.Context())
		call := async(func() error { return p.Call(ctx, "save", nil, nil) })
		<-entered
		cancel()
		requireErrorIs(t, <-call, context.Canceled)
		close(release)
		<-p.Done()
		var failure writePanic
		require(t, errors.As(p.Err(), &failure) && failure.value == "writer", "detached failure: %v", p.Err())
	})
}

func TestReplyDuringDetachedHookPreservesPanic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		entered, release := make(chan struct{}), make(chan struct{})
		p, in, stop := historyPeer(t, io.Discard, func(p *Peer) {
			p.Cancels = map[string]bool{"save": true}
			p.LineWritten = func([]byte) { close(entered); <-release; panic("hook") }
		})
		defer stop()
		ctx, cancel := context.WithCancel(t.Context())
		var value int
		call := async(func() error { return p.CallWithCancelGrace(ctx, "save", nil, &value, time.Second) })
		<-entered
		cancel()
		synctest.Wait()
		historyReply(t, in, "h1", 7)
		requireOK(t, <-call)
		requireEqual(t, value, 7)
		close(release)
		synctest.Wait()
		var failure writePanic
		require(t, errors.As(p.Err(), &failure) && failure.value == "hook", "lost detached hook panic: %v", p.Err())
	})
}
