// Package roundread memoizes immutable display reads within one projection round. A round is request- or build-scoped;
// values must never be reused across a write/CAS boundary or handed to dispatch.
//
//persona:layer library
package roundread

import (
	"context"
	"sync"
)

type state struct {
	mu    sync.Mutex
	slots map[string]*slot
}

type slot struct {
	once  sync.Once
	value any
	err   error
}

type key struct{}

// With installs an empty round memo. A context that already carries one is unchanged, so nested projections share it.
func With(ctx context.Context) context.Context {
	if ctx.Value(key{}) != nil {
		return ctx
	}
	return context.WithValue(ctx, key{}, &state{slots: map[string]*slot{}})
}

// Do runs fetch once for name in this round and shares its value and error with every caller. Without With it simply
// calls fetch, which keeps background and test contexts safe. Concurrent first callers share one fetch.
func Do[T any](ctx context.Context, name string, fetch func() (T, error)) (T, error) {
	st, ok := ctx.Value(key{}).(*state)
	if !ok {
		return fetch()
	}
	st.mu.Lock()
	sl := st.slots[name]
	if sl == nil {
		sl = &slot{}
		st.slots[name] = sl
	}
	st.mu.Unlock()
	sl.once.Do(func() { sl.value, sl.err = fetch() })
	value, _ := sl.value.(T)
	return value, sl.err
}
