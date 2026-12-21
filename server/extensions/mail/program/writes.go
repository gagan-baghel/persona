package program

import (
	"sync"

	"github.com/nwverse/persona/sdk/go/ext"
)

// The host owns approval and the durable sent ledger. During a single
// session, concurrent deliveries of a request share even an unknown outcome.
// Keep the last 256 finished requests, as in the connector protocol server.
type writes[T any] struct {
	mu       sync.Mutex
	requests map[string]func() (T, error)
	finished []string
}

func (w *writes[T]) do(id string, run func() (T, error)) (T, error) {
	if id == "" {
		var empty T
		return empty, ext.Unsupported("request_id required")
	}
	w.mu.Lock()
	if w.requests == nil {
		w.requests = make(map[string]func() (T, error))
	}
	f := w.requests[id]
	if f == nil {
		f = sync.OnceValues(func() (T, error) {
			result, err := run()
			w.mu.Lock()
			defer w.mu.Unlock()
			w.finished = append(w.finished, id)
			if len(w.finished) > 256 {
				delete(w.requests, w.finished[0])
				w.finished = w.finished[1:]
			}
			return result, err
		})
		w.requests[id] = f
	}
	w.mu.Unlock()
	return f()
}
