package resident

import "sync/atomic"

// Owner is the stable routing handle of one live process.
//
// A resident process stores the process-long shared Router in an Owner; every
// reconnect rebinds that one Router to the new Connection, so the process keeps
// routing to the active generation without a per-process rewrite (#34694). A
// standalone Node (#4259) gives the process a private Router. Owner is safe for
// concurrent use and its zero value loads the zero Connection.
type Owner[C any] struct {
	r atomic.Pointer[Router[C]]
}

// Bind points the owner at shared when non-nil and binds that router to c; when
// shared is nil it installs a fresh private router bound to c.
func (o *Owner[C]) Bind(c C, shared *Router[C]) {
	if shared != nil {
		o.r.Store(shared)
		shared.Bind(c)
		return
	}
	r := NewRouter[C]()
	o.r.Store(r)
	r.Bind(c)
}

// Store installs r as the owner's router.
func (o *Owner[C]) Store(r *Router[C]) { o.r.Store(r) }

// Share installs shared as the owner's router and binds it to c only for its
// first use. The first birth or restore of a Resident process therefore resolves
// to its Node immediately (matching a per-process bind), and concurrent first
// users agree on one generation; every later reconnect rebinds the same Router
// exactly once in adopt via Bind, so a birth on an already bound generation
// never moves routing backwards.
func (o *Owner[C]) Share(c C, shared *Router[C]) {
	o.r.Store(shared)
	if shared != nil {
		shared.BindOnce(c)
	}
}

// Router returns the current router, or nil before binding.
func (o *Owner[C]) Router() *Router[C] { return o.r.Load() }

// Load returns the Connection the current router binds, or the zero value.
func (o *Owner[C]) Load() C {
	if r := o.r.Load(); r != nil {
		return r.Load()
	}
	var zero C
	return zero
}
