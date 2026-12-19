package bus

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// bodyPair runs write on the server's side of a new WebSocket and returns the client's side.
func bodyPair(t *testing.T, write func(ctx context.Context, c *websocket.Conn)) *websocket.Conn {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		write(r.Context(), c)
	}))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	requireNoError(t, err)
	t.Cleanup(func() { _ = c.CloseNow() })
	return c
}

func randomBody(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

// What WriteBody writes, ReadBody reads back byte for byte, at sizes around the chunk's.
func TestBodyStreamRoundTrip(t *testing.T) {
	for _, n := range []int{0, 1, BodyChunk - 1, BodyChunk, BodyChunk + 1, 3*BodyChunk + 7} {
		body := randomBody(t, n)
		written := make(chan error, 1)
		c := bodyPair(t, func(ctx context.Context, c *websocket.Conn) { written <- WriteBody(ctx, c, body) })
		got, err := ReadBody(context.Background(), c, int64(n))
		if err != nil {
			t.Fatalf("%d bytes: %v", n, err)
		}
		if !bytes.Equal(got, body) {
			t.Fatalf("%d bytes: read %d different bytes", n, len(got))
		}
		if err := <-written; err != nil {
			t.Fatalf("%d bytes: the writer: %v", n, err)
		}
	}
}

// A stream that is not exactly the body told is an error, never a body.
func TestBodyStreamRefusesAnythingElse(t *testing.T) {
	const size = BodyChunk + 10
	body := randomBody(t, size)
	frames := func(typ websocket.MessageType, closeCode websocket.StatusCode, parts ...[]byte) func(context.Context, *websocket.Conn) {
		return func(ctx context.Context, c *websocket.Conn) {
			for _, p := range parts {
				_ = c.Write(ctx, typ, p)
			}
			switch closeCode {
			case 0:
				_ = c.CloseNow()
			case websocket.StatusGoingAway:
				_ = c.Close(closeCode, "not wanted any more")
			default:
				_ = c.Close(closeCode, "")
			}
		}
	}
	cases := map[string]func(context.Context, *websocket.Conn){
		"fewer bytes":                   func(ctx context.Context, c *websocket.Conn) { _ = WriteBody(ctx, c, body[:size-1]) },
		"more bytes":                    func(ctx context.Context, c *websocket.Conn) { _ = WriteBody(ctx, c, append(bytes.Clone(body), 0)) },
		"more bytes in a later message": frames(websocket.MessageBinary, websocket.StatusNormalClosure, body[:BodyChunk], body[BodyChunk:], []byte{1}),
		"a text message":                frames(websocket.MessageText, websocket.StatusNormalClosure, body),
		"a message over the chunk":      frames(websocket.MessageBinary, websocket.StatusNormalClosure, body),
		"all of it, then another close": frames(websocket.MessageBinary, websocket.StatusGoingAway, body[:BodyChunk], body[BodyChunk:]),
		"cut off":                       frames(websocket.MessageBinary, 0, body[:BodyChunk]),
	}
	for name, write := range cases {
		t.Run(name, func(t *testing.T) {
			c := bodyPair(t, write)
			if got, err := ReadBody(context.Background(), c, size); err == nil {
				t.Fatalf("read %d bytes as the body", len(got))
			} else if strings.HasPrefix(name, "more bytes") && err.Error() != fmt.Sprintf("body stream: more than %d bytes", size) {
				t.Fatalf("total overrun: %v", err)
			}
		})
	}
	if _, err := ReadBody(context.Background(), bodyPair(t, func(context.Context, *websocket.Conn) {}), MaxMessage+1); err == nil ||
		!strings.Contains(err.Error(), "out of range") {
		t.Fatalf("a size over the bus's largest message: %v", err)
	}
}

func TestBodyChunkOverrunSendsClose1009(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for _, compressed := range []bool{false, true} {
		for _, excess := range []int{1, 2} {
			reader, writer := wsPair(t, compressed)
			closed := make(chan error, 1)
			go func() {
				err := writer.Write(ctx, websocket.MessageBinary, make([]byte, BodyChunk+excess))
				if err == nil {
					_, _, err = writer.Read(ctx)
				}
				closed <- err
			}()
			_, err := ReadBody(ctx, reader, BodyChunk+10)
			peerErr := <-closed
			if !errors.Is(err, websocket.ErrMessageTooBig) || websocket.CloseStatus(peerErr) != websocket.StatusMessageTooBig {
				t.Fatalf("compressed %t, excess %d: reader %v, sender %v", compressed, excess, err, peerErr)
			}
		}
	}
}

// A reader that goes away ends the writer's write instead of leaving it blocked.
func TestBodyStreamWriterStopsWhenTheReaderCloses(t *testing.T) {
	written := make(chan error, 1)
	c := bodyPair(t, func(ctx context.Context, c *websocket.Conn) {
		written <- WriteBody(ctx, c, make([]byte, 64<<20))
	})
	c.SetReadLimit(BodyChunk)
	if _, _, err := c.Read(context.Background()); err != nil {
		t.Fatal(err)
	}
	_ = c.Close(websocket.StatusGoingAway, "not wanted any more")
	if err := receiveWithin(t, written, 10*time.Second, "the writer is still writing to a reader that closed"); err == nil {
		t.Fatal("the write went through to a reader that closed")
	}
}

// M17 preserves message errors delivered with or immediately after the final expected byte.
type bodyRead func([]byte) (int, error)

func (r bodyRead) Read(p []byte) (int, error) { return r(p) }

func TestBodyRequiresCleanMessageEnd(t *testing.T) {
	for _, n := range []int{0, 1, 7} {
		for _, trailing := range []error{io.EOF, io.ErrUnexpectedEOF, fmt.Errorf("transport: %w", io.EOF), context.Canceled} {
			for _, withBytes := range []bool{false, true} {
				data := make([]byte, n)
				source := bodyRead(func(p []byte) (int, error) {
					k := copy(p, data)
					data = data[k:]
					if k == 0 || withBytes && len(data) == 0 {
						return k, trailing
					}
					return k, nil
				})
				got, err := readBodyChunk(source, make([]byte, n), make([]byte, 1))
				if got != n || trailing == io.EOF && err != nil || trailing != io.EOF && err != trailing {
					t.Fatalf("%d bytes, same read=%v, trailing=%v: got %d, %v", n, withBytes, trailing, got, err)
				}
			}
		}
	}
}
