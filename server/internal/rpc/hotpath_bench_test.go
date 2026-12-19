package rpc

import (
	"bytes"
	"fmt"
	"io"
	"testing"
	"time"
)

func BenchmarkLaneShortFIFO(b *testing.B) {
	for _, depth := range []int{64, 1024, 8192} {
		b.Run(fmt.Sprint(depth), func(b *testing.B) {
			line := []byte("{\"event\":\"tick\",\"params\":1}\n")
			batch := make([]byte, 0, frameMax)
			now := time.Now()
			for b.Loop() {
				lw := newLaneWriter(io.Discard, nil, nil, nil)
				lines := make([]outLine, depth)
				for i := range lines {
					lines[i] = outLine{b: line, lane: LaneEvents, queued: now}
					if _, err := lw.enqueue(&lines[i]); err != nil {
						b.Fatal(err)
					}
				}
				var done []*outLine
				for len(lw.lanes[LaneEvents].lines) != 0 {
					batch, done = lw.fillLocked(batch[:0], done[:0], now)
				}
				if lw.seq != uint64(depth) {
					b.Fatal(lw.seq)
				}
			}
		})
	}
}

// Time the query alone after a read containing short events. The complete decoder
// and physical read costs are measured independently by BenchmarkServeLines.
func BenchmarkLineAheadActivity(b *testing.B) {
	wire, _ := smallEvents(128)
	lr := newLineReader(bytes.NewReader(wire), 1<<20)
	if !lr.Scan() || lr.aheadActivity() {
		b.Fatal("unexpected event activity")
	}
	b.ReportAllocs()
	for b.Loop() {
		if lr.aheadActivity() {
			b.Fatal("unexpected event activity")
		}
	}
}

func BenchmarkCreditACKDrain(b *testing.B) {
	now := time.Now()
	for b.Loop() {
		w := newCreditWindow()
		for seq := uint64(1); seq <= maxSentEntries; seq++ {
			w.wrote(seq, 1, now, false)
		}
		for seq := uint64(1); seq <= maxSentEntries; seq++ {
			w.acked(seq, 0, now)
		}
	}
}

// Reclassify a physical read the same way Scan does on refill. Gaps and
// fragments use the scratch index, while short whole events need no entries.
func BenchmarkFrameAheadClassification(b *testing.B) {
	line := []byte(`{"event":"e","params":{"n":1}}`)
	for _, fragmented := range []bool{false, true} {
		b.Run(fmt.Sprintf("fragmented=%t", fragmented), func(b *testing.B) {
			fr := newFrameReader(nil, 1<<20)
			var wire []byte
			for n := range 512 {
				if fragmented {
					wire = append(wire, oneFrame(LaneEvents, uint16(n), false, uint64(2*n+1), line[:len(line)-2])...)
					wire = append(wire, oneFrame(LaneEvents, uint16(n), true, uint64(2*n+2), line[len(line)-2:])...)
				} else {
					wire = append(wire, oneFrame(LaneEvents, uint16(n), true, uint64(n+1), line)...)
				}
			}
			fr.end = copy(fr.buf, wire)
			fr.scan(false)
			b.ReportAllocs()
			for b.Loop() {
				fr.scan(false)
			}
		})
	}
}
