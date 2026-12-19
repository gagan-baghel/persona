package devicelist

import (
	"context"
	"sync"
)

type snapshot[T any] struct {
	reply  T
	err    error
	cached bool
}

// Memo shares an inventory within a request. Its zero value starts without a snapshot.
type Memo[T any] struct {
	once      sync.Once
	first     snapshot[T]
	checkOnce sync.Once
	checked   snapshot[T]
}

// SeededMemo shares an inventory already read by the caller.
func SeededMemo[T any](reply T) *Memo[T] {
	m := &Memo[T]{}
	m.once.Do(func() { m.first.reply = reply })
	return m
}

// Read reuses a fetched snapshot across the request. If LiveContext is used after a
// cache hit, it shares one recheck instead. An ordinary display read keeps its original view.
func (m *Memo[T]) Read(ctx context.Context, c *Cache[T], fetch func(context.Context) (T, error)) (T, error) {
	m.once.Do(func() { m.first.reply, m.first.err, m.first.cached = c.read(ctx, fetch) })
	if !m.first.cached || ctx.Value(cachedDevicesKey{}) == true {
		return m.first.reply, m.first.err
	}
	m.checkOnce.Do(func() { m.checked.reply, m.checked.err = c.Read(ctx, fetch) })
	return m.checked.reply, m.checked.err
}
