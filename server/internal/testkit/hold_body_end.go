package testkit

import (
	"io"
	"net/http"
	"sync"
	"time"
)

// HoldBodyEnd serves next with the end of each request body held back: a read past the body's last byte waits until
// the answer has started on the connection (or 10 s, so a handler that never answers is slow, not hung). That is an
// order a busy machine may run a reverse proxy in, made certain. The proxy's transport reads a body up to its length and
// then once more to see it end (net/http transfer.go), and the upstream may answer in between; Go's HTTP/1 server
// closes a request's unread body as the answer's first bytes go out unless the handler enabled full duplex, so the
// second read fails and the transport drops the upstream connection with the answer half sent:
// docs/lessons/server.md, "A reverse proxy behind an HTTP/1 server enables full duplex".
//
// The answer has started once its first Write has reached this outermost writer: HoldBodyEnd flushes the server's
// writer itself then, so the hold does not depend on a Flush passing down every wrapper in between.
func HoldBodyEnd(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fw := &answerStart{ResponseWriter: w, started: make(chan struct{})}
		defer fw.done()
		if r.ContentLength > 0 {
			r.Body = &heldEnd{ReadCloser: r.Body, left: r.ContentLength, started: fw.started}
		}
		next.ServeHTTP(fw, r)
	})
}

// answerStart closes started once the answer is on the connection (flushed after its first Write, or flushed by the
// handler), or the handler has returned.
type answerStart struct {
	http.ResponseWriter
	once    sync.Once
	started chan struct{}
}

func (w *answerStart) done() { w.once.Do(func() { close(w.started) }) }

func (w *answerStart) Write(b []byte) (int, error) {
	n, err := w.ResponseWriter.Write(b)
	_ = http.NewResponseController(w.ResponseWriter).Flush()
	w.done()
	return n, err
}

func (w *answerStart) Flush() {
	_ = http.NewResponseController(w.ResponseWriter).Flush()
	w.done()
}

// Unwrap lets http.ResponseController reach the server's own writer (full duplex, deadlines, hijacking).
func (w *answerStart) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// heldEnd passes a body through and holds any read after its last byte until started.
type heldEnd struct {
	io.ReadCloser
	left    int64
	started <-chan struct{}
}

func (b *heldEnd) Read(p []byte) (int, error) {
	if b.left <= 0 {
		t := time.NewTimer(10 * time.Second)
		select {
		case <-b.started:
		case <-t.C:
		}
		t.Stop()
	}
	n, err := b.ReadCloser.Read(p)
	b.left -= int64(n)
	return n, err
}
