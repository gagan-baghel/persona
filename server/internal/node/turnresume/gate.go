package turnresume

import "context"

// GateDeps is the merged Node surface the send-entry guard needs.
type GateDeps interface {
	Deps
	AnswerAgainDeps
}

// SendGate runs whichever guarded re-entry applies to this send: a fenced
// automatic continuation or the ordinary settled answer_again re-ask.
func SendGate(ctx context.Context, d GateDeps, id string) error {
	if req := From(ctx); req != nil {
		return Current(ctx, d, id, req)
	}
	return AnswerAgainCurrent(ctx, d, id, AnswerAgainFrom(ctx))
}
