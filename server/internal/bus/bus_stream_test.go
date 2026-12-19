package bus

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"

	"github.com/nwverse/persona/server/internal/rpc"
)

// wsPair is a WebSocket connection's two ends, compressed with context takeover or not at all.
func wsPair(t testing.TB, compress bool) (client, server *websocket.Conn) {
	t.Helper()
	mode := websocket.CompressionDisabled
	if compress {
		mode = websocket.CompressionContextTakeover
	}
	got := make(chan *websocket.Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: mode})
		if err != nil {
			return
		}
		got <- ws
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client, err := upgrade(ctx, srv.URL, "test", nil, Path, "", mode, false)
	requireNoError(t, err)
	server = <-got
	t.Cleanup(func() {
		_ = client.CloseNow()
		_ = server.CloseNow()
	})
	return client, server
}

// readLine reads from c up to and including the first newline, size bytes at a time.
func readLine(c *Conn, size int) ([]byte, error) {
	var out []byte
	buf := make([]byte, size)
	for {
		n, err := c.Read(buf)
		out = append(out, buf[:n]...)
		if err != nil || bytes.IndexByte(out, '\n') >= 0 {
			return out, err
		}
	}
}

// Every text message reads as itself and a newline, whatever the reader's buffer; binary messages are skipped.
func TestConnReadsMessagesAsLines(t *testing.T) {
	ctx := context.Background()
	for _, compress := range []bool{false, true} {
		for _, size := range []int{1, 3, 4096} {
			t.Run(fmt.Sprintf("compress=%v/buf=%d", compress, size), func(t *testing.T) {
				cws, sws := wsPair(t, compress)
				c := NewConn(ctx, cws)
				big := strings.Repeat("x", 70000)
				sent := []struct {
					typ  websocket.MessageType
					text string
				}{{websocket.MessageText, "a"}, {websocket.MessageBinary, "skipped"}, {websocket.MessageText, ""},
					{websocket.MessageText, "two\nlines"}, {websocket.MessageText, big}, {websocket.MessageText, "end"}}
				go func() {
					for _, m := range sent {
						_ = sws.Write(ctx, m.typ, []byte(m.text))
					}
				}()
				var got []byte
				buf := make([]byte, size)
				want := "a\n\ntwo\nlines\n" + big + "\nend\n"
				for len(got) < len(want) {
					n, err := c.Read(buf)
					requireNoError(t, err)
					got = append(got, buf[:n]...)
				}
				if string(got) != want {
					t.Fatalf("read %d bytes, want %d", len(got), len(want))
				}
				go func() { _ = sws.Close(websocket.StatusNormalClosure, "") }()
				if n, err := c.Read(buf); n != 0 || err != io.EOF {
					t.Fatalf("after a normal closure: %d, %v", n, err)
				}
			})
		}
	}
}

// Compare the streamed read with the WebSocket library at each message-size boundary.
func TestConnReadLimitIsTheLibrarys(t *testing.T) {
	ctx := context.Background()
	const limit = 1000
	for _, compress := range []bool{false, true} {
		for _, size := range []int{limit - 1, limit, limit + 1, limit + 2, 3 * limit} {
			for _, typ := range []websocket.MessageType{websocket.MessageText, websocket.MessageBinary} {
				msg := []byte(strings.Repeat("0123456789abcdef", size/16+1)[:size])
				whole, wsend := wsPair(t, compress)
				whole.SetReadLimit(limit)
				streamed, ssend := wsPair(t, compress)
				c := newConn(ctx, streamed, limit)
				for _, ws := range []*websocket.Conn{wsend, ssend} {
					go func() {
						_ = ws.Write(ctx, typ, msg)
						_ = ws.Write(ctx, websocket.MessageText, []byte("next"))
					}()
				}
				_, want, werr := whole.Read(ctx)
				if typ == websocket.MessageBinary && werr == nil { // skipped: the next message is the line
					_, want, werr = whole.Read(ctx)
				}
				got, err := readLine(c, 300)
				name := fmt.Sprintf("compress=%v size=%d type=%v", compress, size, typ)
				switch {
				case werr != nil:
					if err == nil || err.Error() != werr.Error() || bytes.IndexByte(got, '\n') >= 0 {
						t.Errorf("%s: got %d bytes, %v; a whole read: %v", name, len(got), err, werr)
					}
				case err != nil || string(got) != string(want)+"\n":
					t.Errorf("%s: got %d bytes, %v; a whole read: %d bytes", name, len(got), err, len(want))
				}
			}
		}
	}
}

