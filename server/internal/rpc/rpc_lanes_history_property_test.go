package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func historyLine(t *testing.T, lw *laneWriter, r route, b []byte) *outLine {
	t.Helper()
	l := &outLine{b: b, lane: r.lane, credit: r.credit, queued: time.Now(), done: make(chan error, 1)}
	if _, err := lw.enqueue(l); err != nil {
		t.Fatal(err)
	}
	return l
}

func TestLaneHistory(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	large := bytes.Repeat([]byte("a"), 12*framePayloadMax)
	history(t, "RPC-ADAPTIVE-CREDIT", 0x9fd58de7076df625, func(t *testing.T, r *rand.Rand, i int) { // #13814, #10705
		lw := newLaneWriter(io.Discard, nil, nil, nil)
		w := &lw.win
		w.cwnd = 256 << 10
		w.noteRate(1, now, 0, false)
		w.done = 30000 + int64(r.IntN(2000))
		w.noteRate(101, now, 0, false)
		fast := w.rate
		w.done += 4000
		w.noteRate(201, now, 5*queueTarget, true)
		w.done += 4000
		w.noteRate(301, now, 5*queueTarget, true)
		if w.rate >= fast || w.frameSize() != bulkFrameMin {
			t.Fatal("rate drop", fast, w.rate, w.frameSize())
		}
		// A pair of frames can fit the physical buffer but not one slow write.
		for range 2 {
			historyLine(t, lw, route{LaneBulk, true}, large[:bulkFrameMin-1-r.IntN(300)])
		}
		for n := 0; n < 2; n++ {
			batch, done := lw.fillLocked(nil, nil, now)
			if len(batch) > frameHeader+w.frameSize() || len(done) != 1 {
				t.Fatalf("write %d bytes, %d completions", len(batch), len(done))
			}
		}
	})
	history(t, "RPC-CREDIT-DIRECTION", 0x7c8c4cf33f20926e, func(t *testing.T, r *rand.Rand, i int) { // #10705
		w := newCreditWindow()
		w.cwnd = 128 << 10
		delay := time.Duration(120+r.IntN(50)) * time.Millisecond
		for n := range 12 {
			at := now.Add(time.Duration(n) * time.Second)
			full := n%2 == 0
			size, d := 1, time.Millisecond
			if full {
				size, d = framePayloadMax, delay
			}
			seq := uint64(2*n + 1)
			w.wrote(seq, size, at, full)
			w.wrote(seq+1, size, at, full)
			w.acked(seq+1, clockMS(at.Add(d)), at.Add(d+time.Duration(r.IntN(400))*time.Millisecond))
			done := w.done
			w.acked(seq+1, clockMS(at), at)
			if w.queued != 0 || w.inFlight != 0 || w.done != done {
				t.Fatalf("reverse jitter or duplicate altered queue: %v %d", w.queued, w.inFlight)
			}
		}
	})
	history(t, "RPC-BULK-CREDIT", 0xcad07a3c3bac3d56, func(t *testing.T, r *rand.Rand, i int) { // #13731
		lw := newLaneWriter(io.Discard, nil, nil, nil)
		lw.win.cwnd = windowMin + r.IntN(2048)
		bulk := historyLine(t, lw, route{LaneBulk, true}, large)
		for lw.win.canSend(lw.win.frameSize()) {
			lw.fillLocked(nil, nil, now)
		}
		ctrl := historyLine(t, lw, controlRoute, []byte("ping"))
		page := historyLine(t, lw, route{LaneInteractive, true}, []byte("page"))
		batch, done := lw.fillLocked(nil, nil, now)
		hs, _ := heads(t, batch)
		if len(hs) == 0 || hs[0].lane != LaneControl || !slices.Contains(done, ctrl) || bulk.off == len(bulk.b) || lw.win.inFlight > lw.win.cwnd {
			t.Fatal("bulk passed ping or exceeded credit")
		}
		if !slices.Contains(done, page) {
			if err := lw.acked(lw.seq, clockMS(now)); err != nil {
				t.Fatal(err)
			}
			_, done = lw.fillLocked(nil, nil, now)
			if !slices.Contains(done, page) {
				t.Fatal("page behind catch-up")
			}
		}
	})
	history(t, "RPC-LANES-FAIR", 0x15d040df9f2451ed, func(t *testing.T, r *rand.Rand, i int) { // #11248
		lw := newLaneWriter(io.Discard, nil, nil, nil)
		higher := []Lane{LaneEvents, LaneInteractive}[i%2]
		historyLine(t, lw, route{higher, false}, large)
		historyLine(t, lw, route{LaneBulk, true}, []byte("bulk"))
		count := 0
		for range 16 {
			ping := historyLine(t, lw, controlRoute, []byte("ping"))
			batch, done := lw.fillLocked(nil, nil, now)
			h, _ := heads(t, batch)
			if h[0].lane != LaneControl || !slices.Contains(done, ping) {
				t.Fatal("control lost priority")
			}
			for _, f := range h {
				if f.lane == LaneBulk {
					if count > highFramesBeforeBulk {
						t.Fatal(count)
					}
					return
				}
				if f.lane == higher {
					count++
				}
			}
			// A full-size higher frame needs its own write.
			batch, _ = lw.fillLocked(nil, nil, now)
			h, _ = heads(t, batch)
			for _, f := range h {
				if f.lane == LaneBulk {
					if count > highFramesBeforeBulk {
						t.Fatal(count)
					}
					return
				}
				if f.lane == higher {
					count++
				}
			}
			if r.IntN(3) == 0 {
				historyLine(t, lw, route{higher, false}, []byte("short"))
			}
		}
		t.Fatal("eligible bulk never served")
	})
	history(t, "RPC-LONG-LINE-SERVICE", 0x70b20a2fa4f0f3dc, func(t *testing.T, r *rand.Rand, i int) { // #10705
		lw := newLaneWriter(io.Discard, nil, nil, nil)
		n := 2*framePayloadMax + 1 + r.IntN(framePayloadMax)
		a := historyLine(t, lw, route{LaneEvents, false}, large[:n])
		b := historyLine(t, lw, route{LaneEvents, false}, large[:n])
		lw.fillLocked(nil, nil, now)
		short := historyLine(t, lw, route{LaneEvents, false}, large[:1+r.IntN(100)])
		var order []*outLine
		for len(order) < 3 {
			batch, done := lw.fillLocked(nil, nil, now)
			if len(batch) == 0 {
				t.Fatal("stalled")
			}
			order = append(order, done...)
		}
		if !slices.Equal(order, []*outLine{short, a, b}) {
			t.Fatal("long lines did not finish oldest first")
		}
	})
	history(t, "RPC-READLOOP-CREDIT", 0x1b43edaf93241971, func(t *testing.T, r *rand.Rand, i int) { // #10705
		lw := newLaneWriter(io.Discard, nil, nil, nil)
		lw.win.inFlight = lw.win.cwnd
		a := historyLine(t, lw, route{LaneInteractive, true}, large)
		b := historyLine(t, lw, route{LaneInteractive, false}, large[:framePayloadMax+1+r.IntN(1000)])
		for n := 0; n < 3; n++ {
			_, done := lw.fillLocked(nil, nil, now)
			if slices.Contains(done, b) {
				if a.started {
					t.Fatal("credit bypass")
				}
				return
			}
		}
		t.Fatal("response waited for its own ACK")
	})
	history(t, "RPC-LANES-ORDER", 0xff055735aa956a77, func(t *testing.T, r *rand.Rand, i int) { // #10705
		lw := newLaneWriter(io.Discard, nil, nil, nil)
		tab := newLaneTable(nil, []string{"stream.data", "stream.close"})
		var chunks [][]byte
		for n := 0; n < 2+r.IntN(12); n++ {
			b := fmt.Appendf(nil, "chunk-%d", n)
			chunks = append(chunks, b)
			historyLine(t, lw, tab.eventRoute("stream.data"), b)
		}
		chunks = append(chunks, []byte("close"))
		historyLine(t, lw, tab.eventRoute("stream.close"), []byte("close"))
		batch, _ := lw.fillLocked(nil, nil, now)
		_, payloads := heads(t, batch)
		if !slices.EqualFunc(payloads, chunks, bytes.Equal) {
			t.Fatal("terminal overtook data", payloads)
		}
	})
	history(t, "RPC-LANES-LINE", 0x4614311c6a99fd5f, func(t *testing.T, r *rand.Rand, i int) { // #10705
		a := []byte(`{"event":"a","params":"` + strings.Repeat("x", 32+r.IntN(128)) + `"}`)
		b := []byte(`{"id":"b","result":true}`)
		cut := 1 + r.IntN(len(a)-1)
		slot := uint16(r.Uint32())
		k := 1 + r.IntN(len(b)-1)
		wire := oneFrame(LaneEvents, slot, false, 1, a[:cut])
		wire = append(wire, oneFrame(LaneInteractive, slot, false, 2, b[:k])...)
		wire = append(wire, oneFrame(LaneEvents, slot, true, 3, a[cut:])...)
		wire = append(wire, oneFrame(LaneInteractive, slot, true, 4, b[k:])...)
		fr := newFrameReader(readsOf{bytes.NewReader(wire), 1 + r.IntN(len(wire))}, 1024)
		var seen []uint64
		fr.ackAll = func(seq uint64, _ uint32) { seen = append(seen, seq) }
		for _, line := range [][]byte{a, b} {
			if !fr.Scan() || !fr.Owned() || !bytes.Equal(fr.Bytes(), line) {
				t.Fatal("changed line")
			}
		}
		if fr.Scan() || fr.Err() != nil || !slices.Equal(seen, []uint64{1, 2, 3, 4}) {
			t.Fatal(seen, fr.Err())
		}
	})
	history(t, "RPC-PING-PREDECESSOR", 0x451b19487a597343, func(t *testing.T, r *rand.Rand, i int) { // #11248
		lw := newLaneWriter(io.Discard, nil, nil, nil)
		first := uint64(3 + r.IntN(12))
		lw.seq = first
		lw.lastUncredited = first
		lw.dropKeptLocked(first-2, now)
		obs, err := lw.enqueue(&outLine{b: []byte("ping"), lane: LaneControl})
		if err != nil {
			t.Fatal(err)
		}
		obs.remaining = time.Second
		ack := first - 2 + uint64(i%5)
		lw.dropKeptLocked(ack, now.Add(100*time.Millisecond))
		obs.observePingDrain(now.Add(time.Second))
		want := ack > first-2 && ack <= first
		if obs.delayed != want || want && obs.remaining != 900*time.Millisecond {
			t.Fatal(ack, first, obs)
		}
	})
	history(t, "RPC-PING-READ-AHEAD", 0xbb3d9110e67807a1, func(t *testing.T, r *rand.Rand, i int) { // #8900, #8846, #7861, #10446
		lines := []string{`{"event":"e","params":1}`, `{"id":"q","method":"m","params":{}}`, `{"id":"1","error":{"message":"context deadline exceeded"}}`, `{"id":"1","result":null}`, `{bad`, `{"event":"","id":"x","result":1}`}
		var b strings.Builder
		b.WriteString(lines[0] + "\n")
		for range 1 + r.IntN(16) {
			b.WriteString(lines[r.IntN(len(lines))])
			b.WriteByte('\n')
		}
		b.WriteString([]string{`{"id":"p","result":`, `{"event":"e","params":{"result":`, ""}[i%3])
		lr := newLineReader(readsOf{strings.NewReader(b.String()), 1 + r.IntN(128)}, 2048)
		for lr.Scan() {
			if got, want := lr.aheadActivity(), historyActivity(lr.buffered()); got != want {
				t.Fatalf("suffix %q: got %v want %v", lr.buffered(), got, want)
			}
		}
	})
	history(t, "RPC-READAHEAD-COST", 0x06adec7299cc73bb, func(t *testing.T, r *rand.Rand, i int) { // #10705
		line := []byte(`{"event":"e","params":0}`)
		var wire []byte
		count := 8 + r.IntN(24)
		for n := range count {
			wire = append(wire, oneFrame(LaneEvents, uint16(n), true, uint64(n+1), line)...)
		}
		fr := newFrameReader(bytes.NewReader(wire), 2048)
		for n := range count {
			if !fr.Scan() || fr.aheadActivity() || fr.reads != 1 || len(fr.aheadScratch) != 0 {
				t.Fatal(n, fr.reads, len(fr.aheadScratch))
			}
		}
	})
}

