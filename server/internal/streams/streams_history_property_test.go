package streams

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"net"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/rpc"
)

func streamRandom(seed uint64) *rand.Rand { return rand.New(rand.NewPCG(seed, 0x4e45542d41554431)) }

func TestStreamsHistory(t *testing.T) {
	t.Run("STREAMS-UNKNOWN-CLOSE", historyUnknown)      // #2851, cead00841d9f; M06
	t.Run("STREAMS-IDENTITY", historyIdentity)          // #20289, 8eea04098f78
	t.Run("STREAMS-CREDITS", historyCredits)            // #14186, 3bfe044f0d0b
	t.Run("STREAMS-EMPTY-FRAME", historyEmpty)          // #14186, 3bfe044f0d0b
	t.Run("STREAMS-PRESTART-EOF", historyEarlyEOF)      // #20289, 8eea04098f78
	t.Run("STREAMS-ABORT-NONBLOCKING", historyOverflow) // #14186, 3bfe044f0d0b
	t.Run("STREAMS-ABORT-QUEUE", historyAbortQueue)     // #20289, 8eea04098f78
	t.Run("STREAMS-RETENTION", historyRetention)        // #6454, 4085414581d1
	t.Run("STREAMS-HALF-CLOSE", historyHalfClose)       // #10935, e7a4e101df3f
}

func inject(m *Mux, event string, msg any) {
	raw, err := json.Marshal(msg)
	if err != nil {
		panic(err)
	}
	m.Event(event, raw)
}

func historyUnknown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := streamRandom(0x69ea3eb70dea9b7e)
		for trace := range 128 {
			replies := make(map[string]int)
			m := New(func(event string, p any) error {
				v := p.(dataMsg)
				if event == EventClose && v.Err == "streams: no such stream" {
					replies[v.ID]++
				}
				return nil
			})
			type sighting struct {
				closed bool
				at     time.Time
			}
			seen := make(map[string]sighting)
			want := make(map[string]int)
			for step := range 24 {
				id := []string{"a", "b", "c", ""}[r.IntN(4)]
				op := r.IntN(6)
				if step < 3 {
					id = "a"
					op = []int{1, 4, 4}[step]
				}
				now := time.Now()
				switch op {
				case 4:
					g, ok := seen[id]
					refuse := id == "" || ok && g.closed && now.Sub(g.at) < goneFor
					if err := m.Open(id); (err != nil) != refuse {
						t.Fatalf("trace %d step %d: Open(%q) = %v, want refused %v", trace, step, id, err, refuse)
					}
					if !refuse {
						delete(seen, id)
						m.Abort(id, nil)
					}
				case 5:
					elapse([]time.Duration{goneFor - 1, 1, goneFor}[r.IntN(3)])
				default:
					event := []string{EventData, EventClose, EventEOF, EventAck}[op]
					inject(m, event, dataMsg{ID: id, Data: []byte("x"), N: 1})
					if id != "" && event != EventAck {
						for key, g := range seen {
							if now.Sub(g.at) >= goneFor {
								delete(seen, key)
							}
						}
						g, ok := seen[id]
						if !ok || event == EventClose && !g.closed {
							seen[id] = sighting{event == EventClose, now}
						}
						if !ok && event != EventClose {
							want[id]++
						}
					}
				}
				synctest.Wait()
				if len(seen) != len(m.gone) || want[id] != replies[id] {
					t.Fatalf("trace %d step %d: remembered %d/%d, replies %v/%v", trace, step, len(m.gone), len(seen), replies, want)
				}
			}
			m.CloseAll()
			if len(m.gone) != 0 {
				t.Fatal("closed mux retained tombstones")
			}
		}
		// The live records turn over in insertion order even on an identical clock tick.
		m := New(nil)
		for i := range maxGone + 3 {
			inject(m, EventClose, dataMsg{ID: strconv.Itoa(i)})
		}
		for i := range maxGone + 3 {
			if err := m.Open(strconv.Itoa(i)); (err != nil) != (i >= 3) {
				t.Fatalf("capacity victim %d: %v", i, err)
			}
		}
	})
}

