package rpc

import (
	"testing"
	"time"
)

// fill sends bulk frames of the window's size until it is full, all from at; it returns the last seq.
func (w *creditWindow) fillFrom(seq uint64, at time.Time) uint64 {
	for w.canSend(w.frameSize()) {
		seq++
		w.wrote(seq, w.frameSize(), at, true)
	}
	return seq
}

func TestBulkWindowGrowsOnAnIdleLink(t *testing.T) {
	w := newCreditWindow()
	now := time.Unix(1_000_000, 0)
	seq := uint64(0)
	for range 20 {
		seq = w.fillFrom(seq, now)
		require(t, w.limited, "a full window was not noted")
		now = now.Add(10 * time.Millisecond) // a round trip with no queue
		w.acked(seq, clockMS(now), now)
	}
	requireEqual(t, w.cwnd, windowMax)
	require(t, !(w.inFlight != 0 || len(w.sent) != 0), "in flight %d, %d entries", w.inFlight, len(w.sent))
	requireEqual(t, w.frameSize(), framePayloadMax)
}

func TestBulkWindowShrinksWhenFramesQueue(t *testing.T) {
	w := newCreditWindow()
	w.cwnd = 1 << 20
	now := time.Unix(1_000_000, 0)
	w.wrote(1, 1000, now, true)
	w.acked(1, clockMS(now.Add(400*time.Millisecond)), now.Add(400*time.Millisecond)) // the link's own round trip
	before := w.cwnd
	seq := uint64(1)
	for i := 0; i < 3; i++ {
		seq++
		w.wrote(seq, 1000, now, true)
	}
	now = now.Add(time.Second)
	w.acked(seq-2, clockMS(now), now) // 1 s: 600 ms queued
	require(t, !(w.cwnd >= before), "window %d did not shrink", w.cwnd)
	cut := w.cwnd
	w.acked(seq-1, clockMS(now.Add(10*time.Millisecond)), now.Add(10*time.Millisecond)) // the same round trip: no second cut
	requireEqual(t, w.cwnd, cut)
	for range 100 {
		seq++
		w.wrote(seq, 1000, now, true)
		now = now.Add(3 * time.Second)
		w.acked(seq, clockMS(now), now)
	}
	if w.cwnd != windowMin || w.frameSize() != bulkFrameMin {
		t.Fatalf("window %d, frame %d", w.cwnd, w.frameSize())
	}
}

// A window bulk did not fill does not grow: a burst later would find it larger than the link has shown it can take.
func TestBulkWindowGrowsOnlyWhenItWasTheLimit(t *testing.T) {
	w := newCreditWindow()
	now := time.Unix(1_000_000, 0)
	for i := uint64(1); i <= 50; i++ {
		w.wrote(i, 1000, now, true)
		now = now.Add(5 * time.Millisecond)
		w.acked(i, clockMS(now), now)
	}
	requireEqual(t, w.cwnd, windowInit)
}

func TestBulkWindowCanSend(t *testing.T) {
	w := newCreditWindow()
	require(t, w.canSend(10*windowInit), "nothing in flight: one frame of any size may go")
	w.wrote(1, windowInit-100, time.Now(), true)
	require(t, !w.canSend(200) && w.limited, "over the window")
	require(t, w.canSend(100), "exactly the window")
}

func TestBulkWindowEntriesStayBounded(t *testing.T) {
	w := newCreditWindow()
	start := time.Unix(1_000_000, 0)
	for i := uint64(1); i <= 3*maxSentEntries; i++ {
		w.wrote(i, 10, start.Add(time.Duration(i)), true)
	}
	require(t, !(len(w.sent) > maxSentEntries), "%d entries", len(w.sent))
	w.acked(3*maxSentEntries, clockMS(start.Add(time.Second)), start.Add(time.Second))
	require(t, !(w.inFlight != 0 || len(w.sent) != 0), "in flight %d after acknowledging everything", w.inFlight)
}

func TestBaseDelayForgetsOldMinutesAndWraps(t *testing.T) {
	var b baseDelay
	now := time.Unix(1_000_000*60, 0)
	b.add(50, now)
	b.add(300, now.Add(time.Minute))
	requireEqual(t, b.min(), 50)
	b.add(300, now.Add(baseSlots*time.Minute))
	requireEqual(t, b.min(), 300)
	// Two clocks far apart: delays near the top of the range and past its wrap compare by their difference.
	var w baseDelay
	w.add(1<<32-10, now)
	w.add(5, now) // 15 ms later than the first, past the wrap
	requireEqual(t, w.min(), 1<<32-10)
}

