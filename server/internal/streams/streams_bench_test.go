package streams

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/rpc"
)

func BenchmarkMuxEventData(b *testing.B) {
	for _, size := range []int{1, 256, chunk} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			delivered := make(chan struct{}, 1)
			m := New(func(event string, _ any) error {
				if event == EventAck {
					delivered <- struct{}{}
				}
				return nil
			})
			if err := m.Open("s"); err != nil {
				b.Fatal(err)
			}
			r, w := io.Pipe()
			defer w.Close()
			c := &benchEndpoint{reader: r, closed: make(chan struct{})}
			m.Start("s", c)
			defer m.CloseAll()
			raw, _ := json.Marshal(dataMsg{ID: "s", Data: make([]byte, size)})
			b.ReportAllocs()
			b.SetBytes(int64(size))
			for b.Loop() {
				m.Event(EventData, raw)
				<-delivered
			}
		})
	}
}

func BenchmarkMuxEventAck(b *testing.B) {
	const ids = 64
	m := New(func(string, any) error { return nil })
	var frames [ids][]byte
	for i := range frames {
		id := strconv.Itoa(i)
		if err := m.Open(id); err != nil {
			b.Fatal(err)
		}
		frames[i], _ = json.Marshal(dataMsg{ID: id, N: chunk})
	}
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		m.Event(EventAck, frames[i%ids])
	}
}

// The measured round trip includes encoding and decoding the events, both pumps and credit return.
func BenchmarkStreamsThroughput32MB(b *testing.B) {
	benchTransfer(b, 32<<20, 0, chunk)
}

func BenchmarkStreamsBidirectionalSmallWrites(b *testing.B) {
	benchTransfer(b, 64<<10, 64<<10, 64)
}

type benchEndpoint struct {
	reader   io.Reader
	readSize int
	written  int
	closed   chan struct{}
}

func (c *benchEndpoint) Read(p []byte) (int, error) {
	if c.readSize > 0 {
		p = p[:min(c.readSize, len(p))]
	}
	return c.reader.Read(p)
}
func (c *benchEndpoint) Write(p []byte) (int, error) { c.written += len(p); return len(p), nil }
func (c *benchEndpoint) CloseWrite() error           { return nil }
func (c *benchEndpoint) Close() error                { close(c.closed); return nil }

func benchTransfer(b *testing.B, forward, reverse, readSize int) {
	payload := make([]byte, max(forward, reverse))
	var acks atomic.Int64
	link := func(remote **Mux) func(string, any) error {
		return func(event string, p any) error {
			raw, err := json.Marshal(p)
			if err == nil {
				if event == EventAck {
					acks.Add(1)
				}
				(*remote).Event(event, raw)
			}
			return err
		}
	}
	b.ReportAllocs()
	b.SetBytes(int64(forward + reverse))
	for b.Loop() {
		var a, z *Mux
		a, z = New(link(&z)), New(link(&a))
		left := &benchEndpoint{reader: bytes.NewReader(payload[:forward]), readSize: readSize, closed: make(chan struct{})}
		right := &benchEndpoint{reader: bytes.NewReader(payload[:reverse]), readSize: readSize, closed: make(chan struct{})}
		if err := a.Open("s"); err != nil {
			b.Fatal(err)
		}
		if err := z.Open("s"); err != nil {
			b.Fatal(err)
		}
		a.StartHalfClose("s", left, false)
		z.StartHalfClose("s", right, false)
		<-left.closed
		<-right.closed
		if left.written != reverse || right.written != forward {
			b.Fatal("incomplete transfer", left.written, right.written)
		}
	}
	b.ReportMetric(float64(acks.Load())/float64(b.N), "acks/op")
}

func BenchmarkStreamGoneChurn(b *testing.B) {
	for _, size := range []int{1, maxGone * 2} {
		b.Run(fmt.Sprintf("ids=%d", size), func(b *testing.B) {
			m := New(nil)
			ids := make([]string, size)
			for i := range ids {
				ids[i] = strconv.Itoa(i)
			}
			b.ReportAllocs()
			for i := 0; b.Loop(); i++ {
				m.mu.Lock()
				m.markGoneLocked(ids[i%size], true)
				m.mu.Unlock()
			}
		})
	}
}

// The queue is full before the writer starts, so ACK count depends only on byte
// delivery and the credit flush policy rather than the relative pump scheduling.
func BenchmarkStreamACKBurst(b *testing.B) {
	const count = 256
	raw := []byte(`{"id":"s","data":"eA=="}`)
	var acks atomic.Int64
	b.ReportAllocs()
	b.SetBytes(count)
	for b.Loop() {
		credits := make(chan int, 1)
		m := New(func(e string, p any) error {
			if e == EventAck {
				acks.Add(1)
				credits <- p.(dataMsg).N
			}
			return nil
		})
		if err := m.Open("s"); err != nil {
			b.Fatal(err)
		}
		for range count {
			m.Event(EventData, raw)
		}
		c := &benchEndpoint{reader: bytes.NewReader(nil), closed: make(chan struct{})}
		m.StartHalfClose("s", c, false)
		total := 0
		for total < count {
			total += <-credits
		}
		m.Event(EventEOF, []byte(`{"id":"s"}`))
		<-c.closed
		if c.written != count || total != count {
			b.Fatalf("delivered %d/%d, credited %d", c.written, count, total)
		}
	}
	b.ReportMetric(float64(acks.Load())/float64(b.N), "acks/op")
}

// Exercise the production callback and RPC envelope as well as the stream codec.
// The peer pair stays connected across transfers, as it does after a port closes.
func BenchmarkStreamsRPC32MB(b *testing.B) {
	leftR, rightW := io.Pipe()
	rightR, leftW := io.Pipe()
	left, right := rpc.New("a", leftW), rpc.New("b", rightW)
	a, z := New(left.Notify), New(right.Notify)
	left.OnEvent = func(e string, p json.RawMessage) { a.Event(e, p) }
	right.OnEvent = func(e string, p json.RawMessage) { z.Event(e, p) }
	ctx, cancel := context.WithCancel(b.Context())
	var peers sync.WaitGroup
	peers.Go(func() { _ = left.Serve(ctx, leftR) })
	peers.Go(func() { _ = right.Serve(ctx, rightR) })
	defer func() {
		cancel()
		leftW.Close()
		rightW.Close()
		peers.Wait()
		a.CloseAll()
		z.CloseAll()
	}()
	payload := make([]byte, 32<<20)
	b.ReportAllocs()
	b.SetBytes(int64(len(payload)))
	for i := 0; b.Loop(); i++ {
		id := strconv.Itoa(i)
		if err := a.Open(id); err != nil {
			b.Fatal(err)
		}
		if err := z.Open(id); err != nil {
			b.Fatal(err)
		}
		source := &benchEndpoint{reader: bytes.NewReader(payload), closed: make(chan struct{})}
		sink := &benchEndpoint{reader: bytes.NewReader(nil), closed: make(chan struct{})}
		z.StartHalfClose(id, sink, false)
		a.StartHalfClose(id, source, false)
		<-source.closed
		<-sink.closed
		if sink.written != len(payload) {
			b.Fatal("incomplete RPC transfer", sink.written)
		}
	}
}
