package routinecheck

import (
	"context"
	"sync"
	"time"
)

type approvalKey struct {
	machine string
	session string
	check   string
}

type approvalCall struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	allowed bool
	err     error
}

// ApprovalBook deduplicates concurrent in-flight run_if approval cards for identical requests.
// The zero ApprovalBook is ready to use.
type ApprovalBook struct {
	mu    sync.Mutex
	calls map[approvalKey]*approvalCall
}

// Wait shares an approval only while its owner request is still in flight. The shared context retains the first
// caller's values but not its cancellation; the last cancelled waiter withdraws the request for everyone.
func (b *ApprovalBook) Wait(ctx context.Context, machine, session, check string, waitFor time.Duration, ask func(context.Context) (bool, error)) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	key := approvalKey{machine: machine, session: session, check: check}
	b.mu.Lock()
	if b.calls == nil {
		b.calls = map[approvalKey]*approvalCall{}
	}
	call := b.calls[key]
	if call == nil {
		sharedCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), waitFor)
		call = &approvalCall{done: make(chan struct{}), cancel: cancel}
		b.calls[key] = call
		go b.run(key, call, sharedCtx, ask)
	}
	call.waiters++
	b.mu.Unlock()

	select {
	case <-call.done:
		return call.allowed, call.err
	case <-ctx.Done():
		b.leave(key, call)
		return false, ctx.Err()
	}
}

// Waiters reports the total number of callers currently waiting on in-flight approvals.
func (b *ApprovalBook) Waiters() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	total := 0
	for _, call := range b.calls {
		total += call.waiters
	}
	return total
}

func (b *ApprovalBook) run(key approvalKey, call *approvalCall, ctx context.Context, ask func(context.Context) (bool, error)) {
	defer call.cancel()
	allowed, err := ask(ctx)
	b.mu.Lock()
	if b.calls[key] == call {
		delete(b.calls, key)
	}
	call.allowed, call.err = allowed, err
	close(call.done)
	b.mu.Unlock()
}

func (b *ApprovalBook) leave(key approvalKey, call *approvalCall) {
	var cancel context.CancelFunc
	b.mu.Lock()
	if b.calls[key] == call {
		call.waiters--
		if call.waiters == 0 {
			delete(b.calls, key)
			cancel = call.cancel
		}
	}
	b.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}
