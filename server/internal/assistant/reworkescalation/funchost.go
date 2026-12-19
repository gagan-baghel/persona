package reworkescalation

import (
	"context"
	"errors"
)

// NewFuncHost builds a Host from root closures over the existing Service continuation/dispatch/event primitives.
// The implementation and its dependency fields stay unexported so this new component adds no exported-field record
// to the domain ratchet. Nil capabilities are treated as unsupported.
func NewFuncHost(
	dispatch func(ctx context.Context, todoID string) (tier, launcher, model, effort string, candidate, of int, levels []string, ok bool),
	continueFn func(ctx context.Context, todoID, machine, launcher, model, effort, tier, prompt, action string, nextIndex, round int) error,
	emit func(ctx context.Context, detail map[string]any),
	toOwner func(ctx context.Context, todoID, reason string) error,
) Host {
	return funcHost{dispatch: dispatch, continueFn: continueFn, emit: emit, toOwner: toOwner}
}

type funcHost struct {
	dispatch   func(ctx context.Context, todoID string) (tier, launcher, model, effort string, candidate, of int, levels []string, ok bool)
	continueFn func(ctx context.Context, todoID, machine, launcher, model, effort, tier, prompt, action string, nextIndex, round int) error
	emit       func(ctx context.Context, detail map[string]any)
	toOwner    func(ctx context.Context, todoID, reason string) error
}

func (h funcHost) ReworkDispatch(ctx context.Context, todoID string) (string, string, string, string, int, int, []string, bool) {
	if h.dispatch == nil {
		return "", "", "", "", 0, 0, nil, false
	}
	return h.dispatch(ctx, todoID)
}

func (h funcHost) ReworkContinuation(ctx context.Context, todoID, machine, launcher, model, effort, tier, prompt, action string, nextIndex, round int) (string, string, error) {
	if h.continueFn == nil {
		return "", "", errors.New("rework continuation is unavailable")
	}
	return model, effort, h.continueFn(ctx, todoID, machine, launcher, model, effort, tier, prompt, action, nextIndex, round)
}

func (h funcHost) ReworkEmit(ctx context.Context, detail map[string]any) {
	if h.emit != nil {
		h.emit(ctx, detail)
	}
}

func (h funcHost) ReworkHandToOwner(ctx context.Context, todoID, reason string) error {
	if h.toOwner == nil {
		return nil
	}
	return h.toOwner(ctx, todoID, reason)
}