func historyIdentity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := streamRandom(0xf98e496101a9e73e)
		for trace := range 128 {
			m := New(func(string, any) error { return nil })
			live := make(map[string]*recordHalfConn)
			closed := false
			for step := range 16 {
				id := []string{"", "a", "b", "c"}[r.IntN(4)]
				op := r.IntN(5)
				if step == 0 {
					op, id = 0, ""
				}
				switch op {
				case 0, 1:
					_, dup := live[id]
					fail := id == "" || closed || dup
					if err := m.Open(id); (err != nil) != fail {
						t.Fatalf("trace %d step %d: Open(%q) = %v", trace, step, id, err)
					}
					if !fail {
						live[id] = nil
					}
				case 2:
					c := newRecordHalfConn()
					prior, ok := live[id]
					m.Start(id, c)
					if ok && prior == nil {
						live[id] = c
					} else if c.closes != 1 {
						t.Fatal("rejected backend still open")
					}
				case 3:
					m.Abort(id, nil)
					if c := live[id]; c != nil && c.closes != 1 {
						t.Fatal("aborted backend still open")
					}
					delete(live, id)
				case 4:
					m.CloseAll()
					for _, c := range live {
						if c != nil && c.closes != 1 {
							t.Fatal("CloseAll left a backend open")
						}
					}
					clear(live)
					closed = true
				}
				if m.Len() != len(live) {
					t.Fatalf("trace %d step %d: live %d/%d", trace, step, m.Len(), len(live))
				}
			}
			m.CloseAll()
			synctest.Wait()
		}
	})
}

func historyCredits(t *testing.T) {
	r := streamRandom(0x360951cd095b14ee)
	for trace := range 128 {
		m := New(nil)
		if err := m.Open("s"); err != nil {
			t.Fatal(err)
		}
		s := m.lookup("s")
		want := 0
		for step := range 24 {
			if step > 0 && r.IntN(3) == 0 {
				n := min(1+r.IntN(chunk), window-want)
				want += n
				s.inflight += n // the reader reserved this chunk before dispatch
			}
			n := []int{-1, 0, want - 1, want, want + 1, r.IntN(window + 1)}[r.IntN(6)]
			if step == 0 {
				n = -1
			}
			inject(m, EventAck, dataMsg{ID: "s", N: n})
			if n > 0 {
				want -= min(want, n)
			}
			if s.inflight != want {
				t.Fatalf("trace %d step %d: ack %d, outstanding %d/%d", trace, step, n, s.inflight, want)
			}
		}
	}
	// Exercise the same accounting through a sender actually waiting at the window.
	synctest.Test(t, func(t *testing.T) {
		var parts []any
		m := New(func(ev string, p any) error {
			if ev == EventData {
				parts = append(parts, p)
			}
			return nil
		})
		defer m.CloseAll()
		_ = m.Open("s")
		payload := make([]byte, window+2*chunk+123)
		for i := range payload {
			payload[i] = byte(i / chunk)
		}
		c := newRecordHalfConn()
		c.source = bytes.NewReader(payload)
		m.StartHalfClose("s", c, false)
		synctest.Wait()
		if len(parts) != window/chunk {
			t.Fatalf("sender initially dispatched %d chunks", len(parts))
		}
		for _, n := range []int{-1, 0, chunk - 1} {
			inject(m, EventAck, dataMsg{ID: "s", N: n})
			synctest.Wait()
		}
		if len(parts) != window/chunk {
			t.Fatal("sender used unearned credit")
		}
		inject(m, EventAck, dataMsg{ID: "s", N: 1})
		synctest.Wait()
		if len(parts) != window/chunk+1 {
			t.Fatal("sender did not use returned credit")
		}
		inject(m, EventAck, dataMsg{ID: "s", N: window})
		synctest.Wait()
		var got []byte
		for _, p := range parts {
			raw, err := json.Marshal(p)
			var msg dataMsg
			if err != nil || json.Unmarshal(raw, &msg) != nil {
				t.Fatalf("retained data: %s, %v", raw, err)
			}
			got = append(got, msg.Data...)
		}
		if !bytes.Equal(got, payload) {
			t.Fatal("retained callback payloads changed or were lost")
		}
	})
}

