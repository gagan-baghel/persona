// Package acceptloop serves listeners with bounded backoff after transient Accept errors.
package acceptloop

import (
	"context"
	"errors"
	"net"
	"time"
)

const (
	backoffMin = 5 * time.Millisecond
	backoffMax = time.Second
)

// Run dispatches connections until cancellation or listener closure, backing off across consecutive errors.
func Run(ctx context.Context, ln net.Listener, logf func(format string, args ...any), handle func(net.Conn)) {
	var wait time.Duration
	for ctx.Err() == nil {
		c, err := ln.Accept()
		if ctx.Err() != nil {
			if err == nil {
				_ = c.Close()
			}
			return
		}
		if err == nil {
			wait = 0
			handle(c)
			continue
		}
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if wait == 0 {
			logf("accept on %s: %v; retrying", ln.Addr(), err)
		}
		wait = min(max(2*wait, backoffMin), backoffMax)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}