// Write sends each complete line as one message, from however many writes it came in; blank lines are not sent.
// The other end is read while Write runs, as the bus always is: a whole message is written before Write returns, and
// the long line does not fit in a loopback socket's buffers on every OS (it does on Linux, not on Windows), so writing
// everything before reading would deadlock (#33174).
func TestConnWriteSendsWholeLines(t *testing.T) {
	ctx := context.Background()
	cws, sws := wsPair(t, false)
	sws.SetReadLimit(MaxMessage)
	c := NewConn(ctx, cws)
	big := strings.Repeat("y", 3*keptLine)
	wants := []string{"a", "b", "cd", "e", big, "f"}
	type message struct {
		typ  websocket.MessageType
		data []byte
		err  error
	}
	sent := make(chan message, len(wants))
	go func() {
		for range wants {
			typ, data, err := sws.Read(ctx)
			sent <- message{typ, data, err}
			if err != nil {
				return
			}
		}
	}()
	for _, p := range []string{"a\nb\n\n  \nc", "d\ne", "", "\n", big[:keptLine], big[keptLine:], "\nf\n"} {
		if n, err := c.Write([]byte(p)); n != len(p) || err != nil {
			t.Fatalf("Write(%d bytes) = %d, %v", len(p), n, err)
		}
	}
	for _, want := range wants {
		got := receiveWithin(t, sent, 5*time.Second, "a written line did not arrive as a message")
		if got.err != nil || got.typ != websocket.MessageText || string(got.data) != want {
			t.Fatalf("got %v %d bytes %v, want %d bytes", got.typ, len(got.data), got.err, len(want))
		}
	}
	if cap(c.wbuf) > keptLine {
		t.Errorf("Write kept %d bytes for the next line", cap(c.wbuf))
	}
	_ = cws.CloseNow()
	if n, err := c.Write([]byte("g\n")); n != 0 || err == nil {
		t.Fatalf("Write after the connection closed = %d, %v", n, err)
	}
}

// tap tells each read's bytes.
type tap struct {
	r     io.Reader
	reads chan []byte
}

func (t tap) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	if n > 0 {
		select {
		case t.reads <- bytes.Clone(p[:n]):
		default:
		}
	}
	return n, err
}

// A truncated WebSocket message must never dispatch its valid-looking prefix.
func TestConnEndsMidMessage(t *testing.T) {
	cws, sws := wsPair(t, false)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := NewConn(ctx, cws)
	p := rpc.New("s", c)
	events := make(chan string, 4)
	p.OnEvent = func(event string, _ json.RawMessage) { events <- event }
	reads := make(chan []byte, 1024)
	served := make(chan error, 1)
	go func() { served <- p.Serve(context.Background(), tap{c, reads}) }()

	requireNoError(t, sws.Write(ctx, websocket.MessageText, []byte(`{"event":"whole","params":{}}`)))
	if e := <-events; e != "whole" {
		t.Fatalf("event %q", e)
	}
	w, err := sws.Writer(ctx, websocket.MessageText)
	requireNoError(t, err)
	_, _ = w.Write([]byte(`{"event":"half","params":{}}` + strings.Repeat(" ", 64<<10))) // never finished
	for seen := false; !seen; {
		select {
		case b := <-reads:
			seen = bytes.Contains(b, []byte("half"))
		case <-time.After(5 * time.Second):
			t.Fatal("the started message was not read")
		}
	}
	cancel()
	if err := receiveWithin(t, served, 5*time.Second, "Serve went on after the connection ended"); err == nil || errors.Is(err, io.EOF) {
		t.Fatalf("Serve returned %v", err)
	}
	select {
	case e := <-events:
		t.Fatalf("a half message reached the handler as %q", e)
	default:
	}
}

