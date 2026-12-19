package netshape

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func testPipe(t *testing.T, ab, ba Config) (net.Conn, net.Conn) {
	t.Helper()
	a, b := Pipe(ab, ba)
	t.Cleanup(func() { a.Close(); b.Close() })
	return a, b
}

func readFull(t *testing.T, r io.Reader, b []byte) {
	t.Helper()
	if _, err := io.ReadFull(r, b); err != nil {
		t.Fatal(err)
	}
}

func writeBytes(t *testing.T, w io.Writer, b []byte) {
	t.Helper()
	if n, err := w.Write(b); err != nil || n != len(b) {
		t.Fatalf("wrote %d of %d bytes: %v", n, len(b), err)
	}
}

// The bytes come through at the rate, slow or fast.
func TestThroughputIsTheRate(t *testing.T) {
	for _, c := range []struct {
		name string
		rate float64
		size int
	}{
		{"30KBps", 30_000, 45_000},
		{"10MBps", 10_000_000, 10_000_000},
	} {
		t.Run(c.name, func(t *testing.T) {
			delay := 20 * time.Millisecond
			a, b := testPipe(t, Config{Rate: c.rate, Delay: delay}, Config{})
			data := make([]byte, c.size)
			start := time.Now()
			go func() {
				for off := 0; off < len(data); off += 8 << 10 {
					if _, err := a.Write(data[off:min(len(data), off+8<<10)]); err != nil {
						return
					}
				}
			}()
			buf := make([]byte, 64<<10)
			for got := 0; got < c.size; {
				n, err := b.Read(buf)
				if err != nil {
					t.Fatalf("read after %d bytes: %v", got, err)
				}
				got += n
			}
			took := time.Since(start) - delay
			rate := float64(c.size) / took.Seconds()
			// Allow scheduler lag on fast links while checking the configured slow rate in both directions.
			if rate > c.rate*1.15 || c.rate < 1_000_000 && rate < c.rate*0.85 {
				t.Fatalf("%d bytes in %s: %.0f bytes a second, want %.0f ±15%%", c.size, took, rate, c.rate)
			}
			if rate < c.rate/4 {
				t.Fatalf("%d bytes in %s: %.0f bytes a second, want about %.0f", c.size, took, rate, c.rate)
			}
		})
	}
}

// A small write on an idle link is read the delay later, each direction its own.
func TestLatencyIsTheDelay(t *testing.T) {
	a, b := testPipe(t, Config{Rate: 30_000, Delay: 100 * time.Millisecond}, Config{Rate: 30_000, Delay: 30 * time.Millisecond})
	for _, c := range []struct {
		from, to net.Conn
		delay    time.Duration
	}{{a, b, 100 * time.Millisecond}, {b, a, 30 * time.Millisecond}, {a, b, 100 * time.Millisecond}} {
		start := time.Now()
		if _, err := c.from.Write([]byte("0123456789abcdef")); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 16)
		readFull(t, c.to, buf)
		if took := time.Since(start); took < c.delay || took > c.delay+40*time.Millisecond { // timers on a busy machine
			t.Fatalf("16 bytes took %s, want %s", took, c.delay)
		}
	}
}

// Backpressure bounds queued, in-flight and unread bytes until the reader resumes.
func TestWriteBlocksWhenTheQueueIsFull(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const queue = 16 << 10
		a, b := Pipe(Config{Rate: 1_000_000, Delay: 10 * time.Millisecond, Queue: queue}, Config{})
		var written atomic.Int64
		done := make(chan error, 1)
		go func() {
			piece := make([]byte, 1<<10)
			for {
				n, err := a.Write(piece)
				written.Add(int64(n))
				if err != nil {
					done <- err
					return
				}
			}
		}()
		time.Sleep(time.Second) // sleep-ok: synctest's fake clock, no real wait
		synctest.Wait()
		stalled := written.Load()
		time.Sleep(time.Second) // sleep-ok: synctest's fake clock, no real wait
		synctest.Wait()
		// The queue and the reader's share, what is on the way (rate × delay) and a piece: well under 64 KiB.
		if now := written.Load(); now != stalled || stalled < 2*queue || stalled > 64<<10 {
			t.Fatalf("wrote %d then %d bytes with nobody reading, want a stop between %d and %d", stalled, now, 2*queue, 64<<10)
		}
		readFull(t, b, make([]byte, 32<<10))
		synctest.Wait()
		if written.Load() == stalled {
			t.Fatal("reading did not let the writer go on")
		}
		a.Close()
		b.Close()
		if err := <-done; !errors.Is(err, net.ErrClosed) {
			t.Fatalf("blocked write ended with %v, want net.ErrClosed", err)
		}
	})
}

