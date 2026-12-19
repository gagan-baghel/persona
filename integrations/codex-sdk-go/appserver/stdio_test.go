package appserver

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"testing"
	"time"
)

// TestStdioTransportOverPipe exercises the real line transport over os.Pipe
// ends the way a subprocess stdin/stdout pair is wired.
func TestStdioTransportOverPipe(t *testing.T) {
	// Client side writes to inW; the fake server reads inR. Server writes to
	// outW; the client reads outR.
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer inR.Close()
	defer inW.Close()
	defer outR.Close()
	defer outW.Close()

	clientTr := NewStdioTransport(outR, inW)
	c := NewClient(clientTr)
	runErr := make(chan error, 1)
	go func() { runErr <- c.Run() }()

	// Issue the call first, then act as the fake server reading the request.
	callErr := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		callErr <- c.Call(ctx, MethodInitialize, InitializeParams{ClientInfo: ClientInfo{Name: "t", Version: "1"}}, nil)
	}()

	serverR := NewStdioTransport(inR, outW)
	line, err := serverR.ReadFrame()
	if err != nil {
		t.Fatal(err)
	}
	var req Request
	if err := json.Unmarshal(line, &req); err != nil {
		t.Fatal(err)
	}
	if req.Method != MethodInitialize {
		t.Fatalf("method = %q", req.Method)
	}
	resp := Response{JSONRPC: JSONRPCVersion, ID: req.ID, Result: json.RawMessage(`{}`)}
	b, _ := json.Marshal(resp)
	if err := serverR.WriteFrame(b); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-callErr:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("call did not return")
	}
	// Close the server write end so the client read loop observes EOF.
	_ = outW.Close()
	_ = c.Close()
	select {
	case err := <-runErr:
		// EOF is the clean shutdown; ErrClosed may race with Close.
		if err != nil && err != io.EOF && err != ErrClosed {
			t.Fatalf("run err = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("run loop did not stop")
	}
}

// TestStdioTransportSkipsBlankAndOversizedFrames checks framing edge cases.
func TestStdioTransportSkipsBlankLines(t *testing.T) {
	r, w := io.Pipe()
	tr := NewStdioTransport(r, io.Discard)
	go func() {
		_, _ = w.Write([]byte("\n   \n"))
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","method":"ping"}` + "\n"))
	}()
	line, err := tr.ReadFrame()
	if err != nil {
		t.Fatal(err)
	}
	var n Notification
	if err := json.Unmarshal(line, &n); err != nil || n.Method != "ping" {
		t.Fatalf("line=%s err=%v", line, err)
	}
}
