package taskapp

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

func TestOwnerDecisionCurrent(t *testing.T) {
	created := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	decided := created.Add(2 * time.Hour)
	reopened := created.Add(24 * time.Hour)
	afterReopen := reopened.Add(time.Hour)
	for _, tc := range []struct {
		name       string
		decidedAt  time.Time
		reopen     *time.Time
		superseded bool
		want       bool
	}{
		{name: "current card decision", decidedAt: decided, want: true},
		{name: "zero time", want: false},
		{name: "predates task", decidedAt: created.Add(-time.Hour), want: false},
		{name: "before reopen", decidedAt: decided, reopen: &reopened, want: false},
		{name: "after reopen", decidedAt: afterReopen, reopen: &reopened, want: true},
		{name: "superseded", decidedAt: decided, superseded: true, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := OwnerDecisionCurrent(tc.decidedAt, created, tc.reopen, tc.superseded); got != tc.want {
				t.Fatalf("OwnerDecisionCurrent=%v want %v", got, tc.want)
			}
		})
	}
}

func TestOwnerDeliveryWaiverDecision(t *testing.T) {
	created := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	at := created.Add(2 * time.Hour)
	reopen := created.Add(24 * time.Hour)
	rows := []db.TodoDecisionRow{
		{ID: "dec_card", TodoID: "t1", Source: db.DecisionCard, SourceMachine: "box", SourceSession: "conv1", CreatedAt: at},
		{ID: "dec_ask", TodoID: "t1", Source: db.DecisionManual, AskID: "todo:decision@round", CreatedAt: at},
		{ID: "dec_agent", TodoID: "t1", Source: db.DecisionAgent, CreatedAt: at},
		{ID: "dec_bare", TodoID: "t1", Source: db.DecisionManual, CreatedAt: at},
		{ID: "dec_sup", TodoID: "t1", Source: db.DecisionCard, SourceMachine: "box", SourceSession: "c", SupersededBy: "dec_new", CreatedAt: at},
		{ID: "dec_old", TodoID: "t1", Source: db.DecisionCard, SourceMachine: "box", SourceSession: "c", CreatedAt: created.Add(-time.Hour)},
		{ID: "dec_reopen", TodoID: "t1", Source: db.DecisionCard, SourceMachine: "box", SourceSession: "c", CreatedAt: at},
	}
	for _, tc := range []struct {
		name string
		id   string
		reop *time.Time
		want bool
	}{
		{name: "card press", id: "dec_card", want: true},
		{name: "ask-bound manual", id: "dec_ask", want: true},
		{name: "agent row rejected", id: "dec_agent"},
		{name: "bare manual rejected", id: "dec_bare"},
		{name: "superseded rejected", id: "dec_sup"},
		{name: "before task rejected", id: "dec_old"},
		{name: "before reopen rejected", id: "dec_reopen", reop: &reopen},
		{name: "unknown id", id: "dec_missing"},
		{name: "empty id", want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := OwnerDeliveryWaiverDecision(rows, tc.id, created, tc.reop); got != tc.want {
				t.Fatalf("OwnerDeliveryWaiverDecision=%v want %v", got, tc.want)
			}
		})
	}
}

func TestDeliveryWaiverAllowsMissingPR(t *testing.T) {
	for _, mode := range []assistantwire.CompletionMode{
		assistantwire.CompletionModeDraft,
		assistantwire.CompletionModeReady,
		assistantwire.CompletionModeLanded,
		assistantwire.CompletionModeVerified,
	} {
		if !DeliveryWaiverAllowsMissingPR(mode, true) {
			t.Fatalf("valid waiver must allow missing PR for %s", mode)
		}
		if DeliveryWaiverAllowsMissingPR(mode, false) {
			t.Fatalf("invalid waiver must not allow missing PR for %s", mode)
		}
	}
	// inherit/zero keep the global gate and never reach the PR requirement.
	for _, mode := range []assistantwire.CompletionMode{"", assistantwire.CompletionModeInherit} {
		if DeliveryWaiverAllowsMissingPR(mode, true) {
			t.Fatalf("waiver must not change the non-PR-requiring mode %q", mode)
		}
	}
}

func TestDeliveryWaiverLiftsUnverifiedUsesSameBoundaryAsAttestation(t *testing.T) {
	// The decision-ID waiver is an equivalent owner confirmation, so it must
	// share LiftableUnverified's exact boundary: explicit verified contract,
	// merged PR, unverifiable deployment target only.
	for _, tc := range []struct {
		name   string
		mode   assistantwire.CompletionMode
		state  string
		merged bool
		valid  bool
		want   bool
	}{
		{name: "verified merged unverified", mode: assistantwire.CompletionModeVerified, state: "unverified", merged: true, valid: true, want: true},
		{name: "draft not lifted by decision waiver", mode: assistantwire.CompletionModeDraft, state: "unverified", merged: true, valid: true, want: false},
		{name: "unmerged stays hard", mode: assistantwire.CompletionModeVerified, state: "unmerged", merged: false, valid: true, want: false},
		{name: "measured out stays hard", mode: assistantwire.CompletionModeVerified, state: "out", merged: true, valid: true, want: false},
		{name: "invalid decision stays hard", mode: assistantwire.CompletionModeVerified, state: "unverified", merged: true, valid: false, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := DeliveryWaiverLiftsUnverified(tc.mode, tc.state, tc.merged, tc.valid)
			if got != tc.want {
				t.Fatalf("DeliveryWaiverLiftsUnverified=%v want %v", got, tc.want)
			}
			if got != LiftableUnverified(tc.mode, tc.state, tc.merged, tc.valid) {
				t.Fatalf("waiver boundary diverged from LiftableUnverified")
			}
		})
	}
}
