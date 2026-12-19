package memrecall

import "context"

// cacheReadToken identifies the source generation and invalidation epoch that
// a read started with. A result may commit only while both still match.
type cacheReadToken struct {
	generation   uint64
	invalidation uint64
}

func captureCacheReadToken(generation, invalidation uint64) cacheReadToken {
	return cacheReadToken{generation: generation, invalidation: invalidation}
}

// cacheReadTokenChangedLocked compares a completed read with the latest source
// state. The caller holds c.mu, which also protects the invalidation counter.
func (c *BatchCache[T]) cacheReadTokenChangedLocked(token cacheReadToken) bool {
	return token.generation != c.gen() || token.invalidation != c.inv
}

// rescheduleStaleReadLocked discards a superseded result without touching the
// cached batch or failure state. It coalesces any pending notification into one
// replacement read and retains the existing cancellation behavior.
func (c *BatchCache[T]) rescheduleStaleReadLocked(ctx context.Context) (context.Context, cacheReadToken, chan struct{}) {
	nextCtx := ctx
	if c.pendingCtx != nil {
		nextCtx = c.pendingCtx
	}
	c.pendingRefresh = false
	c.pendingCtx = nil
	if nextCtx == nil || nextCtx.Err() != nil {
		c.reading = nil
		return nil, cacheReadToken{}, nil
	}
	nextDone := make(chan struct{})
	c.reading = nextDone
	return nextCtx, captureCacheReadToken(c.gen(), c.inv), nextDone
}
