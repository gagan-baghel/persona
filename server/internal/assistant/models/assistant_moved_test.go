package models_test

// Tests that lived in the assistant root package although they test only this package's API (#7891).

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestReconcileFoldedEffortOnSessionRow(t *testing.T) {
	row := proto.Session{
		Model:     "gemini-4-neon-high",
		Effort:    "medium",
		ModelPick: &proto.ModelPick{Model: "gemini-4-neon", Effort: "high"},
	}
	models.ReconcileFoldedEffort(&row)
	if row.Effort != "high" {
		t.Fatalf("reconciled effort = %q, want high", row.Effort)
	}
	// Before the next turn runs on the new folded model, keep the previous model's actual effort.
	pending := proto.Session{
		Model:     "claude-sonnet-5-5",
		Effort:    "medium",
		ModelPick: &proto.ModelPick{Model: "gemini-4-neon", Effort: "high"},
	}
	models.ReconcileFoldedEffort(&pending)
	if pending.Effort != "medium" {
		t.Fatalf("pending turn effort = %q, want medium", pending.Effort)
	}
}

func TestLimitFallbackModelRouteKeepsUpstreamOutageTransient(t *testing.T) {
	row := proto.Session{TurnError: "API Error: 503 model synthetic-model not available, service unavailable", TurnErrorKind: proto.TurnErrorTransient}
	if !models.TurnErrorTransient(row) {
		t.Fatal("an upstream outage must retain its bounded transient retry, not an immediate model-route fallback")
	}
}