// Writers at the same time each get their bytes through whole and in order, mixed only between writes.
func TestConcurrentWritersKeepOrderAndContent(t *testing.T) {
	a, b := testPipe(t, Config{Rate: 5_000_000, Delay: 5 * time.Millisecond, Queue: 8 << 10}, Config{})
	const writers, frames = 4, 40
	sent := make([][][]byte, writers)
	for w := range writers {
		rng := rand.New(rand.NewPCG(uint64(w), 7))
		for range frames {
			p := make([]byte, 1+rng.IntN(20_000))
			for i := range p {
				p[i] = byte(rng.Uint32())
			}
			sent[w] = append(sent[w], p)
		}
	}
	var wg sync.WaitGroup
	for w := range writers {
		wg.Go(func() {
			for i, p := range sent[w] {
				frame := make([]byte, 9, 9+len(p))
				frame[0] = byte(w)
				binary.BigEndian.PutUint32(frame[1:], uint32(i))
				binary.BigEndian.PutUint32(frame[5:], uint32(len(p)))
				if _, err := a.Write(append(frame, p...)); err != nil {
					t.Errorf("writer %d: %v", w, err)
					return
				}
			}
		})
	}
	next := make([]int, writers)
	for range writers * frames {
		var head [9]byte
		readFull(t, b, head[:])
		w, i, n := int(head[0]), int(binary.BigEndian.Uint32(head[1:])), int(binary.BigEndian.Uint32(head[5:]))
		if w >= writers || i != next[w] || n != len(sent[w][i]) {
			t.Fatalf("frame from writer %d #%d of %d bytes, want #%d", w, i, n, next[w])
		}
		p := make([]byte, n)
		readFull(t, b, p)
		if !bytes.Equal(p, sent[w][i]) {
			t.Fatalf("frame from writer %d #%d changed on the way", w, i)
		}
		next[w]++
	}
	wg.Wait()
}

func TestClose(t *testing.T) {
	cfg := Config{Rate: 30_000, Delay: 50 * time.Millisecond}

	t.Run("delivers what was written, then EOF", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			a, b := Pipe(cfg, cfg)
			defer b.Close()
			writeBytes(t, a, []byte("hello"))
			if err := a.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := a.Write([]byte("more")); !errors.Is(err, net.ErrClosed) {
				t.Fatalf("write after Close: %v, want net.ErrClosed", err)
			}
			if _, err := a.Read(make([]byte, 1)); !errors.Is(err, net.ErrClosed) {
				t.Fatalf("read after Close: %v, want net.ErrClosed", err)
			}
			if err := a.Close(); !errors.Is(err, net.ErrClosed) {
				t.Fatalf("second Close: %v, want net.ErrClosed", err)
			}
			start := time.Now()
			got, err := io.ReadAll(b)
			if err != nil || string(got) != "hello" || time.Since(start) < cfg.Delay {
				t.Fatalf("read %q, %v after %s; want hello, EOF after the delay", got, err, time.Since(start))
			}
			if _, err := b.Write([]byte("x")); !errors.Is(err, io.ErrClosedPipe) {
				t.Fatalf("write to a closed end: %v, want io.ErrClosedPipe", err)
			}
		})
	})

	t.Run("ends a blocked read", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			a, b := Pipe(cfg, cfg)
			defer a.Close()
			got := make(chan error, 1)
			go func() {
				_, err := b.Read(make([]byte, 10))
				got <- err
			}()
			synctest.Wait()
			b.Close()
			if err := <-got; !errors.Is(err, net.ErrClosed) {
				t.Fatalf("read ended with %v, want net.ErrClosed", err)
			}
		})
	})

	for _, end := range []string{"writer", "reader"} {
		t.Run("ends a blocked write when the "+end+" closes", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, b := Pipe(Config{Rate: 1_000, Queue: 1 << 10}, cfg)
				got := make(chan error, 1)
				go func() {
					_, err := a.Write(make([]byte, 1<<20))
					got <- err
				}()
				synctest.Wait()
				want := net.ErrClosed
				if end == "writer" {
					a.Close()
					defer b.Close()
				} else {
					b.Close()
					defer a.Close()
					want = io.ErrClosedPipe
				}
				if err := <-got; !errors.Is(err, want) {
					t.Fatalf("write ended with %v, want %v", err, want)
				}
			})
		})
	}

	t.Run("deadlines", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			a, b := testPipe(t, Config{Rate: 1_000, Queue: 1 << 10}, cfg)
			start := time.Now()
			b.SetReadDeadline(start.Add(50 * time.Millisecond))
			if _, err := b.Read(make([]byte, 1)); !errors.Is(err, os.ErrDeadlineExceeded) || time.Since(start) != 50*time.Millisecond {
				t.Fatalf("read with a deadline: %v after %s", err, time.Since(start))
			}
			a.SetWriteDeadline(time.Now().Add(50 * time.Millisecond))
			// The queue, then what the bottleneck sent in 50 ms.
			if n, err := a.Write(make([]byte, 1<<20)); !errors.Is(err, os.ErrDeadlineExceeded) || n < 1<<10 || n > 1<<10+100 {
				t.Fatalf("write with a deadline: %d bytes, %v", n, err)
			}
		})
	})
}