func TestCreditWindowJudgesFramesByTheirKind(t *testing.T) {
	t.Run("full frames next to short ones", func(t *testing.T) {
		w := newCreditWindow()
		now := time.Unix(1_000_000, 0)
		w.wrote(1, 50, now, false)
		w.acked(1, clockMS(now.Add(400*time.Millisecond)), now.Add(400*time.Millisecond)) // a short frame: the link's delay alone
		seq := w.fillFrom(1, now)
		w.acked(seq, clockMS(now.Add(540*time.Millisecond)), now.Add(540*time.Millisecond)) // full frames: the delay and their own time on the wire
		if w.base[1].min() != 540 || w.cwnd <= windowInit {
			t.Fatalf("full frames: base %d ms, window %d", w.base[1].min(), w.cwnd)
		}
	})
	t.Run("short frames alone", func(t *testing.T) {
		w := newCreditWindow()
		now := time.Unix(1_000_000, 0)
		seq := uint64(0)
		for range 10 { // a window of 6 KiB lines each round trip, no queue
			for w.canSend(6 << 10) {
				seq++
				w.wrote(seq, 6<<10, now, false)
			}
			now = now.Add(200 * time.Millisecond)
			w.acked(seq, clockMS(now), now)
		}
		require(t, !(w.cwnd < 16*windowInit), "window %d after 10 quiet round trips of short frames", w.cwnd)
	})
}

func TestCreditWindowMergedEntryTakesTheNewestTime(t *testing.T) {
	w := newCreditWindow()
	start := time.Unix(1_000_000, 0)
	for i := uint64(1); i <= maxSentEntries; i++ {
		w.wrote(i, 10, start, true)
	}
	later := start.Add(10 * time.Second)
	w.wrote(maxSentEntries+1, 10, later, true)
	w.acked(maxSentEntries+1, clockMS(later.Add(100*time.Millisecond)), later.Add(100*time.Millisecond))
	requireEqual(t, w.rtt, 100*time.Millisecond)
}

func TestCreditWindowAcrossABusyWayBack(t *testing.T) {
	const rate = 30_000 // bytes a second the link carries this way
	w := newCreditWindow()
	now := time.Unix(1_000_000, 0)
	seq := uint64(0)
	var back time.Duration
	for round := range 8 {
		back = 2*time.Second + time.Duration(round)*1500*time.Millisecond // acknowledgements wait this long on the way back
		start := now
		var sent []sentFrame
		for w.canSend(w.frameSize()) {
			seq++
			n := w.frameSize()
			w.wrote(seq, n, start, true)
			sent = append(sent, sentFrame{seq: seq, bytes: n, at: start})
		}
		read := start.Add(200 * time.Millisecond) // one way, then each frame in its turn at the link's rate
		for _, f := range sent {
			read = read.Add(time.Duration(f.bytes) * time.Second / rate)
			now = read.Add(back)
			w.acked(f.seq, clockMS(read), now)
		}
	}
	require(t, !(w.rate < rate*8/10 || w.rate > rate*12/10), "delivery rate %.0f, the link's %d", w.rate, rate)
	if need := int(rate * back.Seconds() * 8 / 10); w.cwnd < need {
		t.Fatalf("window %d, under the %d the link carries in a round trip", w.cwnd, need)
	}
	if w.frameSize() > bulkFrameMin*2 {
		t.Fatalf("frames of %d on a %d B/s link", w.frameSize(), rate)
	}
}

// wayBack is what the other side sends while a simulated window sends bulk (simWayBack).
type wayBack struct {
	frame int           // its frames' size; 0: nothing, and each frame is acknowledged as it is read
	queue int           // the most it keeps waiting
	stop  time.Duration // when it stops sending (0: never), its queue draining then; until then it keeps queue waiting
}