func historyActivity(b []byte) bool {
	for {
		line, rest, ok := bytes.Cut(b, []byte("\n"))
		var m message
		if !ok {
			if json.Unmarshal(bytes.TrimSpace(line), &m) == nil {
				return replyMessage(m) && !deadlineMessage(m)
			}
			head, _, _ := bytes.Cut(line, []byte(`"params"`))
			return bytes.Contains(head, []byte(`"id"`)) && bytes.Contains(head, []byte(`"result"`)) && !bytes.Contains(head, []byte(`"method"`)) && !bytes.Contains(head, []byte(`"event"`))
		}
		if json.Unmarshal(line, &m) != nil || replyMessage(m) && !deadlineMessage(m) {
			return true
		}
		b = rest
	}
}

func TestLaneHistoryTransitions(t *testing.T) {
	historyClock(t, "RPC-LANES-UPGRADE", 0x9997f3768fa6b82b, func(t *testing.T, r *rand.Rand, i int) { // #10705
		p := New("h", io.Discard)
		p.EnableLanes(nil, nil)
		ctx, cancel := context.WithCancel(context.Background())
		up := make(chan error, 1)
		go func() { up <- p.UpgradeLanes(ctx) }()
		synctest.Wait()
		cancel()
		if !errors.Is(<-up, context.Canceled) {
			t.Fatal("late waiter")
		}
		want := fmt.Sprint(r.Uint32())
		var got string
		p.OnEvent = func(name string, _ json.RawMessage) { got = name }
		line := []byte("{\"id\":\"h1\",\"result\":{\"version\":1}}\n")
		wire := append(line, oneFrame(LaneEvents, 0, true, 1, []byte(`{"event":"`+want+`","params":0}`))...)
		if err := p.Serve(context.Background(), readsOf{bytes.NewReader(wire), 1 + r.IntN(len(wire))}); err != io.EOF || got != want {
			t.Fatal(got, want, err)
		}
		synctest.Wait()
	})
	historyClock(t, "RPC-PING-UNSENT", 0xa03b98641deacdb8, func(t *testing.T, r *rand.Rand, i int) { // #7520, #7861
		p := New("h", io.Discard)
		defer p.Close(nil)
		p.wsem <- struct{}{}
		for _, blocked := range []bool{true, false} {
			if !blocked {
				<-p.wsem
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Duration(1+r.IntN(10))*time.Millisecond)
			err := p.Call(ctx, "ping", nil, nil)
			cancel()
			if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrNotWritten) != blocked || errors.Is(err, ErrNotSent) != blocked {
				t.Fatal(blocked, err)
			}
		}
	})
	historyClock(t, "RPC-QUEUE-PROGRESS", 0x31a1a8c55c49a0ed, func(t *testing.T, r *rand.Rand, i int) { // #10705, #10829
		var wire bytes.Buffer
		p := New("h", &wire)
		p.EnableLanes(nil, nil)
		lw := p.frameWriter()
		lw.keep, lw.lost = true, true
		p.out.Store(lw)
		lw.start()
		defer p.Close(nil)
		done := make(chan error, 1)
		go func() { done <- p.Notify("hook", i) }()
		synctest.Wait()
		if !p.LastWrite().IsZero() || p.LaneStats().Lanes[LaneEvents].QueuedFrames != 1 {
			t.Fatal("lost transport consumed a hook")
		}
		lw.resume(&wire, 1, 0)
		if err := <-done; err != nil || p.LastWrite().IsZero() {
			t.Fatal("resume made no progress", err)
		}
		if err := p.Notify("card", r.Uint32()); err != nil {
			t.Fatal(err)
		}
		_, ps := heads(t, wire.Bytes())
		if len(ps) != 2 || !bytes.Contains(ps[0], []byte(`"hook"`)) || !bytes.Contains(ps[1], []byte(`"card"`)) {
			t.Fatal("card overtook hook")
		}
	})
}

