package herdrcore

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/host"
)

const (
	streamData   = 0
	streamCredit = 1
	streamClose  = 2
	streamResize = 3
	maxPayload   = 16 << 20
)

// A passive viewer needs resize notifications to track the desktop's grid.
func observerSupport(ctx context.Context, conn net.Conn, r *bufio.Reader, id int64) (bool, error) {
	var hello struct {
		Features []string `json:"features"`
	}
	if err := requestReply(ctx, conn, r, id, "hello", nil, &hello); err != nil {
		// A core that rejects hello can still provide events and plain screens.
		var rpcErr *Error
		if errors.As(err, &rpcErr) {
			return false, nil
		}
		return false, err
	}
	return slices.Contains(hello.Features, "framed") && slices.Contains(hello.Features, "attach") &&
		slices.Contains(hello.Features, "resize_notifications"), nil
}

type wireFrame struct {
	channel uint32
	kind    byte
	data    []byte
}

func readFrame(r io.Reader) (wireFrame, error) {
	var h [9]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return wireFrame{}, err
	}
	n := binary.LittleEndian.Uint32(h[5:])
	if n > maxPayload {
		return wireFrame{}, fmt.Errorf("herdr-core: frame exceeds %d bytes", maxPayload)
	}
	f := wireFrame{channel: binary.LittleEndian.Uint32(h[:]), kind: h[4], data: make([]byte, int(n))}
	_, err := io.ReadFull(r, f.data)
	return f, err
}

func writeFrame(w io.Writer, f wireFrame) error {
	b := make([]byte, 9+len(f.data))
	binary.LittleEndian.PutUint32(b, f.channel)
	b[4] = f.kind
	binary.LittleEndian.PutUint32(b[5:], uint32(len(f.data)))
	copy(b[9:], f.data)
	_, err := io.Copy(w, bytes.NewReader(b))
	return err
}

// Observe uses an observer only: no input, focus or resize frames ever go to the
// core. Cancellation closes the connection even while it is idle.
func (c *Client) Observe(ctx context.Context, terminal string, fn func(host.Frame)) error {
	return c.observe(ctx, terminal, func(f host.Frame, _ string) { fn(f) })
}

func (c *Client) observe(ctx context.Context, terminal string, fn func(host.Frame, string)) error {
	conn, err := c.dial(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	_ = conn.SetDeadline(time.Now().Add(callTimeout))
	r := bufio.NewReader(conn)
	if err := writeRequest(conn, 1, "hello", map[string]any{"framed": true}); err != nil {
		return err
	}
	line, err := readLine(r, maxLine)
	if err != nil {
		return err
	}
	var hello response
	if err := json.Unmarshal(line, &hello); err != nil {
		return err
	}
	if err := hello.decode(nil); err != nil {
		return err
	}
	return observeFramed(ctx, conn, r, terminal, fn)
}

func observeFramed(ctx context.Context, conn net.Conn, r io.Reader, terminal string, fn func(host.Frame, string)) error {
	request, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 2, "method": "terminal.attach", "params": map[string]any{
		"terminal": terminal, "observe": true, "resize_notifications": true, "history": 0, "cols": 1, "rows": 1,
	}})
	if err := writeFrame(conn, wireFrame{kind: streamData, data: request}); err != nil {
		return err
	}
	// The core pauses the stream until its attach reply has been queued.
	f, err := readFrame(r)
	if err != nil {
		return err
	}
	if f.channel != 0 || f.kind != streamData {
		return errors.New("herdr-core: expected attach reply")
	}
	var reply response
	if err := json.Unmarshal(f.data, &reply); err != nil {
		return err
	}
	var attached struct {
		Channel             uint32   `json:"channel"`
		ResizeNotifications bool     `json:"resize_notifications"`
		Terminal            Terminal `json:"terminal"`
	}
	if err := reply.decode(&attached); err != nil {
		return err
	}
	if attached.Channel == 0 || !attached.ResizeNotifications {
		return errors.New("unsupported: herdr-core observer size notifications unavailable")
	}
	if !validGrid(attached.Terminal.Cols, attached.Terminal.Rows) {
		return errors.New("herdr-core: invalid terminal grid")
	}
	screen := newObservedScreen(attached.Terminal.Cols, attached.Terminal.Rows)
	defer screen.close()
	var seq int64
	for {
		f, err := readFrame(r)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		if f.channel != attached.Channel {
			continue
		}
		switch f.kind {
		case streamResize:
			if len(f.data) != 4 {
				return errors.New("herdr-core: invalid resize frame")
			}
			w, h := int(binary.LittleEndian.Uint16(f.data)), int(binary.LittleEndian.Uint16(f.data[2:]))
			if !validGrid(w, h) {
				return errors.New("herdr-core: invalid resize grid")
			}
			screen.resize(w, h)
		case streamData:
			screen.write(f.data)
			var credit [4]byte
			binary.LittleEndian.PutUint32(credit[:], uint32(len(f.data)))
			if err := writeFrame(conn, wireFrame{attached.Channel, streamCredit, credit[:]}); err != nil {
				return err
			}
			if screen.ready {
				_ = conn.SetDeadline(time.Time{}) // only the handshake/first paint needs a deadline
				seq++
				fn(host.Frame{Seq: seq, Full: true, Width: screen.vt.Width(), Height: screen.vt.Height(), Data: base64.StdEncoding.EncodeToString([]byte(screen.redraw()))}, screen.ansi())
			}
		case streamClose:
			return io.EOF
		}
	}
}

// ReadANSI takes the first complete colored paint, then detaches. It never
// requests history (which would scroll a full-screen application).
func (c *Client) ReadANSI(ctx context.Context, terminal string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	var text string
	err := c.observe(ctx, terminal, func(_ host.Frame, ansi string) {
		if text != "" {
			return
		}
		text = ansi
		cancel()
	})
	if text != "" {
		return text, nil
	}
	return "", err
}
