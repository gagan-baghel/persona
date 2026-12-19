package hubwatch

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/rpc"
)

// stuckReader hands out its lines, then stays in a read that nothing interrupts, as a blocking stdin does. reading
// is closed when that read starts; end lets it return, for the test to leave nothing behind.
type stuckReader struct {
	lines   bytes.Buffer
	once    sync.Once
	reading chan struct{}
	end     chan struct{}
}

func newStuckReader(t *testing.T, lines string) *stuckReader {
	r := &stuckReader{reading: make(chan struct{}), end: make(chan struct{})}
	r.lines.WriteString(lines)
	t.Cleanup(func() { close(r.end) })
	return r
}

func (r *stuckReader) Read(b []byte) (int, error) {
	if r.lines.Len() > 0 {
		return r.lines.Read(b)
	}
	r.once.Do(func() { close(r.reading) })
	<-r.end
	return 0, io.EOF
}

// What was read before ctx ended arrives whole and in order; then the read that would never return fails with the
// cancellation instead of waiting.
func TestReadUntilDoneEndsAStuckReadWithTheContext(t *testing.T) {
	const sent = "one\ntwo\n"
	in := newStuckReader(t, sent)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r, release := ReadUntilDone(ctx, in)
	defer release()

	got := make([]byte, len(sent))
	if _, err := io.ReadFull(r, got); err != nil || string(got) != sent {
		t.Fatalf("read %q, %v", got, err)
	}
	<-in.reading // the source is in the read nothing interrupts
	type result struct {
		n   int
		err error
	}
	read := make(chan result, 1)
	go func() { n, err := r.Read(make([]byte, 16)); read <- result{n, err} }()
	cancel()
	select {
	case res := <-read:
		if res.n != 0 || !errors.Is(res.err, context.Canceled) {
			t.Fatalf("read after cancel: %d bytes, %v", res.n, res.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the read still waits after its context was cancelled")
	}
	if n, err := r.Read(make([]byte, 16)); n != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("the next read: %d bytes, %v", n, err)
	}
}

// The hub going away is still io.EOF, the end runNode takes for a clean one, and stays that when ctx ends later.
func TestReadUntilDoneKeepsEOF(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r, release := ReadUntilDone(ctx, bytes.NewBufferString("last\n"))
	defer release()
	if b, err := io.ReadAll(r); err != nil || string(b) != "last\n" {
		t.Fatalf("read %q, %v", b, err)
	}
	cancel()
	if _, err := r.Read(make([]byte, 16)); err != io.EOF {
		t.Fatalf("read after EOF and cancel: %v", err)
	}
}

// What the extra reader costs a stdio node on the way in: a pipe as sshd's, read direct and through ReadUntilDone,
// in 32 KiB pieces (file chunks) and in 200-byte lines (events, answers).
func BenchmarkStdioRead(b *testing.B) {
	for _, size := range []struct {
		name string
		n    int
	}{{"32KiB", 32 << 10}, {"200B", 200}} {
		for _, through := range []bool{false, true} {
			name := size.name + "/direct"
			if through {
				name = size.name + "/untilDone"
			}
			b.Run(name, func(b *testing.B) {
				pr, pw, err := os.Pipe()
				if err != nil {
					b.Fatal(err)
				}
				defer pr.Close()
				piece := bytes.Repeat([]byte{'x'}, size.n)
				go func() {
					defer pw.Close()
					for i := 0; i < b.N; i++ {
						if _, err := pw.Write(piece); err != nil {
							return
						}
					}
				}()
				var r io.Reader = pr
				if through {
					var release func() bool
					r, release = ReadUntilDone(context.Background(), pr)
					defer release()
				}
				b.SetBytes(int64(size.n))
				b.ResetTimer()
				buf, total := make([]byte, 16<<10), 0 // the read loop's buffer (rpc lineStart)
				for {
					n, err := r.Read(buf)
					total += n
					if err == io.EOF {
						break
					}
					if err != nil {
						b.Fatal(err)
					}
				}
				if total != b.N*size.n {
					b.Fatalf("read %d bytes, want %d", total, b.N*size.n)
				}
			})
		}
	}
}

// testClock is a Watch's clock that the test moves.
type testClock struct {
	start time.Time
	off   atomic.Int64
}

func (c *testClock) now() time.Time               { return c.start.Add(time.Duration(c.off.Load())) }
func (c *testClock) at(d time.Duration) time.Time { return c.start.Add(d) }
func (c *testClock) set(d time.Duration)          { c.off.Store(int64(d)) }

// watchedHub is a Watch over in, read through ReadUntilDone as serveStandalone does, and run on ticks the test
// sends. ended gets the silence the watch ended the connection for; done closes when run returns.
type watchedHub struct {
	w     *Watch
	r     io.Reader
	src   *io.PipeWriter // the hub's side of in, for a test that sends more
	ctx   context.Context
	stop  context.CancelCauseFunc
	ticks chan time.Time
	ended chan time.Duration
	done  chan struct{}
}

// watchHubOn starts the watch with in as stdin, or a pipe the test writes to when in is nil.
func watchHubOn(t *testing.T, in io.Reader, clock *testClock) *watchedHub {
	h := &watchedHub{ticks: make(chan time.Time), ended: make(chan time.Duration, 1), done: make(chan struct{})}
	if in == nil {
		var pr *io.PipeReader
		pr, h.src = io.Pipe()
		t.Cleanup(func() { _ = h.src.Close() })
		in = pr
	}
	h.w = New(in, clock.now)
	h.ctx, h.stop = context.WithCancelCause(context.Background())
	var release func() bool
	h.r, release = ReadUntilDone(h.ctx, h.w)
	go func() {
		defer close(h.done)
		h.w.Run(h.ctx, DefaultSilence, h.ticks, func(idle time.Duration) {
			h.ended <- idle
			h.stop(ErrSilent)
		})
	}()
	t.Cleanup(func() {
		h.stop(nil)
		<-h.done
		release()
	})
	return h
}

// read takes want from the connection: what the hub sent has been read from stdin, and stamped, by then.
func (h *watchedHub) read(t *testing.T, want string) {
	t.Helper()
	got := make([]byte, len(want))
	if _, err := io.ReadFull(h.r, got); err != nil || string(got) != want {
		t.Fatalf("read %q, %v; want %q", got, err, want)
	}
}

// send is the hub sending line now.
func (h *watchedHub) send(t *testing.T, line string) {
	t.Helper()
	go func() { _, _ = h.src.Write([]byte(line)) }()
	h.read(t, line)
}

// tick hands the watch a check at at. The send returns once run took it, so the tick before has been checked.
func (h *watchedHub) tick(t *testing.T, at time.Time) {
	t.Helper()
	select {
	case h.ticks <- at:
	case <-h.done:
		t.Fatalf("the watch ended before its check at %s: %v", at, context.Cause(h.ctx))
	}
}

// finish stops the watch once it has checked every tick sent, and reports whether it ended the connection.
func (h *watchedHub) finish() (time.Duration, bool) {
	h.stop(context.Canceled)
	<-h.done
	select {
	case idle := <-h.ended:
		return idle, true
	default:
		return 0, false
	}
}

var hubPing = rpc.FrameObservation{Inbound: true, Kind: rpc.FrameRequest, Name: "ping"}

// A hub that pinged and then sent nothing more, its stdin still open and the read on it never returning (a half-open
// link, #30255), loses the connection once DefaultSilence has passed since its last byte, not a moment earlier; the read
// that waited fails with ErrSilent, so Serve returns and the process frees its sockets.
func TestHubWatchEndsTheConnectionOnceAHubThatPingedFallsSilent(t *testing.T) {
	clock := &testClock{start: time.Now()}
	in := newStuckReader(t, "ping\n")
	h := watchHubOn(t, in, clock) // the ping's bytes are read and stamped at the start
	h.read(t, "ping\n")
	h.w.Observe(hubPing)
	<-in.reading // nothing more comes, and the read waiting for it never returns

	h.tick(t, clock.at(DefaultSilence-time.Nanosecond))
	h.tick(t, clock.at(DefaultSilence))
	<-h.done
	select {
	case idle := <-h.ended:
		if idle != DefaultSilence {
			t.Errorf("ended after %s of silence, want %s", idle, DefaultSilence)
		}
	default:
		t.Fatalf("the watch returned without ending the connection: %v", context.Cause(h.ctx))
	}
	if n, err := h.r.Read(make([]byte, 16)); n != 0 || !errors.Is(err, ErrSilent) {
		t.Fatalf("the read that waited: %d bytes, %v; want %v", n, err, ErrSilent)
	}
}

// A hub that never pings (an older one) is never cut, however long it stays silent: the node's own ping, a reply to
// it, an event or another request from the hub do not arm the watch.
func TestHubWatchNeverCutsAHubThatDoesNotPing(t *testing.T) {
	clock := &testClock{start: time.Now()}
	h := watchHubOn(t, nil, clock)
	h.send(t, "node.info\n")
	for _, f := range []rpc.FrameObservation{
		{Kind: rpc.FrameRequest, Name: "ping"},                // this node pinging the hub
		{Inbound: true, Kind: rpc.FrameReply, Name: "ping"},   // the hub's answer to that
		{Inbound: true, Kind: rpc.FrameEvent, Name: "ping"},   // not a request
		{Inbound: true, Kind: rpc.FrameRequest, Name: "info"}, // a call, not a ping
	} {
		h.w.Observe(f)
	}
	for _, at := range []time.Duration{DefaultSilence, time.Hour, 24 * time.Hour} {
		h.tick(t, clock.at(at))
	}
	if idle, ended := h.finish(); ended {
		t.Fatalf("a hub that never pinged was cut after %s of silence", idle)
	}
}

// A hub that pings and goes on sending is kept for as long as it does, its frames 30s apart for ten minutes and the
// watch checking every 10s; once it stops, the connection ends DefaultSilence after its last frame.
func TestHubWatchKeepsAHubThatGoesOnSending(t *testing.T) {
	clock := &testClock{start: time.Now()}
	h := watchHubOn(t, nil, clock)
	h.send(t, "ping\n")
	h.w.Observe(hubPing)
	var last time.Duration
	for at := 10 * time.Second; at <= 10*time.Minute; at += 10 * time.Second {
		clock.set(at)
		if at%hubPingEvery == 0 {
			h.send(t, "frame\n")
			last = at
		}
		h.tick(t, clock.at(at))
	}
	h.tick(t, clock.at(last+DefaultSilence-time.Nanosecond))
	h.tick(t, clock.at(last+DefaultSilence))
	if idle, ended := h.finish(); !ended || idle != DefaultSilence {
		t.Fatalf("after the hub stopped sending: ended %v after %s, want after %s", ended, idle, DefaultSilence)
	}
}