func liveHeap() uint64 {
	var m runtime.MemStats
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// A completed 21 MB line must release its read and write storage.
func TestConnKeepsNoLargeMessage(t *testing.T) {
	ctx := context.Background()
	cws, sws := wsPair(t, false)
	c, s := NewConn(ctx, cws), NewConn(ctx, sws)
	before := liveHeap()
	line := bytes.Repeat([]byte("w"), 21<<20)
	line = append(line, '\n')
	for _, ends := range [][2]*Conn{{c, s}, {s, c}} {
		wrote := make(chan error, 1)
		go func() {
			_, err := ends[0].Write(line)
			wrote <- err
		}()
		got, err := readLine(ends[1], 64<<10)
		if err != nil || len(got) != len(line) {
			t.Fatalf("read %d bytes, %v", len(got), err)
		}
		requireNoError(t, <-wrote)
	}
	line = nil
	if grew := int64(liveHeap()) - int64(before); grew > 2<<20 {
		t.Errorf("live heap grew %d bytes after one 21 MB line each way, want at most 2 MiB", grew)
	}
	runtime.KeepAlive(c)
	runtime.KeepAlive(s)
}

type recordingSocket struct {
	bytes.Buffer
	writes int
	fail   bool
}

func (c *recordingSocket) Close() error { return nil }
func (c *recordingSocket) Write(p []byte) (int, error) {
	c.writes++
	if c.fail {
		return 0, io.ErrClosedPipe
	}
	return c.Buffer.Write(p)
}

func maskedTestFrame(op byte, n int) []byte {
	b := []byte{op, 0x80}
	switch {
	case n < 126:
		b[1] |= byte(n)
	case n <= 65535:
		b[1] |= 126
		b = binary.BigEndian.AppendUint16(b, uint16(n))
	default:
		b[1] |= 127
		b = binary.BigEndian.AppendUint64(b, uint64(n))
	}
	return append(append(b, 1, 2, 3, 4), bytes.Repeat([]byte{byte(n)}, n)...)
}

func TestFrameWriteBoundaries(t *testing.T) {
	r := busRandom(0xe3d9f165f25f12ea)
	for trace := range 128 {
		raw := &recordingSocket{}
		c := frameWriter{ReadWriteCloser: raw}
		var stream []byte
		for _, size := range []int{0, 125, 126, 4090, 4096, 65535, 65536, r.IntN(128 << 10)} {
			op := byte(0x81)
			if trace%2 == 0 {
				op = 0x01
			} // intermediate fragments can end in a partial codec buffer
			stream = append(stream, maskedTestFrame(op, size)...)
		}
		for i := 0; i < len(stream); {
			n := min(1+r.IntN(8192), len(stream)-i)
			if k, err := c.Write(stream[i : i+n]); k != n || err != nil {
				t.Fatalf("trace %d: write %d/%d, %v", trace, k, n, err)
			}
			i += n
		}
		if !bytes.Equal(stream, raw.Bytes()) || c.buffer != nil {
			t.Fatalf("trace %d: wrong or unflushed wire bytes", trace)
		}
	}
	frame := maskedTestFrame(0x81, 260<<10)
	for _, fail := range []bool{false, true} {
		raw := &recordingSocket{fail: fail}
		c := frameWriter{ReadWriteCloser: raw}
		var err error
		for i := 0; i < len(frame) && err == nil; i += 4096 {
			_, err = c.Write(frame[i:min(len(frame), i+4096)])
		}
		if fail {
			if !errors.Is(err, io.ErrClosedPipe) || c.buffer != nil {
				t.Fatalf("buffered write: %v", err)
			}
		} else if !bytes.Equal(raw.Bytes(), frame) || raw.writes != 5 {
			t.Fatalf("%d bytes in %d socket writes", raw.Len(), raw.writes)
		}
	}
}

// Close must interrupt the socket before waiting for a writer holding the line assembler lock.
func TestCloseInterruptsBlockedWriter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		client := &http.Client{Transport: busPipeTransport(func(w http.ResponseWriter, r *http.Request) {
			ws, e := websocket.Accept(w, r, nil)
			if e == nil {
				<-release
				ws.CloseNow()
			}
		})}
		ws, err := Dial(t.Context(), "http://hub.example", "test", client)
		requireNoError(t, err)
		c := NewConn(t.Context(), ws)
		done := make(chan error, 1)
		go func() { _, e := c.Write([]byte("pending write\n")); done <- e }()
		synctest.Wait()
		_ = c.Close()
		close(release)
		if err := <-done; err == nil {
			t.Fatal("blocked write survived Close")
		}
	})
}

