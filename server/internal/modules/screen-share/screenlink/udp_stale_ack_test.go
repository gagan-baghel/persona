package screenlink

import (
	"bytes"
	"encoding/binary"
	"sync"
	"testing"
	"time"
)

// A stale mid-frame TCP TypeAck that arrives after the phone has rewound to a message boundary and moved video onto a
// UDP flow must not advance ch.base or truncate ch.buf, so UDP NACK retransmission still recovers the message cleanly.
func TestStaleTCPAckAfterUDPHandoverPreservesMessageAndNACKRecovery(t *testing.T) {
	limits := resetTestLimits()
	limits.WindowVideo = 256 << 10
	l := openResetUDPLink(t, limits)
	l.up.prove()

	// Move video to the direct TLS route first, matching how the phone switches from direct TCP to its UDP flow.
	parent := directTransport(l.s)
	l.direct.send(TypeUse, chanOffset(l.id, 0))
	l.p.nextOf(TypeResumed)
	waitChannelActive(t, l.s, l.id, parent)

	// Switch video onto the UDP flow at message boundary 0 and drop one shard of a >16 KiB frame on its first trip.
	l.up.use(l.id, 0)
	flow := udpFlowTransport(l.s)
	waitChannelActive(t, l.s, l.id, flow)

	droppedFirst := false
	l.up.mu.Lock()
	l.up.autoAsk = false
	l.up.drop = func(h udpFragmentHead) bool {
		if h.Offset == 0 && h.Block == 0 && h.Index == 0 && !droppedFirst {
			droppedFirst = true
			return true
		}
		return false
	}
	l.up.mu.Unlock()

	msg := videoFrameMsg(1, true, 2*dataChunk+1000)
	writeVideo(l.helper, msg)
	waitFor(t, "the >16 KiB frame to be sent on UDP with one shard missing", func() bool {
		base, sent := channelPosition(l.s, l.id)
		l.up.mu.Lock()
		lost := droppedFirst
		l.up.mu.Unlock()
		return base == 0 && sent == uint64(len(msg)) && lost
	})

	// Deliver a delayed mid-frame TCP TypeAck from the old TCP carrier (parent TLS) after UDP handover.
	l.direct.send(TypeAck, chanOffset(l.id, dataChunk))
	closeTestPingFence(t, l.p, l.direct)

	l.s.mu.Lock()
	ch := l.s.chans[l.id]
	base, sent, bufLen, markCount := ch.base, ch.sent, len(ch.buf), len(ch.marks)
	var firstMark uint64
	if markCount > 0 {
		firstMark = ch.marks[0].off
	}
	resetPending, active, parentDead := ch.reset, ch.active, parent.dead
	l.s.mu.Unlock()
	if active != flow || parentDead {
		t.Fatalf("stale TCP ack disturbed transports: active==flow=%v parentDead=%v", active == flow, parentDead)
	}
	if base != 0 || sent != uint64(len(msg)) || bufLen != len(msg) || markCount != 1 || firstMark != 0 || resetPending {
		t.Fatalf("stale TCP ack mutated UDP channel state: base=%d sent=%d buf=%d marks=%d firstMark=%d reset=%v",
			base, sent, bufLen, markCount, firstMark, resetPending)
	}

	// RFB remains on TCP and still processes its TCP TypeAck normally while video rides UDP.
	rfbPayload := pattern(256)
	go l.ss.Write(rfbPayload)
	waitFor(t, "RFB TCP acknowledgement while video is on UDP", func() bool {
		rfbBase, _ := channelPosition(l.s, RFB)
		return rfbBase == uint64(len(rfbPayload))
	})

	// Request the missing shard at offset 0 via udpNack; the node must retransmit it from the intact buffer.
	nack := []byte{udpNack, l.id}
	nack = binary.BigEndian.AppendUint64(nack, 0)
	nack = binary.BigEndian.AppendUint16(nack, 0)
	nack = binary.BigEndian.AppendUint16(nack, 0)
	l.up.send(nack)

	waitFor(t, "the message to complete via UDP NACK retransmission", func() bool {
		return len(l.up.delivered()) == len(msg) || l.p.failed()
	})
	if !bytes.Equal(l.up.delivered(), msg) {
		t.Fatal("the UDP message recovered after stale TCP ack differs")
	}
	waitFor(t, "the completed UDP message to be acknowledged", func() bool {
		base, sent := channelPosition(l.s, l.id)
		return base == uint64(len(msg)) && sent == uint64(len(msg))
	})
	if l.p.resetCount() != 0 {
		t.Fatalf("stale TCP ack caused %d unexpected resets", l.p.resetCount())
	}
	l.p.checkHealthy()
}