func historyEmpty(t *testing.T) {
	r := streamRandom(0x6b7e757feb45c34a)
	for trace := range 128 {
		m := New(nil)
		_ = m.Open("s")
		var want [][]byte
		n := 0
		for step := range 20 {
			p := []byte{byte(step + 1)}
			if step < 2 || r.IntN(3) != 0 {
				if step%2 == 0 {
					m.Event(EventData, []byte(`{"id":"s","data":""}`))
				} else {
					inject(m, EventData, dataMsg{ID: "s"})
				}
			} else {
				inject(m, EventData, dataMsg{ID: "s", Data: p})
				want = append(want, p)
				n += len(p)
			}
			s := m.lookup("s")
			if s.queue.count != len(want) || s.queued != n {
				t.Fatalf("trace %d step %d: empty frame occupied the queue", trace, step)
			}
		}
		s := m.lookup("s")
		for _, p := range want {
			if !bytes.Equal(s.queue.pop(), p) {
				t.Fatal("data displaced by an empty frame")
			}
		}
		m.CloseAll()
	}
}

func historyEarlyEOF(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := streamRandom(0x4cdb277502c1e116)
		for trace := range 128 {
			var reverse []byte
			var fins int
			m := New(func(e string, p any) error {
				switch e {
				case EventData:
					reverse = append(reverse, p.(dataMsg).Data...)
				case EventEOF:
					fins++
				}
				return nil
			})
			_ = m.Open("s")
			var want []byte
			prefix := r.IntN(10)
			if trace == 0 {
				prefix = 0
			}
			for i := range prefix {
				b := bytes.Repeat([]byte{byte(i)}, 1+r.IntN(8))
				inject(m, EventData, dataMsg{ID: "s", Data: b})
				want = append(want, b...)
			}
			inject(m, EventEOF, dataMsg{ID: "s"})
			for range 1 + r.IntN(8) {
				inject(m, EventData, dataMsg{ID: "s", Data: []byte("late")})
			}
			c := newRecordHalfConn()
			reply := []byte{byte(trace), 2, 3}
			c.source = bytes.NewReader(reply)
			m.StartHalfClose("s", c, false)
			synctest.Wait()
			if !bytes.Equal(c.buf.Bytes(), want) || !bytes.Equal(reverse, reply) || c.fins != 1 || c.closes != 1 || fins != 1 || m.Len() != 0 {
				t.Fatalf("trace %d: delivered %x, reverse %x, FIN %d/%d closes %d live %d", trace, c.buf.Bytes(), reverse, c.fins, fins, c.closes, m.Len())
			}
		}
	})
}

func historyOverflow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := streamRandom(0x78e87bf515d3ac1d)
		full := make([]byte, window)
		for trace := range 128 {
			gate := make(chan struct{})
			var closes []dataMsg
			m := New(func(event string, p any) error {
				if event == EventClose {
					<-gate
					closes = append(closes, p.(dataMsg))
				}
				return nil
			})
			_ = m.Open("s")
			_ = m.Open("other")
			s := m.lookup("s")
			n := window - r.IntN(64)
			if trace == 0 {
				n = window
			}
			// Start from a reachable full or nearly full FIFO without re-encoding half a MiB each trial.
			s.queue.push(full[:n])
			s.queued = n
			done := make(chan struct{})
			go func() {
				inject(m, EventData, dataMsg{ID: "s", Data: make([]byte, window-n+1)})
				inject(m, EventData, dataMsg{ID: "other", Data: []byte("ok")})
				close(done)
			}()
			synctest.Wait()
			select {
			case <-done:
			default:
				close(gate)
				t.Fatal("a blocked close stopped unrelated event dispatch")
			}
			if m.Len() != 1 || m.lookup("other").queued != 2 || s.queued != 0 || s.queue.count != 0 {
				close(gate)
				t.Fatal("overflow leaked bytes or blocked the other stream")
			}
			close(gate)
			synctest.Wait()
			if len(closes) != 1 || closes[0].Abort || closes[0].ID != "s" || closes[0].Err != "streams: window exceeded" {
				t.Fatalf("trace %d: overflow notifications %+v", trace, closes)
			}
			m.CloseAll()
		}
	})
}

func historyAbortQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := streamRandom(0x05dbabb90b8df022)
		for trace := range 128 {
			var notifications []dataMsg
			m := New(func(e string, p any) error {
				if e == EventClose {
					notifications = append(notifications, p.(dataMsg))
				}
				return nil
			})
			_ = m.Open("s")
			s := m.lookup("s")
			c := newRecordHalfConn()
			var all []byte
			for j := range 2 + r.IntN(10) {
				b := []byte{byte(j + 1)}
				all = append(all, b...)
				inject(m, EventData, dataMsg{ID: "s", Data: b})
			}
			early := trace == 0 || r.IntN(2) == 0
			mode := r.IntN(3) // local abort, peer abort or peer graceful close
			if trace == 0 {
				mode = 0
			}
			gate := make(chan struct{})
			c.write = func(b []byte) (int, error) { <-gate; return c.buf.Write(b) }
			half := trace%2 == 1
			start := func() {
				if half {
					m.StartHalfClose("s", c, false)
				} else {
					m.Start("s", c)
				}
			}
			if !early {
				start()
				synctest.Wait()
			} // one chunk belongs to the writer
			if mode == 0 {
				m.Abort("s", io.ErrClosedPipe)
			} else {
				inject(m, EventClose, dataMsg{ID: "s", Abort: mode == 1})
			}
			if early {
				start()
			}
			close(gate)
			synctest.Wait()
			want := all
			if mode < 2 {
				if early {
					want = nil
				} else {
					want = all[:1]
				}
			}
			if !bytes.Equal(c.buf.Bytes(), want) || s.queue.count != 0 || s.queued != 0 || c.closes != 1 || m.Len() != 0 {
				t.Fatalf("trace %d early=%t mode=%d: delivered %x/%x, queued %d, closed %d", trace, early, mode, c.buf.Bytes(), want, s.queued, c.closes)
			}
			if mode == 0 && (len(notifications) != 1 || notifications[0].Abort != (half && !early)) {
				t.Fatalf("local abort before/after attach: %+v", notifications)
			}
		}
	})
}

func historyRetention(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := streamRandom(0x09187f0c77a8929a)
		for trace := range 128 {
			m := New(func(string, any) error { return nil })
			_ = m.Open("s")
			s := m.lookup("s")
			var want [][]byte
			for i := range 2 + r.IntN(16) {
				n := 1 + r.IntN(1024)
				if trace == 0 && i < 2 {
					n = chunk
				}
				b := bytes.Repeat([]byte{byte(i + 1)}, n)
				want = append(want, b)
				inject(m, EventData, dataMsg{ID: "s", Data: b})
			}
			from, to := net.Pipe()
			m.Start("s", to)
			for i, p := range want {
				b := make([]byte, len(p))
				if _, err := io.ReadFull(from, b); err != nil || !bytes.Equal(b, p) {
					t.Fatalf("trace %d: chunk %d differs", trace, i)
				}
				synctest.Wait()
				handed := min(i+2, len(want)) // the next chunk may already belong to a blocked Write
				for j := range s.queue.slots {
					slot := s.queue.slots[(s.queue.head+j)%len(s.queue.slots)]
					if j >= s.queue.count {
						if slot != nil {
							t.Fatalf("trace %d: consumed slot %d still reachable", trace, j)
						}
					} else if !bytes.Equal(slot, want[handed+j]) {
						t.Fatal("live FIFO lost a chunk")
					}
				}
				if s.queue.count != len(want)-handed {
					t.Fatal("unexpected live descriptor count")
				}
			}
			m.CloseAll()
			from.Close()
			synctest.Wait()
		}
	})
}