func TestLaneFormalBounds(t *testing.T) {
	now := time.Unix(-600, 0)
	w := newCreditWindow()
	w.cwnd = 1 << 20
	w.limited = true
	w.base[1].add(0, now)
	const freed = 65569
	w.wrote(1, freed, now, true)
	w.acked(1, clockMS(now)+75, now.Add(time.Second))
	if want := (1 << 20) + int(int64(freed)*framePayloadMax/(1<<20)); w.cwnd != want {
		t.Fatalf("Z09: window %d want %d", w.cwnd, want)
	}
	fr := newFrameReader(nil, math.MaxInt)
	if _, _, err := fr.frame(frameHead{kind: frameData, seq: 1, size: 1}, []byte("x")); err != nil {
		t.Fatal("doubled limit overflow", err)
	}
	for _, remaining := range []int{0, 1, 20, bulkFrameMin - 1} {
		filteredSize := bulkFrameMin
		lw := newLaneWriter(io.Discard, nil, nil, func([]byte) []byte { return bytes.Repeat([]byte("a"), filteredSize) })
		lw.win.inFlight = lw.win.cwnd - remaining
		l := historyLine(t, lw, route{LaneBulk, true}, []byte("x"))
		b, _ := lw.fillLocked(nil, nil, now)
		if len(b) != 0 || l.started || lw.win.inFlight != lw.win.cwnd-remaining {
			t.Fatalf("Z06: %d bytes admitted with room %d", len(b), remaining)
		}
		if remaining == 20 {
			filteredSize = remaining // a new rule fits the available credit
		} else {
			lw.win.inFlight = 0
		}
		b, _ = lw.fillLocked(nil, nil, now)
		if len(b) != frameHeader+filteredSize {
			t.Fatal("lost expanded line", len(b))
		}
	}
}