func TestBulkLineFraming(t *testing.T) {
	for _, compressed := range []bool{false, true} {
		cws, sws := wsPair(t, compressed)
		sws.SetReadLimit(MaxMessage)
		c := NewConn(t.Context(), cws)
		line := append(sessionsLike(1<<20), '\n')
		for _, prefix := range []int{0, 1, 8192} {
			done := make(chan error, 1)
			go func() {
				if _, err := c.Write(line[:prefix]); err != nil {
					done <- err
					return
				}
				_, err := c.Write(line[prefix:])
				done <- err
			}()
			typ, b, err := sws.Read(t.Context())
			if err != nil || typ != websocket.MessageText || !bytes.Equal(b, line[:len(line)-1]) {
				t.Fatalf("compressed=%t prefix=%d: %d bytes, %v", compressed, prefix, len(b), err)
			}
			requireNoError(t, <-done)
		}
	}
}

type countedReads struct {
	recordingSocket
	reads int
}

func (c *countedReads) Read(p []byte) (int, error) { c.reads++; return c.Buffer.Read(p) }

func TestUpgradeReadAheadRequiresRepeatedSmallReads(t *testing.T) {
	const size = 1 << 20
	payload := bytes.Repeat([]byte("abcd0123"), size/8)
	for _, step := range []int{4096, 64 << 10} {
		raw := &countedReads{}
		raw.Buffer.Write(payload)
		c := frameWriter{ReadWriteCloser: raw}
		got := make([]byte, size)
		for off := 0; off < len(got); off += step {
			if _, err := io.ReadFull(&c, got[off:off+step]); err != nil {
				t.Fatal(err)
			}
		}
		want := size / step
		if step == 4096 {
			want = 8 + (size-8*step)/(32<<10)
		}
		if !bytes.Equal(got, payload) || raw.reads != want || (c.reader != nil) != (step == 4096) {
			t.Fatalf("%d-byte destination: %d raw reads, want %d", step, raw.reads, want)
		}
	}
}

type wireCounter struct {
	net.Conn
	*wireTotals
}

type wireTotals struct {
	mu          sync.Mutex
	calls, size int64
}

func (c *wireCounter) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n, err := c.Conn.Write(p)
	c.calls++
	c.size += int64(n)
	return n, err
}

func (c *wireTotals) snapshot() (int64, int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls, c.size
}

// Count real compressed WebSocket bytes below net/http, including masking and framing.
func TestCompressedFrameUsesFewerSocketWrites(t *testing.T) {
	payload := sessionsLike(260 << 10)
	var calls, size [2]int64
	for i := range 2 {
		result := make(chan error, 1)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionContextTakeover})
			if err == nil {
				defer ws.CloseNow()
				ws.SetReadLimit(MaxMessage)
				var b []byte
				_, b, err = ws.Read(r.Context())
				if err == nil && !bytes.Equal(b, payload) {
					err = errors.New("compressed payload changed")
				}
			}
			result <- err
		}))
		t.Cleanup(srv.Close)
		var counts wireTotals
		client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := (&net.Dialer{}).DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			return &wireCounter{c, &counts}, nil
		}}}
		var ws *websocket.Conn
		var err error
		if i == 0 {
			ws, _, err = websocket.Dial(t.Context(), srv.URL, &websocket.DialOptions{HTTPClient: client, CompressionMode: websocket.CompressionContextTakeover})
		} else {
			ws, err = Dial(t.Context(), srv.URL, "test", client)
		}
		requireNoError(t, err)
		handshake, header := counts.snapshot()
		err = ws.Write(t.Context(), websocket.MessageText, payload)
		writes, wireBytes := counts.snapshot()
		calls[i], size[i] = writes-handshake, wireBytes-header
		ws.CloseNow()
		requireNoError(t, err)
		requireNoError(t, <-result)
	}
	if size[0] != size[1] || size[1] >= int64(len(payload)) || calls[1] >= calls[0] {
		t.Fatalf("bytes %v, socket writes %v", size, calls)
	}
	t.Logf("%d compressed wire bytes, socket writes %d to %d", size[1], calls[0], calls[1])
}
