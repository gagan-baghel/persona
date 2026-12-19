package netshape

import (
	"bytes"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"testing"
	"testing/synctest"
	"time"
)

func historyRand(seed uint64) *rand.Rand {
	return rand.New(rand.NewPCG(seed, 0x4e45542d41554431))
}

// One bounded write can be serialized completely while its reader is parked.
func measuredDelivery(t *testing.T, cfg Config, p []byte, pause time.Duration) time.Duration {
	t.Helper()
	cfg.Queue = len(p)
	a, b := Pipe(cfg, Config{})
	defer a.Close()
	defer b.Close()
	start := time.Now()
	if n, err := a.Write(p); n != len(p) || err != nil {
		t.Fatalf("write %d: %v", n, err)
	}
	synctest.Wait()
	if pause > 0 {
		<-time.After(pause)
	}
	got := make([]byte, len(p))
	if _, err := io.ReadFull(b, got); err != nil || !bytes.Equal(p, got) {
		t.Fatalf("read %x want %x: %v", got, p, err)
	}
	return time.Since(start)
}

func TestNetshapeHistory(t *testing.T) {
	t.Run("NETSHAPE-DELAY", func(t *testing.T) { // #20324
		synctest.Test(t, func(t *testing.T) {
			rng := historyRand(0x867bad7d0d7df514)
			for trial := range 128 {
				p := bytes.Repeat([]byte{byte(trial)}, 1+rng.IntN(24))
				cfg := Config{Rate: float64(1000 * (1 + rng.IntN(5)))}
				if trial == 0 {
					p = p[:1]
				}
				control := measuredDelivery(t, cfg, p, 0)
				cfg.Delay = -time.Duration(1+rng.IntN(1000)) * time.Millisecond
				if got := measuredDelivery(t, cfg, p, 0); got != control {
					t.Fatalf("trial %d delay %v: got %v control %v", trial, cfg.Delay, got, control)
				}
			}
		})
	})
	t.Run("NETSHAPE-FLIGHT", func(t *testing.T) { // #20324, S19
		synctest.Test(t, func(t *testing.T) {
			rng := historyRand(0x78bcdf62c2f8b105)
			for trial := range 128 {
				limit := 2 + rng.IntN(30)
				rate := []float64{0, 100_000, math.MaxFloat64}[trial%3]
				l := newLink(Config{Rate: rate, Delay: time.Hour, Queue: limit + 1}, limit)
				want := make([]byte, limit+1)
				for i := range want {
					want[i] = byte(rng.Uint32())
				}
				input := bytes.Clone(want)
				for _, part := range [][]byte{input[:limit-1], input[limit-1:]} {
					if n, err := l.write(part); n != len(part) || err != nil {
						t.Fatalf("trial %d write: %d %v", trial, n, err)
					}
					synctest.Wait()
					<-time.After(time.Millisecond)
				}
				clear(input)
				l.mu.Lock()
				flight, queued := l.flight, len(l.queue)
				l.mu.Unlock()
				if flight != limit || queued != 1 {
					t.Fatalf("trial %d rate %g: flight %d/%d queued %d", trial, rate, flight, limit, queued)
				}
				l.closeWriter()
				var got []byte
				buf := make([]byte, 1+rng.IntN(limit))
				for {
					n, err := l.read(buf)
					got = append(got, buf[:n]...)
					if err == io.EOF {
						break
					}
					if err != nil {
						t.Fatal(err)
					}
				}
				l.closeReader()
				if !bytes.Equal(got, want) {
					t.Fatalf("trial %d read %x want %x", trial, got, want)
				}
			}
		})
	})
	t.Run("NETSHAPE-MEASUREMENT", func(t *testing.T) { // #22178
		synctest.Test(t, func(t *testing.T) {
			rng := historyRand(0xf602fc879dab5b68)
			for trial := range 128 {
				rate := int64(1000) << rng.IntN(4)
				p := bytes.Repeat([]byte{byte(trial)}, 1+rng.IntN(64))
				delay := time.Duration(1+rng.IntN(5)) * time.Millisecond
				sendTime := time.Duration(int64(len(p)) * int64(time.Second) / rate)
				pause := time.Duration(rng.IntN(80)) * time.Millisecond
				if trial == 0 {
					pause = sendTime + delay + time.Millisecond
				}
				for _, paced := range []bool{true, false} {
					cfg := Config{Delay: delay}
					want := delay
					if paced {
						cfg.Rate = float64(rate)
						want += sendTime
					}
					if got := measuredDelivery(t, cfg, p, pause); got != max(want, pause) {
						t.Fatalf("trial %d rate %g delay %v reader %v: took %v want %v", trial, cfg.Rate, delay, pause, got, max(want, pause))
					}
				}
			}
		})
	})
	t.Run("NETSHAPE-RATE", func(t *testing.T) { // #20324
		synctest.Test(t, func(t *testing.T) {
			rng := historyRand(0x22a63e1e75f150a0)
			for trial := range 128 {
				rate := []float64{math.NaN(), math.Inf(1), math.Inf(-1), -1, 0, math.SmallestNonzeroFloat64, math.MaxFloat64, float64(1000 * (1 + rng.IntN(10)))}[trial%8]
				a, b := Pipe(Config{Rate: rate}, Config{})
				out := a.(*conn).out
				unpaced := !(rate > 0) || math.IsInf(rate, 0)
				if (out.cfg.Rate == 0) != unpaced {
					t.Fatalf("trial %d rate %g normalized to %g", trial, rate, out.cfg.Rate)
				}
				start := time.Now()
				b.SetReadDeadline(start.Add(time.Second))
				if _, err := a.Write([]byte{42}); err != nil {
					t.Fatal(err)
				}
				var dst [1]byte
				n, err := b.Read(dst[:])
				if rate == math.SmallestNonzeroFloat64 {
					if !errors.Is(err, os.ErrDeadlineExceeded) || n != 0 || time.Since(start) != time.Second || pacedDuration(1, rate) != time.Duration(math.MaxInt64/2) {
						t.Fatalf("trial %d tiny rate: %d %v", trial, n, err)
					}
				} else {
					var want time.Duration
					if !unpaced {
						want = time.Duration(float64(time.Second) / rate)
					}
					if err != nil || n != 1 || dst[0] != 42 || time.Since(start) != want {
						t.Fatalf("trial %d rate %g got %d %v after %v want %v", trial, rate, n, err, time.Since(start), want)
					}
				}
				a.Close()
				b.Close()
			}
		})
	})
}