// The synctest bubble checks that closing both ends releases every worker.
func TestCloseStopsTheGoroutines(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for range 10 {
			a, b := Pipe(Config{Rate: 1_000_000, Delay: time.Millisecond}, Config{Delay: time.Millisecond})
			go a.Write(make([]byte, 1<<20)) // left blocked: nobody reads b
			writeBytes(t, b, []byte("x"))
			if _, err := a.Read(make([]byte, 1)); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			a.Close()
			b.Close()
		}
	})
}

func TestNonFiniteRateEnforcesMaxFlightAndSingleSegment(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, _ := testPipe(t, Config{Rate: math.NaN(), Delay: 100 * time.Millisecond, Queue: 1 << 20}, Config{})

		done := make(chan struct{})
		go func() {
			defer close(done)
			chunk := make([]byte, 1<<20)
			for range 20 {
				if _, err := a.Write(chunk); err != nil {
					return
				}
			}
		}()
		synctest.Wait()

		out := a.(*conn).out
		out.mu.Lock()
		flight := out.flight
		out.mu.Unlock()
		if flight > maxFlight {
			_ = a.Close()
			<-done
			t.Fatalf("NaN Rate bypassed maxFlight: flight=%d, max=%d", flight, maxFlight)
		}
		_ = a.Close()
		<-done

		ia, _ := testPipe(t, Config{Rate: math.Inf(1), Delay: 50 * time.Millisecond}, Config{})
		writeBytes(t, ia, make([]byte, 8<<10))
		synctest.Wait()
		iout := ia.(*conn).out
		iout.mu.Lock()
		segs := len(iout.transit)
		iout.mu.Unlock()
		if segs != 1 {
			t.Fatalf("+Inf Rate split 8 KiB write into %d segments, want 1", segs)
		}
	})
}

func TestRateZeroMaxFlightCapPerSegment(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const extra = 1 << 20
		a, b := testPipe(t, Config{Delay: 100 * time.Millisecond, Queue: maxFlight + extra}, Config{})

		payload := make([]byte, maxFlight+extra)
		writeBytes(t, a, payload)
		synctest.Wait()

		out := a.(*conn).out
		out.mu.Lock()
		flight := out.flight
		queued := len(out.queue)
		out.mu.Unlock()
		if flight > maxFlight {
			t.Fatalf("in-flight bytes = %d, exceeds maxFlight %d", flight, maxFlight)
		}
		if flight != maxFlight || queued != extra {
			t.Fatalf("flight=%d queued=%d, want %d and %d", flight, queued, maxFlight, extra)
		}

		got := make([]byte, len(payload))
		readFull(t, b, got)
	})
}

func TestNegativeDelayClampedToZero(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := testPipe(t, Config{Rate: 10, Delay: -500 * time.Millisecond}, Config{})

		start := time.Now()
		writeBytes(t, a, []byte("0123456789"))
		buf := make([]byte, 10)
		readFull(t, b, buf)
		if got := time.Since(start); got < time.Second {
			t.Fatalf("10 bytes at 10 B/s with negative Delay arrived in %s, want >= 1s", got)
		}
	})
}