// A stale mid-frame TCP TypeAck during UDP delivery must not cause udpWant to see from < ch.base and emit a
// non-boundary udpReset; instead udpWant resends the missing whole message and delivery finishes without a reset.
func TestStaleTCPAckAfterUDPHandoverDoesNotTriggerNonBoundaryReset(t *testing.T) {
	limits := resetTestLimits()
	limits.WindowVideo = 256 << 10
	l := openResetUDPLink(t, limits)
	l.up.prove()
	l.up.use(l.id, 0)
	flow := udpFlowTransport(l.s)
	waitChannelActive(t, l.s, l.id, flow)

	first := videoFrameMsg(1, true, 2*dataChunk+1000)
	second := videoFrameMsg(2, false, 1000)
	total := uint64(len(first) + len(second))

	l.up.mu.Lock()
	l.up.autoAsk = false
	l.up.drop = func(h udpFragmentHead) bool { return h.Offset == 0 }
	l.up.mu.Unlock()

	writeAll(l.helper, [][]byte{first, second})
	waitFor(t, "both messages sent on UDP with the second buffered at the phone", func() bool {
		base, sent := channelPosition(l.s, l.id)
		l.up.mu.Lock()
		_, hasSecond := l.up.msgs[uint64(len(first))]
		l.up.mu.Unlock()
		return base == 0 && sent == total && hasSecond
	})

	// Send stale mid-frame TCP TypeAcks on both TCP carriers (direct TLS parent and video relay).
	relay := l.p.carriers[1]
	l.direct.send(TypeAck, chanOffset(l.id, dataChunk))
	closeTestPingFence(t, l.p, l.direct)
	relay.send(TypeAck, chanOffset(l.id, dataChunk))
	closeTestPingFence(t, l.p, relay)

	// Re-enable delivery of message 0 and ask for it via udpWant [0, len(first)).
	l.up.mu.Lock()
	l.up.drop = nil
	l.up.mu.Unlock()
	want := make([]byte, 18)
	want[0], want[1] = udpWant, l.id
	binary.BigEndian.PutUint64(want[2:], 0)
	binary.BigEndian.PutUint64(want[10:], uint64(len(first)))
	l.up.send(want)

	expected := append(append([]byte(nil), first...), second...)
	waitFor(t, "both messages delivered without a non-boundary reset", func() bool {
		return len(l.up.delivered()) == len(expected) || l.p.failed()
	})
	if !bytes.Equal(l.up.delivered(), expected) {
		t.Fatal("delivered video after udpWant differs")
	}
	if l.p.resetCount() != 0 {
		t.Fatalf("received %d resets after stale TCP ack and udpWant, want 0", l.p.resetCount())
	}
	l.p.checkHealthy()
}

// A stale mid-frame TCP TypeAck during UDP delivery must also leave udpSkip(0) on the message boundary: skip drops the
// frame to the end of the message and asks for a keyframe instead of emitting a non-boundary udpReset at dataChunk.
func TestStaleTCPAckAfterUDPHandoverSkipResetsAtMessageBoundary(t *testing.T) {
	limits := resetTestLimits()
	limits.WindowVideo = 256 << 10
	l := openResetUDPLink(t, limits)
	l.up.prove()
	l.up.use(l.id, 0)
	flow := udpFlowTransport(l.s)
	waitChannelActive(t, l.s, l.id, flow)

	l.up.mu.Lock()
	l.up.autoAsk = false
	l.up.drop = func(h udpFragmentHead) bool { return h.Offset == 0 }
	l.up.mu.Unlock()

	lost := videoFrameMsg(1, false, 2*dataChunk+1000)
	writeVideo(l.helper, lost)
	waitFor(t, "the droppable >16 KiB frame to be sent on UDP", func() bool {
		base, sent := channelPosition(l.s, l.id)
		return base == 0 && sent == uint64(len(lost))
	})

	// Stale mid-frame TCP TypeAck arrives while UDP is active.
	l.direct.send(TypeAck, chanOffset(l.id, dataChunk))
	closeTestPingFence(t, l.p, l.direct)

	requests := keyframeRequests(l.helper)
	if off := l.up.skip(); off != 0 {
		t.Fatalf("skip offset %d, want 0", off)
	}
	reset := l.up.next(udpReset)
	if at := binary.BigEndian.Uint64(reset[2:]); at != uint64(len(lost)) {
		t.Fatalf("udpSkip emitted reset at %d, want message boundary %d (not mid-message %d)", at, len(lost), dataChunk)
	}
	nextKeyframeRequest(t, requests)

	l.up.mu.Lock()
	l.up.drop = nil
	l.up.mu.Unlock()
	key := videoFrameMsg(2, true, 1000)
	writeVideo(l.helper, key)
	waitFor(t, "the replacement keyframe after skip", func() bool {
		return len(l.up.delivered()) == len(key) || l.p.failed()
	})
	if !bytes.Equal(l.up.delivered(), key) {
		t.Fatal("replacement keyframe after skip differs")
	}
	l.p.checkHealthy()
}