// A reader may reorder, split or coalesce physical reads. Compare each
// frontier to decoding the remaining suffix from scratch, including empty
// lines, duplicated fields, malformed input and a result cut mid-value.
func FuzzHistoryReadAhead(f *testing.F) {
	for _, wire := range []string{
		"{\"event\":\"first\"}\n{\"event\":\"e\",\"params\":1}\n{\"id\":\"q\",\"result\":",
		"{\"event\":\"e\"}\r\n{\"event\":\"e\",\"event\":\"\",\"id\":\"q\",\"result\":true}\n",
		"\n{bad}\n{\"id\":\"q\",\"error\":{\"message\":\"context deadline exceeded\"}}\n",
	} {
		f.Add([]byte(wire), uint8(64))
	}
	f.Fuzz(func(t *testing.T, wire []byte, read uint8) {
		if len(wire) > 16<<10 {
			return
		}
		lr := newLineReaderSize(readsOf{bytes.NewReader(wire), int(read) + 1}, 32, 1<<15)
		lr.piece = 256
		var decoder envelopeDecoder
		for lr.Scan() {
			if lr.aheadActivity() != historyActivity(lr.buffered()) {
				t.Fatalf("activity in %q", lr.buffered())
			}
			var got, want message
			ge := decoder.decodeEnvelope(lr.Bytes(), lr.Owned(), lr.verified(), &got)
			we := json.Unmarshal(lr.Bytes(), &want)
			if (ge == nil) != (we == nil) || we == nil && !reflect.DeepEqual(got, want) {
				t.Fatalf("cached decode of %q", lr.Bytes())
			}
		}
	})
}

