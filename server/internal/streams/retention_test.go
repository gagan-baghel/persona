package streams

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"testing"
	"testing/synctest"
)

// An open stream must not keep chunks it already delivered, whether more chunks remain queued or it is idle.
func TestStreamReleasesDeliveredChunks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		acks := make(chan dataMsg, window/chunk)
		m := New(func(event string, params any) error {
			if event == EventAck {
				acks <- params.(dataMsg)
			}
			return nil
		})
		defer m.CloseAll()
		requireNoError(t, m.Open("s1"))
		// Queue a full window before Start: the writer cannot consume the backing array as it grows.
		for i := range window / chunk {
			p, err := json.Marshal(dataMsg{ID: "s1", Data: bytes.Repeat([]byte{byte(i)}, chunk)})
			requireNoError(t, err)
			if !m.Event(EventData, p) {
				t.Fatal("data was not taken")
			}
		}
		s := m.streams["s1"]
		backing := s.queue.slots
		conn, writer := net.Pipe()
		defer conn.Close()
		m.Start("s1", writer)
		read := func(i int) {
			t.Helper()
			got := make([]byte, chunk)
			if _, err := io.ReadFull(conn, got); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, bytes.Repeat([]byte{byte(i)}, chunk)) {
				t.Fatalf("chunk %d differs", i)
			}
		}
		var credited int
		check := func(delivered int) {
			t.Helper()
			// The writer is now blocked on the next pipe write, or waiting for more data after a full drain.
			elapse(creditDelay)
			for len(acks) > 0 {
				ack := <-acks
				if ack.ID != "s1" || ack.N <= 0 || ack.N > window/4 {
					t.Fatalf("invalid delivery acknowledgement: %+v", ack)
				}
				credited += ack.N
			}
			if credited != delivered*chunk {
				t.Fatalf("credited %d after delivering %d", credited, delivered*chunk)
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			for i := range delivered {
				if backing[i] != nil {
					t.Errorf("delivered chunk %d is retained after %d deliveries", i, delivered)
				}
			}
			remaining := window/chunk - delivered
			if remaining > 0 {
				remaining-- // one chunk is in conn.Write rather than the queue
			}
			if s.queue.count != remaining || s.queued != remaining*chunk {
				t.Errorf("queue has %d chunks / %d bytes, want %d chunks", s.queue.count, s.queued, remaining)
			}
			for i := range s.queue.count {
				b := s.queue.slots[(s.queue.head+i)%len(s.queue.slots)]
				if len(b) != chunk {
					t.Errorf("pending chunk %d has %d bytes", i, len(b))
				}
			}
			if s.done || m.Len() != 1 {
				t.Error("the idle stream closed")
			}
		}
		for i := range window / chunk / 2 {
			read(i)
		}
		check(window / chunk / 2)
		for i := window / chunk / 2; i < window/chunk; i++ {
			read(i)
		}
		check(window / chunk)
	})
}

func TestStreamQueueShrinksWhileBusy(t *testing.T) {
	var q chunkQueue
	const burst = 4096
	for i := range burst {
		q.push([]byte{byte(i)})
	}
	for i := range 2 * burst {
		if i >= burst-2 {
			q.push([]byte{byte(i + 2)})
		}
		if b := q.pop(); len(b) != 1 || b[0] != byte(i) {
			t.Fatalf("chunk %d = %v", i, b)
		}
	}
	if q.count != 2 || len(q.slots) > window/chunk {
		t.Fatalf("%d live chunks retain %d slots after burst", q.count, len(q.slots))
	}
}

func TestStreamDataWithTrailingMetadata(t *testing.T) {
	meta := bytes.Repeat([]byte("x"), 64<<10)
	frame := []byte(`{"id":"s","data":"eA==","meta":"` + string(meta) + `"}`)
	var p dataMsg
	if allocs := testing.AllocsPerRun(10, func() {
		if decodePayload(EventData, frame, &p) {
			t.Fatal("extended frame took the canonical decoder")
		}
	}); allocs != 0 {
		t.Fatalf("canonical decoder allocated %.0f times before fallback", allocs)
	}
	if !decodeMessage(EventData, frame, &p) || p.ID != "s" || !bytes.Equal(p.Data, []byte("x")) {
		t.Fatal("extended data frame did not decode")
	}
}
