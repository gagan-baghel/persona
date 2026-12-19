package herdrcore

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/host"
)

func TestObservedScreenNormalizesPTY(t *testing.T) {
	s := newObservedScreen(12, 3)
	defer s.close()
	// First paint split inside both a UTF-8 character and its final mode.
	paint := []byte("\x18\x1b[2J\x1b[H\x1b[31m你好\x1b[0m\x1b[?9001l") // i18n-ignore
	for _, b := range paint[:len(paint)-1] {
		s.write([]byte{b})
	}
	if s.ready {
		t.Fatal("accepted an incomplete paint")
	}
	s.write(paint[len(paint)-1:])
	if !s.ready || !strings.Contains(s.ansi(), "你好") || !strings.Contains(s.ansi(), "\x1b[31m") {
		t.Fatalf("paint: %q ready=%v", s.ansi(), s.ready)
	} // i18n-ignore
	// Insert/delete characters, a scrolling region and alternate screen are
	// interpreted on the node, not leaked as unsupported mobile VT commands.
	s.write([]byte("\x1b[?1049h\x1b[Habc\x1b[2D\x1b[@X\x1b[6n"))
	if !strings.Contains(s.ansi(), "aXbc") {
		t.Fatalf("insert: %q", s.ansi())
	}
	if strings.Contains(s.redraw(), "\x1b[@") || strings.Contains(s.redraw(), "\x1b[6n") {
		t.Fatal("raw PTY controls escaped normalization")
	}
	s.write([]byte("\x1b[?1049l"))
	if !strings.Contains(s.ansi(), "你好") {
		t.Fatalf("main screen lost: %q", s.ansi())
	} // i18n-ignore
	s.resize(8, 2)
	if s.ready {
		t.Fatal("resize must await replacement paint")
	}
}

func TestObservedScreenIgnoresWindowTitles(t *testing.T) {
	for _, tt := range []struct{ name, title string }{
		{"first paint", "\x1b]2;看海\x1b\\"},   // i18n-ignore
		{"bell terminator", "\x1b]0;看海\x07"}, // i18n-ignore
		{"C1 controls", "\x9d1;看海\x9c"},      // i18n-ignore
		{"canceled title", "\x1b]2;看海\x18"},  // i18n-ignore
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newObservedScreen(16, 3)
			defer s.close()
			s.write([]byte("\x1b[H❯ \x1b[1;3H"))
			for _, b := range []byte(tt.title) {
				s.write([]byte{b})
			}
			s.write([]byte("\x1b[?9001l"))
			if !s.ready || strings.Contains(s.ansi(), "海") { // i18n-ignore
				t.Fatalf("window title changed the input box: %q ready=%v", s.ansi(), s.ready)
			}
			s.write([]byte("\x1b[32m板\x1b[0m"))           // i18n-ignore
			if !strings.Contains(s.ansi(), "\x1b[32m板") { // i18n-ignore
				t.Fatalf("lost actual input or its color: %q", s.ansi())
			}
		})
	}
}

func TestObserveFramedCreditsResizeAndClose(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	_ = client.SetDeadline(time.Now().Add(3 * time.Second))
	_ = server.SetDeadline(time.Now().Add(3 * time.Second))
	errors := make(chan error, 1)
	go func() {
		fail := func(err error) { errors <- err }
		f, err := readFrame(server)
		if err != nil {
			fail(err)
			return
		}
		// The wire request must be passive, with no history scrolling.
		var raw map[string]any
		_ = json.Unmarshal(f.data, &raw)
		p := raw["params"].(map[string]any)
		if p["observe"] != true || p["resize_notifications"] != true || p["history"] != float64(0) || f.channel != 0 {
			fail(io.ErrUnexpectedEOF)
			return
		}
		err = writeFrame(server, wireFrame{data: []byte(`{"jsonrpc":"2.0","id":2,"result":{"channel":7,"resize_notifications":true,"terminal":{"cols":80,"rows":24}}}`)})
		if err != nil {
			fail(err)
			return
		}
		for _, size := range [][2]uint16{{80, 24}, {40, 12}} {
			var dims [4]byte
			binary.LittleEndian.PutUint16(dims[:], size[0])
			binary.LittleEndian.PutUint16(dims[2:], size[1])
			if err := writeFrame(server, wireFrame{7, streamResize, dims[:]}); err != nil {
				fail(err)
				return
			}
			paint := []byte("\x18\x1b[2J\x1b[H\x1b[32mready\x1b[0m\x1b[?9001l")
			if err := writeFrame(server, wireFrame{7, streamData, paint}); err != nil {
				fail(err)
				return
			}
			credit, err := readFrame(server)
			if err != nil {
				fail(err)
				return
			}
			if credit.channel != 7 || credit.kind != streamCredit || len(credit.data) != 4 || int(binary.LittleEndian.Uint32(credit.data)) != len(paint) {
				fail(io.ErrUnexpectedEOF)
				return
			}
		}
		fail(writeFrame(server, wireFrame{7, streamClose, nil}))
	}()
	var frames []host.Frame
	err := observeFramed(context.Background(), client, client, "t1", func(f host.Frame, _ string) { frames = append(frames, f) })
	if err != io.EOF {
		t.Fatalf("Observe = %v", err)
	}
	if err := <-errors; err != nil {
		t.Fatal(err)
	}
	if len(frames) != 2 || frames[0].Width != 80 || frames[1].Width != 40 || frames[1].Height != 12 || frames[1].Seq != 2 || !frames[1].Full {
		t.Fatalf("frames: %+v", frames)
	}
	b, _ := base64.StdEncoding.DecodeString(frames[1].Data)
	if !bytes.Contains(b, []byte("ready")) || !bytes.Contains(b, []byte("\x1b[32m")) {
		t.Fatalf("redraw: %q", b)
	}
}

func TestReadFrameRejectsOversizeAndTruncation(t *testing.T) {
	var h [9]byte
	binary.LittleEndian.PutUint32(h[5:], maxPayload+1)
	if _, err := readFrame(bytes.NewReader(h[:])); err == nil {
		t.Fatal("oversized frame accepted")
	}
	binary.LittleEndian.PutUint32(h[5:], 4)
	if _, err := readFrame(bytes.NewReader(h[:])); err == nil {
		t.Fatal("truncated frame accepted")
	}
}
