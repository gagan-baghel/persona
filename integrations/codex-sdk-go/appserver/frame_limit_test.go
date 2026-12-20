package appserver

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"
)

// frameLimitTestFrame is a valid JSON-RPC response line well above the small
// limits used below.
func frameLimitTestFrame() []byte {
	return []byte(`{"jsonrpc":"2.0","id":1,"result":"` + strings.Repeat("a", 400) + `"}` + "\n")
}

// TestWithMaxFrameBytesPropagatesToTransport proves the option reaches the
// stdio transport's line reader instead of being stored on the client only.
func TestWithMaxFrameBytesPropagatesToTransport(t *testing.T) {
	tr := NewStdioTransport(bytes.NewReader(nil), io.Discard)
	c := NewClient(tr, WithMaxFrameBytes(128))

	st, ok := tr.(*stdioTransport)
	if !ok {
		t.Fatalf("transport = %T, want *stdioTransport", tr)
	}
	if st.maxLine != 128 {
		t.Fatalf("transport maxLine = %d, want 128 (option did not propagate)", st.maxLine)
	}
	if c.maxFrame != 128 {
		t.Fatalf("client maxFrame = %d, want 128", c.maxFrame)
	}
}

// TestWithMaxFrameBytesIgnoresNonPositive keeps the built-in default when the
// option is unset or invalid.
func TestWithMaxFrameBytesIgnoresNonPositive(t *testing.T) {
	for _, n := range []int{0, -1} {
		tr := NewStdioTransport(bytes.NewReader(nil), io.Discard)
		NewClient(tr, WithMaxFrameBytes(n))
		st := tr.(*stdioTransport)
		if st.maxLine != defaultMaxFrameBytes {
			t.Fatalf("WithMaxFrameBytes(%d) set maxLine = %d, want default %d", n, st.maxLine, defaultMaxFrameBytes)
		}
	}

	tr := NewStdioTransport(bytes.NewReader(nil), io.Discard)
	NewClient(tr)
	if tr.(*stdioTransport).maxLine != defaultMaxFrameBytes {
		t.Fatal("default client did not keep the transport default")
	}
}

// TestMaxFrameBytesShrinkAndGrowEnforced feeds one real frame under a tight
// limit (must be rejected) and a loose limit (must be accepted), proving the
// configured value is what the reader enforces in both directions.
func TestMaxFrameBytesShrinkAndGrowEnforced(t *testing.T) {
	frame := frameLimitTestFrame()

	t.Run("small limit rejects oversized real frame", func(t *testing.T) {
		tr := NewStdioTransport(bytes.NewReader(frame), io.Discard)
		NewClient(tr, WithMaxFrameBytes(64))
		_, err := tr.ReadFrame()
		if err == nil {
			t.Fatal("ReadFrame accepted a frame larger than the configured 64 bytes")
		}
		if !strings.Contains(err.Error(), "exceeds") {
			t.Fatalf("err = %v, want frame-exceeds error", err)
		}
	})

	t.Run("large limit accepts same frame", func(t *testing.T) {
		tr := NewStdioTransport(bytes.NewReader(frame), io.Discard)
		NewClient(tr, WithMaxFrameBytes(4096))
		line, err := tr.ReadFrame()
		if err != nil {
			t.Fatalf("ReadFrame with 4096-byte limit: %v", err)
		}
		if !bytes.Contains(line, []byte(strings.Repeat("a", 400))) {
			t.Fatalf("frame payload truncated: %d bytes", len(line))
		}
	})
}

// TestClientRunStopsOnOversizedFrame exercises the full read loop: a real
// oversized frame written to the transport makes Run return the limit error.
func TestClientRunStopsOnOversizedFrame(t *testing.T) {
	r, w := io.Pipe()
	tr := NewStdioTransport(r, io.Discard)
	c := NewClient(tr, WithMaxFrameBytes(64))

	runErr := make(chan error, 1)
	go func() { runErr <- c.Run() }()

	frame := []byte(`{"jsonrpc":"2.0","id":1,"result":"` + strings.Repeat("x", 300) + `"}` + "\n")
	if _, err := w.Write(frame); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-runErr:
		if err == nil || !strings.Contains(err.Error(), "exceeds") {
			t.Fatalf("Run err = %v, want frame-exceeds error", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not stop when the frame exceeded WithMaxFrameBytes")
	}

	_ = w.Close()
	_ = c.Close()
}