// While a UDP flow carries a channel, in-range TCP TypeAck frames are ignored (leaving buffer, base and unconfirmed
// jump state untouched), whereas an out-of-range TCP TypeAck (off > end) is still rejected as a protocol violation.
func TestOutOfRangeTCPAckStillRejectedWhileUDPActive(t *testing.T) {
	t.Run("unit", func(t *testing.T) {
		flowTr := &transport{flow: &udpFlow{}, acks: map[byte]uint64{}}
		tcpTr := &transport{acks: map[byte]uint64{}}
		bufLen := 2*dataChunk + 1000
		ch := &channel{
			id:        FirstVideo,
			active:    flowTr,
			base:      0,
			sent:      uint64(bufLen),
			buf:       make([]byte, bufLen),
			marks:     []mark{{off: 0, at: time.Now()}},
			jumpValid: true,
			jumpOff:   dataChunk,
			resetOut:  true,
			resetOff:  dataChunk,
		}
		s := &Session{
			chans: map[byte]*channel{FirstVideo: ch},
			now:   time.Now,
			logf:  func(string, ...any) {},
		}
		s.cond = sync.NewCond(&s.mu)

		for _, off := range []uint64{dataChunk, uint64(bufLen)} {
			if !s.handle(tcpTr, TypeAck, chanOffset(FirstVideo, off)) {
				t.Fatalf("in-range stale TCP TypeAck(%d) while UDP active returned false, want true", off)
			}
			if ch.base != 0 || len(ch.buf) != bufLen || ch.jumpConfirmed || !ch.resetOut {
				t.Fatalf("stale TCP TypeAck(%d) mutated channel: base=%d buf=%d jumpConfirmed=%v resetOut=%v",
					off, ch.base, len(ch.buf), ch.jumpConfirmed, ch.resetOut)
			}
		}

		if s.handle(tcpTr, TypeAck, chanOffset(FirstVideo, uint64(bufLen)+1)) {
			t.Fatal("out-of-range TCP TypeAck(end+1) while UDP active returned true, want false")
		}
	})

	t.Run("closes_offending_tcp_transport", func(t *testing.T) {
		limits := resetTestLimits()
		limits.WindowVideo = 256 << 10
		l := openResetUDPLink(t, limits)
		l.up.prove()
		l.up.use(l.id, 0)
		flow := udpFlowTransport(l.s)
		waitChannelActive(t, l.s, l.id, flow)

		l.up.mu.Lock()
		l.up.autoAsk = false
		l.up.drop = func(udpFragmentHead) bool { return true }
		l.up.mu.Unlock()

		msg := videoFrameMsg(1, true, dataChunk+500)
		writeVideo(l.helper, msg)
		waitFor(t, "message buffered and sent on UDP", func() bool {
			base, sent := channelPosition(l.s, l.id)
			return base == 0 && sent == uint64(len(msg))
		})

		relay := l.p.carriers[1]
		relay.send(TypeAck, chanOffset(l.id, uint64(len(msg))+1))
		select {
		case <-relay.gone:
		case <-time.After(2 * time.Second):
			t.Fatal("out-of-range TCP TypeAck while UDP active did not close the offending TCP transport")
		}
		if activeTransport(l.s, l.id) != flow {
			t.Fatal("closing the offending relay disturbed the active UDP flow")
		}
	})
}