func TestFilteredWritesRespectBudgets(t *testing.T) {
	for _, framed := range []bool{false, true} {
		var wire bytes.Buffer
		p := New("h", &wire)
		filtered := false
		p.LineFilter = func(b []byte) []byte {
			if !filtered {
				return bytes.ReplaceAll(b, []byte("grow"), bytes.Repeat([]byte("x"), 160))
			}
			return b
		}
		p.WriteLimit = 128
		var rejected []writeRejectRecord
		p.OnWriteRejected = func(kind, op string, size, limit int) {
			rejected = append(rejected, writeRejectRecord{kind, op, size, limit})
		}
		if framed {
			p.EnableLanes(nil, nil)
			lw := p.frameWriter()
			p.out.Store(lw)
			lw.start()
		}
		raw, _ := oldNotify("e", "grow")
		err := p.Notify("e", "grow")
		if !errors.Is(err, ErrMessageTooLarge) || len(rejected) != 1 || rejected[0] != (writeRejectRecord{"event", "e", len(raw) + 156, 128}) || wire.Len() != 0 {
			t.Fatal(framed, err, rejected, wire.Len())
		}
		filtered = true
		if err := p.Notify("e", "ok"); err != nil || wire.Len() == 0 {
			t.Fatal("rejected line poisoned successor", err)
		}
		p.Close(nil)
	}
	// The filter expands a second line after the first has consumed most
	// of this write. A rule changes before the next physical batch.
	replacement := byte('x')
	filters := 0
	lw := newLaneWriter(io.Discard, nil, nil, func(b []byte) []byte {
		filters++
		if b[0] == '{' {
			b[5]++
			return append(b, bytes.Repeat([]byte{replacement}, 256)...)
		}
		return b
	})
	a := historyLine(t, lw, route{LaneEvents, false}, bytes.Repeat([]byte("a"), framePayloadMax-64))
	b := historyLine(t, lw, route{LaneEvents, false}, []byte(`{"n":1}`))
	batch, done := lw.fillLocked(nil, nil, time.Now())
	if len(batch) > frameMax || !slices.Equal(done, []*outLine{a}) || b.started {
		t.Fatal("Z06 physical batch", len(batch))
	}
	replacement = 'y'
	batch, done = lw.fillLocked(nil, nil, time.Now())
	want := append([]byte(`{"n":2}`), bytes.Repeat([]byte{'y'}, 256)...)
	if !bytes.Equal(batch[frameHeader:], want) || !slices.Equal(done, []*outLine{b}) || filters != 3 {
		t.Fatal("filtered successor", len(batch), filters)
	}
}

