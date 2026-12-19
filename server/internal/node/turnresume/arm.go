package turnresume

import "context"

// ArmFlags sets the one-shot fenced-continuation execution flags when ctx
// carries a resume request. Nil flag pointers are left untouched.
func ArmFlags(ctx context.Context, disabled, originRequired *bool) {
	if From(ctx) == nil {
		return
	}
	if disabled != nil {
		*disabled = true
	}
	if originRequired != nil {
		*originRequired = true
	}
}

// BeforeWriteHook returns the one-shot pre-write fence for a resume send, or
// nil for an ordinary send so the root input carries no hook.
func BeforeWriteHook(ctx context.Context, d WriteGateDeps, id string) func() error {
	req := From(ctx)
	if req == nil {
		return nil
	}
	return BeforeWrite(ctx, d, id, req)
}