// probeDue must require an actual sent message boundary mark in [ch.base, ch.sent) so armProbeLocked never enters a
// 1 ms timer broadcast spin when marks and base diverge.
func TestProbeDueRequiresSentMarkInBuffer(t *testing.T) {
	past := time.Now().Add(-time.Second)

	newFixture := func(base, sent uint64, buf []byte, marks []mark) (*Session, *transport, *channel) {
		udpTr := &transport{flow: &udpFlow{}, sentAt: past, acks: map[byte]uint64{}}
		ch := &channel{
			id:     FirstVideo,
			active: udpTr,
			base:   base,
			sent:   sent,
			buf:    buf,
			marks:  marks,
		}
		s := &Session{
			video: FirstVideo,
			chans: map[byte]*channel{FirstVideo: ch},
			now:   time.Now,
			logf:  func(string, ...any) {},
		}
		s.cond = sync.NewCond(&s.mu)
		return s, udpTr, ch
	}

	t.Run("mark_behind_base_disables_probe_and_timer", func(t *testing.T) {
		s, udpTr, ch := newFixture(dataChunk, 40000, make([]byte, 40000-dataChunk), []mark{{off: 0, at: past}})
		if due, ok := s.probeDue(udpTr, ch); ok || !due.IsZero() {
			t.Fatalf("probeDue with mark behind base = (%v, %v), want (zero, false)", due, ok)
		}
		s.armProbeLocked(udpTr)
		if udpTr.probeTimer != nil {
			udpTr.probeTimer.Stop()
			t.Fatal("armProbeLocked armed a timer when no probeable mark exists")
		}
		if job, ok := s.nextUDPLocked(udpTr); ok {
			t.Fatalf("nextUDPLocked produced unexpected job %+v", job)
		}
	})

	t.Run("no_marks_disables_probe_and_timer", func(t *testing.T) {
		s, udpTr, ch := newFixture(0, 40000, make([]byte, 40000), nil)
		if _, ok := s.probeDue(udpTr, ch); ok {
			t.Fatal("probeDue with nil marks returned true, want false")
		}
		s.armProbeLocked(udpTr)
		if udpTr.probeTimer != nil {
			udpTr.probeTimer.Stop()
			t.Fatal("armProbeLocked armed a timer with nil marks")
		}
	})

	t.Run("only_unsent_mark_at_or_after_sent_disables_probe", func(t *testing.T) {
		s, udpTr, ch := newFixture(dataChunk, 40000, make([]byte, 50000-dataChunk),
			[]mark{{off: 0, at: past}, {off: 40000, at: past}})
		if _, ok := s.probeDue(udpTr, ch); ok {
			t.Fatal("probeDue with no mark in [base, sent) returned true, want false")
		}
		s.armProbeLocked(udpTr)
		if udpTr.probeTimer != nil {
			udpTr.probeTimer.Stop()
			t.Fatal("armProbeLocked armed a timer when no mark lies in [base, sent)")
		}
	})

	t.Run("valid_sent_mark_produces_tail_probe", func(t *testing.T) {
		msg := videoFrameMsg(1, true, 4000)
		s, udpTr, ch := newFixture(0, uint64(len(msg)), msg, []mark{{off: 0, at: past}})
		if due, ok := s.probeDue(udpTr, ch); !ok || due.IsZero() {
			t.Fatalf("probeDue with valid sent mark = (%v, %v), want (non-zero, true)", due, ok)
		}
		job, ok := s.nextUDPLocked(udpTr)
		if !ok || !job.resent || job.off != 0 || len(job.shards) != 1 || udpTr.probes != 1 {
			t.Fatalf("nextUDPLocked = (%+v, %v) probes=%d, want tail probe for offset 0", job, ok, udpTr.probes)
		}
	})

	t.Run("newer_sent_mark_past_partial_base_is_probed", func(t *testing.T) {
		second := videoFrameMsg(2, false, 4000)
		buf := append(make([]byte, 40000-dataChunk), second...)
		s, udpTr, ch := newFixture(dataChunk, 40000+uint64(len(second)), buf,
			[]mark{{off: 0, at: past}, {off: 40000, at: past}})
		if _, ok := s.probeDue(udpTr, ch); !ok {
			t.Fatal("probeDue returned false despite a valid sent mark at 40000")
		}
		job, ok := s.nextUDPLocked(udpTr)
		if !ok || !job.resent || job.off != 40000 || len(job.msg) != len(second) || udpTr.probes != 1 {
			t.Fatalf("nextUDPLocked = (%+v, %v) probes=%d, want tail probe for offset 40000", job, ok, udpTr.probes)
		}
	})
}