func TestDeferredFilterRewritesOriginalValue(t *testing.T) {
	calls := 0
	lw := newLaneWriter(io.Discard, nil, nil, func(b []byte) []byte {
		if b[0] == '{' {
			calls++
			b[5]++ // increment the single-digit value in place
		}
		return b
	})
	historyLine(t, lw, route{LaneEvents, false}, bytes.Repeat([]byte("a"), framePayloadMax-1))
	line := historyLine(t, lw, route{LaneEvents, false}, []byte(`{"n":1}`))
	lw.fillLocked(nil, nil, time.Now())
	require(t, !line.started && string(line.b) == `{"n":1}`, "speculative filter changed queued bytes")
	batch, _ := lw.fillLocked(nil, nil, time.Now())
	requireEqual(t, string(batch[frameHeader:]), `{"n":2}`)
	requireEqual(t, calls, 1)
}

func TestTemporaryLaneRefusalKeepsPeerOpen(t *testing.T) {
	var wire bytes.Buffer
	p := New("h", scriptWriter{func(b []byte) (int, error) {
		if bytes.Contains(b, []byte(CodeLanesRefused)) {
			return 0, NotSent(io.ErrNoProgress)
		}
		return wire.Write(b)
	}})
	defer p.Close(nil)
	p.EnableLanes(nil, nil)
	p.answerLanes(message{ID: "offer", Params: Marshaled(`{"versions":[]}`)})
	requireOK(t, p.Notify("next", nil))
	require(t, bytes.Contains(wire.Bytes(), []byte(`"event":"next"`)), "missing next event")
}

func FuzzLaneFIFO(f *testing.F) {
	for _, ops := range [][]byte{{0, 4, 8, 5, 2}, {4, 0, 4, 0, 5, 2, 0, 2}, {0, 1, 0, 2}, {0, 0, 0, 0, 0, 0, 9, 5, 2}} {
		f.Add(ops)
	}
	f.Fuzz(func(t *testing.T, ops []byte) {
		if len(ops) > 256 {
			return
		}
		lw := newLaneWriter(io.Discard, nil, nil, nil)
		var queue []*outLine
		flush := func() {
			var done []*outLine
			for len(lw.lanes[LaneEvents].lines) > 0 {
				wire, part := lw.fillLocked(nil, nil, time.Time{})
				if len(wire) == 0 {
					t.Fatal("fifo stalled")
				}
				done = append(done, part...)
			}
			if !slices.Equal(queue, done) {
				t.Fatal("withdrawal or refill changed FIFO order")
			}
			queue = queue[:0]
		}
		for i, op := range ops {
			switch op % 4 {
			case 0, 3:
				line := historyLine(t, lw, route{LaneEvents, false}, fmt.Appendf(nil, "event-%d", i))
				queue = append(queue, line)
			case 1:
				if len(queue) > 0 {
					k := int(op/4) % len(queue)
					if !lw.withdraw(queue[k]) {
						t.Fatal("unstarted line not withdrawn")
					}
					queue = slices.Delete(queue, k, k+1)
				}
			case 2:
				flush()
			}
		}
		flush()
	})
}

func TestRewrittenReplyAtAdmissionLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, keep := range []bool{false, true} {
			w := newStuckWriter()
			p := New("h", w)
			p.EnableLanes(nil, nil)
			p.LineFilter = bytes.Clone
			if keep {
				p.LineWritten = func([]byte) {}
			}
			p.OnRequest = func(context.Context, string, json.RawMessage) (any, error) { return "value", nil }
			lw := p.frameWriter()
			p.out.Store(lw)
			lw.start()
			line, _ := encodeLine(message{ID: "r", Result: Marshaled(`"value"`)})
			g := &p.outgoing[laneCount]
			sibling := queuedBytes - len(line)
			requireOK(t, g.reserve(t.Context(), p, &writeObservation{}))
			requireOK(t, g.charge(t.Context(), p, &writeObservation{}, sibling))
			done := make(chan struct{})
			go func() { defer close(done); p.handle(t.Context(), message{ID: "r", Method: "read"}) }()
			<-w.started
			want := int64(queuedBytes)
			if keep {
				want += int64(len(line))
			}
			requireEqual(t, g.bytes, want)
			close(w.release)
			<-done
			_, bodies := heads(t, []byte(w.String()))
			require(t, len(bodies) == 1 && bytes.Equal(bodies[0], bytes.TrimSuffix(line, newline)), "missing correlated reply")
			requireEqual(t, g.bytes, int64(sibling))
			g.release(int64(sibling))
			p.Close(nil)
		}
	})
}

func TestTrackedFramedReplyWaitsForActiveIO(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newStuckWriter()
		hook := make(chan struct{})
		p, in, stop := historyPeer(t, w, func(p *Peer) {
			p.EnableLanes(nil, nil)
			p.TrackReplies = true
			p.OnRequest = func(ctx context.Context, _ string, _ json.RawMessage) (any, error) {
				AfterReply(ctx, func() { close(hook) })
				return strings.Repeat("x", 2*framePayloadMax), nil
			}
			lw := p.frameWriter()
			p.out.Store(lw)
			lw.start()
		})
		defer stop()
		_, err := io.WriteString(in, "{\"id\":\"r\",\"method\":\"read\"}\n")
		requireOK(t, err)
		<-w.started
		queued := async(func() error { return p.Notify("next", nil) })
		synctest.Wait()
		p.Close(io.EOF)
		requireErrorIs(t, <-queued, ErrNotSent)
		synctest.Wait()
		require(t, !ready(hook), "AfterReply ran during the nonfinal physical write")
		close(w.release)
		<-hook
	})
}

func TestStaleCheckDuringReentrantFilter(t *testing.T) {
	p := historyResumable()
	lw := p.lw
	then := time.Now().Add(-time.Hour)
	lw.seq = 1
	lw.keepLocked(1, []byte("old"), then)
	p.resume.sr.waitSince = then
	skipped := make(chan bool, 1)
	lw.filter = func(b []byte) []byte {
		// The dispatcher holds its lock. A watchdog tick must leave Peer.mu available to the callback.
		skipped <- p.staleLoss(time.Second) == nil
		p.Close(io.EOF)
		return b
	}
	lw.start()
	done := async(func() error { return p.Notify("tick", nil) })
	require(t, receiveWithin(t, skipped, time.Second, "watchdog blocked on the filter"), "watchdog retired a busy writer")
	receiveWithin(t, done, time.Second, "filter could not close the peer")
	requireErrorIs(t, p.Err(), io.EOF)
}

func TestCreditWindowDurationRounding(t *testing.T) {
	now := time.Now()
	w := newCreditWindow()
	w.rate = 81920
	w.wrote(1, 1, now, true)
	w.acked(1, clockMS(now), now.Add(700*time.Millisecond))
	requireEqual(t, w.cwnd, 65536)
	requireEqual(t, addDuration(math.MaxInt64-time.Nanosecond, queueTarget), time.Duration(math.MaxInt64))
}
