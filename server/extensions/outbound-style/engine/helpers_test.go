package engine

import (
	"context"
	"sync"
)

// stubCompleter is a scripted Completer for unit tests.
type stubCompleter struct {
	fn func(ctx context.Context, req CompletionRequest) (CompletionResponse, error)
}

func (s stubCompleter) Complete(ctx context.Context, req CompletionRequest) (CompletionResponse, error) {
	return s.fn(ctx, req)
}

// recordingSink captures anonymous outcomes.
type recordingSink struct {
	mu       sync.Mutex
	outcomes []ComposeOutcome
}

func (r *recordingSink) RecordComposeOutcome(o ComposeOutcome) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.outcomes = append(r.outcomes, o)
}

func (r *recordingSink) snapshot() []ComposeOutcome {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]ComposeOutcome(nil), r.outcomes...)
}

// externalMessage builds an eligible external-human message for composer tests.
func externalMessage(text string) Message {
	return NewMessage(text,
		WithMessagePurpose(PurposeInform),
		WithMessageChannel(ChannelIM),
		WithMessageOrigin(OriginMain),
		WithMessageScope(PrivacyExternalShared),
		WithMessageRegister(RegisterEngineer),
	)
}