type observedTCP struct {
	*net.TCPConn
	closed chan struct{}
	fins   int
}

func (c *observedTCP) CloseWrite() error { c.fins++; return c.TCPConn.CloseWrite() }
func (c *observedTCP) Close() error      { err := c.TCPConn.Close(); close(c.closed); return err }

func historyHalfClose(t *testing.T) {
	r := streamRandom(0xb52d3169dcc12a66)
	for trace := range 128 {
		left, leftBridge := tcpPair(t)
		rightBridge, right := tcpPair(t)
		a := &observedTCP{TCPConn: leftBridge, closed: make(chan struct{})}
		b := &observedTCP{TCPConn: rightBridge, closed: make(chan struct{})}
		var m, z *Mux
		fin := make(chan struct{}, 1)
		m = New(func(e string, p any) error {
			inject(z, e, p)
			if e == EventEOF {
				fin <- struct{}{}
			}
			return nil
		})
		z = New(func(e string, p any) error { inject(m, e, p); return nil })
		_ = m.Open("s")
		_ = z.Open("s")
		request := bytes.Repeat([]byte{byte(1 + trace)}, 1+r.IntN(1024))
		reply := bytes.Repeat([]byte("r"), 1+r.IntN(1024))
		m.StartHalfClose("s", a, false)
		delayed := r.IntN(2) == 0
		if !delayed {
			z.StartHalfClose("s", b, true)
		}
		if _, err := left.Write(request); err != nil {
			t.Fatal(err)
		}
		if err := left.CloseWrite(); err != nil {
			t.Fatal(err)
		}
		if delayed {
			select {
			case <-fin:
			case <-time.After(2 * time.Second):
				t.Fatal("directional EOF did not reach the reserved stream")
			}
			z.StartHalfClose("s", b, true)
		}
		got, err := io.ReadAll(right)
		if err != nil || !bytes.Equal(got, request) || m.Len() != 1 || z.Len() != 1 {
			t.Fatalf("trace %d: first FIN lost data or closed the reply", trace)
		}
		_, err = right.Write(reply)
		if err != nil {
			t.Fatal(err)
		}
		if err := right.CloseWrite(); err != nil {
			t.Fatal(err)
		}
		got, err = io.ReadAll(left)
		if err != nil || !bytes.Equal(got, reply) {
			t.Fatalf("trace %d: reply %x: %v", trace, got, err)
		}
		for _, endpoint := range []*observedTCP{a, b} {
			select {
			case <-endpoint.closed:
			case <-time.After(2 * time.Second):
				t.Fatal("finished stream kept its socket")
			}
			if endpoint.fins != 1 {
				t.Fatalf("trace %d: %d FINs", trace, endpoint.fins)
			}
		}
		if m.Len() != 0 || z.Len() != 0 {
			t.Fatal("finished TCP streams still registered")
		}
		left.Close()
		right.Close()
	}
}

func TestCoalescedCredit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		credits := make(chan int, 64)
		m := New(func(e string, p any) error {
			if e == EventAck {
				credits <- p.(dataMsg).N
			}
			return nil
		})
		check := func(want int) {
			t.Helper()
			select {
			case got := <-credits:
				if got != want || len(credits) != 0 {
					t.Fatalf("credit %d, want %d with no duplicates", got, want)
				}
			default:
				t.Fatalf("missing credit %d", want)
			}
		}
		_ = m.Open("s")
		from, to := net.Pipe()
		defer from.Close()
		defer m.CloseAll()
		for range 64 {
			inject(m, EventData, dataMsg{ID: "s", Data: []byte("x")})
		}
		m.Start("s", to)
		if _, err := io.ReadFull(from, make([]byte, 1)); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if len(credits) != 0 {
			t.Fatalf("first tiny queued write sent an ACK for %d", <-credits)
		}
		elapse(creditDelay)
		check(1)
		if _, err := io.ReadFull(from, make([]byte, 63)); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		check(63)
		inject(m, EventData, dataMsg{ID: "s", Data: []byte("last")})
		if _, err := io.ReadFull(from, make([]byte, 4)); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		check(4)
	})
}

func TestStreamDeliveryFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, short := range []bool{false, true} {
			for _, ackArrives := range []bool{false, true} {
				var a, z *Mux
				acks, closes := 0, 0
				a = New(func(e string, p any) error {
					if e == EventAck {
						acks++
						if ackArrives {
							inject(z, e, p)
						}
						return errors.New("ACK delivery uncertain")
					}
					if e == EventClose {
						closes++
					}
					inject(z, e, p)
					return nil
				})
				z = New(func(e string, p any) error { inject(a, e, p); return nil })
				_ = a.Open("s")
				_ = z.Open("s")
				remote := newRecordHalfConn()
				z.StartHalfClose("s", remote, false)
				local := newRecordHalfConn()
				if short {
					local.write = func(p []byte) (int, error) { return len(p) - 1, nil }
				}
				inject(a, EventData, dataMsg{ID: "s", Data: []byte("abc")})
				a.StartHalfClose("s", local, false)
				synctest.Wait()
				if a.Len() != 0 || z.Len() != 0 || local.closes != 1 || remote.closes != 1 || closes != 1 || short && acks != 0 || !short && acks != 1 {
					t.Fatalf("short=%t ACK arrived=%t: ACKs %d closes %d; local/remote still open %d/%d", short, ackArrives, acks, closes, a.Len(), z.Len())
				}
			}
		}
	})
}

type refuseFirstWrite struct {
	bytes.Buffer
	refused bool
}

func (w *refuseFirstWrite) Write(p []byte) (int, error) {
	if !w.refused {
		w.refused = true
		return 0, rpc.NotSent(io.ErrNoProgress)
	}
	return w.Buffer.Write(p)
}

func TestStreamRetriesUnsentCredit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var wire refuseFirstWrite
		peer := rpc.New("sender", &wire)
		refused, cancel := context.WithCancel(t.Context())
		cancel()
		attempts := make(chan int, 4)
		first := true
		m, s := openTestStream(t, func(event string, p any) error {
			if event == EventAck {
				attempts <- p.(dataMsg).N
				if first {
					first = false
					return peer.NotifyContext(refused, event, p)
				}
			}
			return peer.Notify(event, p)
		})
		defer m.CloseAll()
		c := newRecordHalfConn()
		m.StartHalfClose(s.id, c, false)
		for _, part := range []string{"a", "bc"} {
			inject(m, EventData, dataMsg{ID: s.id, Data: []byte(part)})
			synctest.Wait()
		}
		if len(attempts) != 1 || <-attempts != 1 {
			t.Fatal("expected one attempt for the first byte before the retry deadline")
		}
		elapse(creditDelay)
		elapse(2*creditDelay - 1)
		if len(attempts) != 1 || <-attempts != 3 {
			t.Fatal("expected one retry for all three delivered bytes")
		}
		elapse(1)
		var ack struct {
			Event  string
			Params dataMsg
		}
		if err := json.Unmarshal(wire.Bytes(), &ack); err != nil || ack.Event != EventAck || ack.Params.N != 3 ||
			ack.Params.ID != s.id || c.buf.String() != "abc" || m.Len() != 1 {
			t.Fatalf("delivery %q, wire %q, live %d: %v", c.buf.Bytes(), wire.Bytes(), m.Len(), err)
		}
	})
}

