package testkit

import (
	"bufio"
	"net"
	"net/http"
	"net/http/httptest"
)

// PipeTransport serves an HTTP handler over an in-memory pipe for WebSocket upgrade tests.
type PipeTransport http.HandlerFunc

func (h PipeTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	client, server := net.Pipe()
	return h.RoundTripPipe(r, client, server)
}

// RoundTripPipe uses a provided pair to model other transport behavior during the upgrade.
func (h PipeTransport) RoundTripPipe(r *http.Request, client, server net.Conn) (*http.Response, error) {
	w := &pipeWriter{ResponseRecorder: httptest.NewRecorder(), conn: server, ready: make(chan struct{})}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer server.Close()
		h(w, r)
	}()
	select {
	case <-w.ready:
		return &http.Response{StatusCode: w.Code, Header: w.Header().Clone(), Body: client}, nil
	case <-done:
		_ = client.Close()
		return w.Result(), nil
	}
}

type pipeWriter struct {
	*httptest.ResponseRecorder
	conn  net.Conn
	ready chan struct{}
}

func (w *pipeWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	close(w.ready)
	return w.conn, bufio.NewReadWriter(bufio.NewReader(w.conn), bufio.NewWriter(w.conn)), nil
}
