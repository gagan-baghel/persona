//go:build unix

package hubedge

import (
	"bytes"
	"io"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"
)

// Script the socket operations so the pumps' allocation and copy costs can be
// measured independently of the Unix socket scheduler.
type benchConn struct {
	net.Conn
	input bytes.Reader
}

func (c *benchConn) Read(p []byte) (int, error)     { return c.input.Read(p) }
func (*benchConn) Write(p []byte) (int, error)      { return len(p), nil }
func (*benchConn) Close() error                     { return nil }
func (*benchConn) CloseWrite() error                { return nil }
func (*benchConn) SetReadDeadline(time.Time) error  { return nil }
func (*benchConn) SetWriteDeadline(time.Time) error { return nil }

func BenchmarkEdgeRelay(b *testing.B) {
	for _, size := range []int{64, 1 << 20} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			body := make([]byte, size)
			b.SetBytes(int64(size * 2))
			for b.Loop() {
				var client, up benchConn
				up.input.Reset(body)
				client.input.Reset(body)
				r := relay{client: &client, up: &up}
				r.toClient(func() net.Conn { return nil })
				r.fromClient()
			}
		})
	}
}

func BenchmarkEdgeControl(b *testing.B) {
	for _, m := range []Msg{{T: MsgReady}, {T: MsgStatus, Proto: Proto, Version: "version", Build: 123, Slot: "a", Controlled: true}} {
		b.Run(m.T, func(b *testing.B) {
			w := lineWriter{w: io.Discard}
			for b.Loop() {
				if err := w.send(m); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkEdgeRelayPipe(b *testing.B) {
	body := bytes.Repeat([]byte{'z'}, 32<<10)
	got := make([]byte, len(body))
	b.SetBytes(int64(2 * len(body)))
	for b.Loop() {
		edgeClient, client := net.Pipe()
		up, slot := net.Pipe()
		r := relay{client: edgeClient, up: up}
		var workers sync.WaitGroup
		workers.Go(r.fromClient)
		workers.Go(func() { r.toClient(func() net.Conn { return nil }) })
		workers.Go(func() {
			if _, err := io.CopyN(io.Discard, slot, int64(len(body))); err == nil {
				_, _ = slot.Write(body)
			}
			slot.Close()
		})
		_, err := client.Write(body)
		if err == nil {
			_, err = io.ReadFull(client, got)
		}
		client.Close()
		workers.Wait()
		if err != nil || !bytes.Equal(got, body) {
			b.Fatal("relay did not echo the payload", err)
		}
	}
}
