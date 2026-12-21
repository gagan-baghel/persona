package models

import (
	"context"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

// A single-candidate chain whose pair is cooling down must return a coded *rpc.Error
// (model_unavailable), not the bare terminalCooldownError: the one-candidate return hands the
// error straight to the RPC peer, which only stamps a non-empty code on *rpc.Error.
func TestTerminalCooldownSingleCandidateSkipHasWireCode(t *testing.T) {
	f := newFakeHub().withMachine()
	f.ownModels = true
	s := newServiceOn(t, f, newMemStoreL3())
	key := terminalCooldownKey{Provider: "launcher.cdmock", Model: "codex/gpt-6.1-sol"}
	s.terminalCooldown.Trip(key)

	chain := []modelCandidate{{
		model:  "codex/gpt-6.1-sol",
		id:     "launcher.cdmock",
		config: ai.Config{Model: "codex/gpt-6.1-sol"},
	}}
	_, err := s.runCandidates(context.Background(), "capture.sort", "test", CheckedCall{}, chain)
	if err == nil {
		t.Fatal("expected a cooldown skip error")
	}
	var re *rpc.Error
	if !errors.As(err, &re) {
		t.Fatalf("single-candidate skip must be *rpc.Error, got %T: %v", err, err)
	}
	if re.Code != assistantwire.CodeModelUnavailable {
		t.Fatalf("wire code = %q, want %q", re.Code, assistantwire.CodeModelUnavailable)
	}
}