func TestPacedLinkFillsBandwidthDelayProduct(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const rate = 100 << 20
		const delay = 500 * time.Millisecond
		data := make([]byte, 20<<20)
		want := delay + 200*time.Millisecond
		if got := measuredDelivery(t, Config{Rate: rate, Delay: delay}, data, 0); got < want-tick || got > want+tick {
			t.Fatalf("delivery took %s, want %s within one tick", got, want)
		}
	})
}

func TestReceiverAdmissionWindow(t *testing.T) { // S18/R21, including batches of simultaneously due segments
	synctest.Test(t, func(t *testing.T) {
		rng := historyRand(0x78bcdf62c2f8b105)
		for trial := range 64 {
			queue := 1 + rng.IntN(12)
			if trial == 0 {
				queue = 1
			}
			l := newLink(Config{Rate: []float64{0, math.MaxFloat64}[trial%2], Delay: time.Second, Queue: queue}, 4*queue)
			var want []byte
			for batch := range 4 {
				p := bytes.Repeat([]byte{byte(batch)}, queue)
				l.write(p)
				synctest.Wait()
				want = append(want, p...)
			}
			<-time.After(time.Second)
			l.closeWriter()
			got := make([]byte, 0, len(want))
			buf := make([]byte, 4*queue)
			for len(got) < len(want) {
				l.mu.Lock()
				l.admit(time.Now())
				admitted := -l.readOff
				for _, s := range l.transit {
					admitted += s.admitted
				}
				ready := l.ready
				l.mu.Unlock()
				if ready != min(queue, len(want)-len(got)) || admitted != ready {
					t.Fatalf("trial %d admitted %d ready %d queue %d", trial, admitted, ready, queue)
				}
				n, err := l.read(buf[:1+rng.IntN(len(buf))])
				if err != nil || n > ready || n == 0 {
					t.Fatalf("trial %d read %d with room %d: %v", trial, n, ready, err)
				}
				got = append(got, buf[:n]...)
			}
			l.closeReader()
			if !bytes.Equal(got, want) {
				t.Fatalf("trial %d got %x want %x", trial, got, want)
			}
		}
	})
}
