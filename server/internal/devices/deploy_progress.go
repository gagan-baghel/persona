package devices

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// idleContext wraps a cancel-cause context so that an inactivity timeout surfaces context.DeadlineExceeded
// from Err(), while parent cancellation preserves the parent's own error.
type idleContext struct {
	context.Context
	timedOut *atomic.Bool
}

func (c idleContext) Err() error {
	if c.timedOut.Load() {
		return context.DeadlineExceeded
	}
	return c.Context.Err()
}

// newIdleContext returns a context derived from parent that expires with context.DeadlineExceeded if touch is
// not called within idle. Calling touch resets the timer. stop always releases the timer and cancels the context.
func newIdleContext(parent context.Context, idle time.Duration) (context.Context, func(), func()) {
	if idle <= 0 {
		ctx, cancel := context.WithCancel(parent)
		return ctx, func() {}, cancel
	}
	inner, cancel := context.WithCancelCause(parent)
	timedOut := &atomic.Bool{}
	var mu sync.Mutex
	stopped := false
	timer := time.AfterFunc(idle, func() {
		mu.Lock()
		if !stopped && parent.Err() == nil {
			stopped = true
			timedOut.Store(true)
			cancel(context.DeadlineExceeded)
		}
		mu.Unlock()
	})
	stopParent := context.AfterFunc(parent, func() {
		mu.Lock()
		if !stopped {
			stopped = true
			timer.Stop()
		}
		mu.Unlock()
	})
	touch := func() {
		mu.Lock()
		if !stopped {
			timer.Reset(idle)
		}
		mu.Unlock()
	}
	stop := func() {
		stopParent()
		mu.Lock()
		if !stopped {
			stopped = true
			timer.Stop()
		}
		mu.Unlock()
		cancel(nil)
	}
	return idleContext{Context: inner, timedOut: timedOut}, touch, stop
}

type progressReader struct {
	r          io.Reader
	onProgress func()
}

func (p progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if n > 0 && p.onProgress != nil {
		p.onProgress()
	}
	return n, err
}

type progressConn struct {
	net.Conn
	onProgress func()
}

func (c progressConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if n > 0 && c.onProgress != nil {
		c.onProgress()
	}
	return n, err
}

func (c progressConn) Write(b []byte) (int, error) {
	written := 0
	for len(b) > 0 {
		n, err := c.Conn.Write(b[:min(len(b), activityChunk)])
		written += n
		if n > 0 && c.onProgress != nil {
			c.onProgress()
		}
		if err != nil {
			return written, err
		}
		b = b[n:]
	}
	return written, nil
}

type idleRoundTripper struct {
	base http.RoundTripper
	idle time.Duration
}

func (t idleRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	parent := req.Context()
	rctx, touch, stop := newIdleContext(parent, t.idle)
	resp, err := t.base.RoundTrip(req.Clone(rctx))
	if err != nil {
		timedOut := errors.Is(rctx.Err(), context.DeadlineExceeded) && parent.Err() == nil
		stop()
		if timedOut {
			return nil, context.DeadlineExceeded
		}
		return nil, err
	}
	touch()
	resp.Body = &idleReadCloser{ReadCloser: resp.Body, parent: parent, rctx: rctx, touch: touch, stop: stop}
	return resp, nil
}

type idleReadCloser struct {
	io.ReadCloser
	parent context.Context
	rctx   context.Context
	touch  func()
	stop   func()
	once   sync.Once
}

func (r *idleReadCloser) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	if n > 0 {
		r.touch()
	}
	if err != nil && errors.Is(r.rctx.Err(), context.DeadlineExceeded) && r.parent.Err() == nil {
		return n, context.DeadlineExceeded
	}
	return n, err
}

func (r *idleReadCloser) Close() error {
	err := r.ReadCloser.Close()
	r.once.Do(r.stop)
	return err
}

// idleHTTPClient clones base with no total wall-clock Client.Timeout and bounds both header arrival and
// response-body reads by inactivity (idle), so slow downloads that keep moving bytes are never cut off.
func idleHTTPClient(base *http.Client, idle time.Duration) *http.Client {
	cp := *base
	cp.Timeout = 0
	tr := cp.Transport
	if tr == nil {
		tr = http.DefaultTransport
	}
	cp.Transport = idleRoundTripper{base: tr, idle: idle}
	return &cp
}