func TestLegacyStreamReadErrorDrainsAcceptedBytes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sender *Mux
		receiver, s := openTestStream(t, func(e string, p any) error { inject(sender, e, p); return nil })
		var ended dataMsg
		sender, _ = openTestStream(t, func(e string, p any) error {
			if e == EventClose {
				ended = p.(dataMsg)
			}
			inject(receiver, e, p)
			return nil
		})
		defer sender.CloseAll()
		defer receiver.CloseAll()
		src, input := io.Pipe()
		c := newRecordHalfConn()
		c.source = src
		client, sink := net.Pipe()
		defer client.Close()
		receiver.Start(s.id, sink)
		sender.Start(s.id, c)
		for _, part := range []string{"prefix", "suffix"} {
			_, err := io.WriteString(input, part)
			requireNoError(t, err)
			synctest.Wait() // the first pipe write stays blocked and the suffix queues behind it
		}
		requireNoError(t, input.CloseWithError(io.ErrUnexpectedEOF))
		synctest.Wait()
		got, err := io.ReadAll(client)
		if err != nil || string(got) != "prefixsuffix" || ended.Abort || ended.Err != io.ErrUnexpectedEOF.Error() {
			t.Fatalf("legacy close %+v delivered %q, %v", ended, got, err)
		}
	})
}

func FuzzStreamWireDecode(f *testing.F) {
	for _, raw := range []string{`{"id":"a","data":"AA=="}`, `{"id":"","data":""}`, `{"id":"a","n":21}`, `{"n":1,"id":"b"}`, `{"id":"a","n":01}`, `{"id":"a","n":9223372036854775808}`, `{"id":"a","data":"\\u0059Q=="}`, `{"ID":"a","id":"b","unused":23}`, "{\"id\":\"s\",\"data\":\"AAAA\n\"}"} {
		f.Add(raw)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		if len(raw) > 2*window {
			t.Skip()
		}
		for _, e := range []string{EventData, EventAck} {
			var got, want dataMsg
			valid := json.Unmarshal([]byte(raw), &want) == nil
			ok := decodeMessage(e, []byte(raw), &got)
			if ok != valid || ok && (got.ID != want.ID || got.N != want.N || got.Abort != want.Abort || got.Err != want.Err || !bytes.Equal(got.Data, want.Data)) {
				t.Fatalf("decoder disagrees with encoding/json for %s %q", e, raw)
			}
		}
	})
}

func TestGracefulPeerCloseDrainsAcrossLocalEOF(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// The peer already retired. Its missing ACK receiver and local EOF must
		// both leave the accepted prefix with the pump that's still writing it.
		m := New(func(string, any) error { return io.ErrClosedPipe })
		_ = m.Open("s")
		first := bytes.Repeat([]byte("a"), window/4)
		inject(m, EventData, dataMsg{ID: "s", Data: first})
		inject(m, EventData, dataMsg{ID: "s", Data: []byte("two")})
		inject(m, EventClose, dataMsg{ID: "s"})
		gate := make(chan struct{})
		c := newRecordHalfConn()
		c.source = bytes.NewReader(nil)
		c.write = func(p []byte) (int, error) { <-gate; return c.buf.Write(p) }
		m.Start("s", c)
		synctest.Wait()
		if c.closes != 0 || m.Len() != 1 {
			close(gate)
			t.Fatal("local EOF closed a draining endpoint")
		}
		close(gate)
		synctest.Wait()
		if got := c.buf.Bytes(); !bytes.Equal(got, append(first, []byte("two")...)) || c.closes != 1 || m.Len() != 0 {
			t.Fatalf("drained %d bytes, closed %d, live %d", len(got), c.closes, m.Len())
		}
	})
}

// The RPC fast path and an arbitrary retaining JSON callback must observe the
// same data, including when a stream ID needs the encoder's escape policy.
func TestStreamDataParamsMatchWire(t *testing.T) {
	r := streamRandom(0x360951cd095b14ee)
	for _, id := range []string{"s", `a"b`, "x\\y", "<&>", "é", "\u2028", "line\nbreak", string([]byte{0xff})} {
		s := stream{id: id, prefix: dataPrefix(id)}
		for _, n := range []int{1, 1023, 1024, chunk - 1, chunk} {
			b := make([]byte, n)
			for i := range b {
				b[i] = byte(r.Uint32())
			}
			want, err := json.Marshal(dataMsg{ID: id, Data: b})
			if err != nil {
				t.Fatal(err)
			}
			p := s.dataParams(b)
			clear(b)
			got, err := json.Marshal(p)
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("ID %q, %d bytes: wire encoding differs", id, n)
			}
		}
	}
}