// simWayBack runs w for d against a link of rate bytes a second and oneWay delay each way whose other direction
// carries back: an acknowledgement goes out when the other side's frame being written ends, naming the newest frame
// read by then, and waits behind what is queued, which drains and fills again (no faster than a frame a frame) unless
// back.stop is set. The window always has bulk to send. It returns what the other side read after warmUp, a second,
// and the longest a frame written after warmUp waited to go on the link.
func simWayBack(w *creditWindow, rate float64, oneWay time.Duration, back wayBack, d, warmUp time.Duration) (float64, time.Duration) {
	type inFlight struct {
		seq  uint64
		read time.Time // the other side reads it
	}
	type ack struct {
		seq   uint64
		read  time.Time
		leave time.Time // it goes out
		at    time.Time // it arrives
	}
	perByte := float64(time.Second) / rate
	frameTime := time.Duration(float64(back.frame) * perByte)
	backQueue := time.Duration(float64(back.queue) * perByte)
	start := time.Unix(1_000_000, 0)
	free := start // when the link is free to start the next frame
	var frames []inFlight
	var acks []ack
	seq := uint64(0)
	read := 0
	var worst time.Duration
	for now := start; now.Before(start.Add(d)); now = now.Add(time.Millisecond) {
		for len(acks) > 0 && !acks[0].at.After(now) {
			w.acked(acks[0].seq, clockMS(acks[0].read), now)
			acks = acks[1:]
		}
		for len(frames) > 0 && !frames[0].read.After(now) {
			f := frames[0]
			frames = frames[1:]
			// Acknowledged when the other side's frame being written ends, behind the queue.
			leave, waits := f.read, time.Duration(0)
			if frameTime > 0 {
				n := f.read.Sub(start)/frameTime + 1
				leave = start.Add(n * frameTime)
				half := (backQueue + frameTime - 1) / frameTime
				switch k := n % (2*half + 1); {
				case back.stop > 0 && leave.Before(start.Add(back.stop)):
					waits = backQueue
				case back.stop > 0:
					if waits = backQueue - leave.Sub(start.Add(back.stop)); waits <= 0 { // drained: nothing to wait for
						leave, waits = f.read, 0
					}
				case k <= half:
					waits = max(backQueue-k*frameTime, 0)
				default:
					waits = min((k-half)*frameTime, backQueue)
				}
			}
			a := ack{seq: f.seq, read: f.read, leave: leave, at: leave.Add(waits + oneWay)}
			if k := len(acks); k > 0 && acks[k-1].leave.Equal(leave) {
				a.at = acks[k-1].at
				acks[k-1] = a // one acknowledgement for what was read before it went out: of the newest frame
			} else {
				if k > 0 {
					a.at = maxTime(a.at, acks[k-1].at) // in order
				}
				acks = append(acks, a)
			}
		}
		for {
			n := w.frameSize()
			if !w.canSend(n) {
				break
			}
			seq++
			w.wrote(seq, n, now, true)
			begin := maxTime(free, now)
			if now.Sub(start) >= warmUp {
				worst = max(worst, begin.Sub(now))
			}
			free = begin.Add(time.Duration(float64(n) * perByte))
			frames = append(frames, inFlight{seq: seq, read: free.Add(oneWay)})
			if free.Sub(start) >= warmUp && free.Sub(start) < d {
				read += n
			}
		}
	}
	return float64(read) / (d - warmUp).Seconds(), worst
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func TestCreditWindowKeepsTheLinkBusyWhenTheWayBackIsFull(t *testing.T) {
	const rate = 30_000
	for _, queue := range []int{0, 64 << 10, 256 << 10} {
		w := newCreditWindow()
		if got, _ := simWayBack(&w, rate, 200*time.Millisecond, wayBack{frame: 32 << 10, queue: queue, stop: time.Hour}, time.Minute, 30*time.Second); got < rate*97/100 {
			t.Errorf("%d KiB queued on the way back: %.0f B/s of a %d B/s link", queue>>10, got, rate)
		}
		w = newCreditWindow()
		if got, _ := simWayBack(&w, rate, 200*time.Millisecond, wayBack{frame: 32 << 10, queue: queue}, 2*time.Minute, 30*time.Second); got < rate*95/100 {
			t.Errorf("%d KiB draining and filling on the way back: %.0f B/s of a %d B/s link", queue>>10, got, rate)
		}
	}
}

func TestCreditWindowWhenTheWayBackDrains(t *testing.T) {
	const rate = 30_000
	for _, queue := range []int{64 << 10, 256 << 10} {
		back := wayBack{frame: 32 << 10, queue: queue, stop: time.Minute}
		w := newCreditWindow()
		if _, worst := simWayBack(&w, rate, 200*time.Millisecond, back, 90*time.Second, back.stop); worst > 2*time.Second {
			t.Errorf("%d KiB draining on the way back: a frame waited %s to go out", queue>>10, worst)
		}
		drained := back.stop + time.Duration(float64(queue)/rate*float64(time.Second))
		w = newCreditWindow()
		if _, worst := simWayBack(&w, rate, 200*time.Millisecond, back, 90*time.Second, drained+2*time.Second); worst > 700*time.Millisecond {
			t.Errorf("%d KiB drained on the way back: a frame waited %s to go out 2 s later", queue>>10, worst)
		}
	}
}

func TestCreditWindowOnAPlainLink(t *testing.T) {
	for _, c := range []struct {
		rate  float64
		worst time.Duration
	}{{30_000, 600 * time.Millisecond}, {1_000_000, 200 * time.Millisecond}} {
		w := newCreditWindow()
		got, worst := simWayBack(&w, c.rate, 200*time.Millisecond, wayBack{}, 2*time.Minute, 30*time.Second)
		check(t, !(got < c.rate*95/100), "%.0f B/s link: %.0f B/s", c.rate, got)
		if worst > c.worst {
			t.Errorf("%.0f B/s link: a frame waited %s to go out, want under %s", c.rate, worst, c.worst)
		}
	}
}

func TestCreditWindowGrowsLittlePastTheLink(t *testing.T) {
	w := newCreditWindow()
	now := time.Unix(1_000_000, 0)
	w.cwnd, w.rate = 40_000, 30_000 // a round trip of 400 ms needs 15 KB, 18 KB with queueTarget's
	for seq := uint64(1); seq <= 8; seq++ {
		w.wrote(seq, 4096, now, true)
	}
	w.limited = true                                                                  // the window held frames back
	w.acked(8, clockMS(now.Add(200*time.Millisecond)), now.Add(400*time.Millisecond)) // nothing queued
	requireEqual(t, w.cwnd, 40_000)
}

func TestCreditWindowSpanStartsWhenTheBytesCouldArrive(t *testing.T) {
	w := newCreditWindow()
	now := time.Unix(1_000_000, 0)
	w.rate = 30_000
	w.wrote(1, 4096, now, true)
	w.acked(1, clockMS(now.Add(200*time.Millisecond)), now.Add(400*time.Millisecond))
	later := now.Add(5 * time.Second) // nothing to send meanwhile
	w.rates[0] = rateSample{rate: 30_000, at: later}
	w.wrote(2, 4096, later, true)
	w.wrote(3, 4096, later, true)
	w.acked(3, clockMS(later.Add(500*time.Millisecond)), later.Add(700*time.Millisecond))
	require(t, !(w.cwnd > 64<<10), "window %d after a pause, on a link that carries 30 KB/s with a 400 ms round trip", w.cwnd)
}

func TestCreditWindowShrinksWhenEffectiveRateDrops(t *testing.T) {
	w := newCreditWindow()
	now := time.Unix(1_000_000, 0)
	seq := uint64(0)

	// Warm up at 300 KB/s uncompressed with a 300 ms RTT and a 600 ms ack span (similar to compressible binary headers).
	const fastRate = 300_000
	w.cwnd = 256 << 10
	seq++
	w.wrote(seq, 28<<10, now, true)
	w.acked(seq, clockMS(now.Add(150*time.Millisecond)), now.Add(300*time.Millisecond))
	for range 3 {
		now = now.Add(100 * time.Millisecond)
		seq++
		w.wrote(seq, 30_000, now, true)
		recv := now.Add(150 * time.Millisecond)
		w.acked(seq, clockMS(recv), now.Add(300*time.Millisecond))
	}
	require(t, !(w.rate < fastRate*8/10), "warm-up rate %.0f B/s, want near %d B/s", w.rate, fastRate)
	// Put a large window in flight as observed in #13761 (~346 KiB in flight, ~257 KiB window).
	w.cwnd = 257 << 10
	sentAt := now
	for range 12 {
		seq++
		w.wrote(seq, 28<<10, sentAt, true)
	}

	// Effective rate drops to 100 KB/s while forward queueing climbs past 4*queueTarget (e.g. 1.5 s queued).
	recv := sentAt.Add(1650 * time.Millisecond)
	ackAt := recv.Add(150 * time.Millisecond)
	w.acked(seq-10, clockMS(recv), ackAt) // 56 KiB read over ~560 ms -> ~100 KB/s, queued = 1.5 s
	recv2 := recv.Add(560 * time.Millisecond)
	ackAt2 := recv2.Add(150 * time.Millisecond)
	w.acked(seq-8, clockMS(recv2), ackAt2) // 56 KiB in 560 ms = 100 KB/s, queued = 2.06 s

	if w.cwnd > 160<<10 {
		t.Fatalf("window %d stayed pinned near stale peak after rate drop and severe queueing (rate=%.0f)", w.cwnd, w.rate)
	}
	require(t, !(w.rate > 150_000), "stale peak rate %.0f B/s was not lowered under severe forward queueing", w.rate)
	if got := w.frameSize(); got > 16<<10 {
		t.Fatalf("frameSize %d stayed inflated after rate drop (rate=%.0f)", got, w.rate)
	}
}
