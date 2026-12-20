package taskapp

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

type deliveryWaiverDecisionKey struct{}

// WithDeliveryWaiverDecision carries the exact owner decision id a task_review
// call names as its delivery-form confirmation through the qualification path.
func WithDeliveryWaiverDecision(ctx context.Context, decisionID string) context.Context {
	if decisionID == "" {
		return ctx
	}
	return context.WithValue(ctx, deliveryWaiverDecisionKey{}, decisionID)
}

// DeliveryWaiverDecisionID returns the named owner decision, if any.
func DeliveryWaiverDecisionID(ctx context.Context) string {
	id, _ := ctx.Value(deliveryWaiverDecisionKey{}).(string)
	return id
}

// OwnerDecisionCurrent reports whether an owner decision still belongs to the
// delivery round it is invoked for: it must be in effect (not superseded),
// carry a timestamp, postdate task creation and any reopen. A decision made
// before the task or before a reopen cannot authorize the current delivery.
func OwnerDecisionCurrent(decidedAt, taskCreatedAt time.Time, reopenedAt *time.Time, superseded bool) bool {
	if superseded || decidedAt.IsZero() {
		return false
	}
	if decidedAt.Before(taskCreatedAt.Truncate(time.Microsecond)) {
		return false
	}
	if reopenedAt != nil && decidedAt.Before(reopenedAt.Truncate(time.Microsecond)) {
		return false
	}
	return true
}

// OwnerDeliveryWaiverDecision validates the exact owner decision the supervisor
// names as the delivery-form confirmation. The supervisor supplies the task's
// current decision rows (already scoped to this task); no caller text or claim
// is trusted. The decision must be the named row, current for this round, and
// carry high-trust provenance:
//
//   - a card press ("card") with the answering machine/session, the same proof
//     GrantsExecute and the deploy attestation rely on; or
//   - a manual row bound to an exact ask round (AskID). AskID is written only by
//     the owner card/accept answer commit transaction, which checks the ask
//     round and choice; agent tools and the plain decisions API never set it.
//
// Agent-written rows and bare manual rows without that proof never waive.
func OwnerDeliveryWaiverDecision(rows []db.TodoDecisionRow, id string, taskCreatedAt time.Time, reopenedAt *time.Time) bool {
	if id == "" {
		return false
	}
	for _, d := range rows {
		if d.ID != id {
			continue
		}
		if !OwnerDecisionCurrent(d.CreatedAt, taskCreatedAt, reopenedAt, d.SupersededBy != "") {
			return false
		}
		switch d.Source {
		case db.DecisionCard:
			return d.SourceMachine != "" && d.SourceSession != ""
		case db.DecisionManual:
			return d.AskID != ""
		default:
		}
	}
	return false
}

// DeliveryDecisionLister is the narrow store read the waiver needs; the root
// service's todo store satisfies it structurally.
type DeliveryDecisionLister interface {
	ListTodoDecisions(context.Context, string, bool) ([]db.TodoDecisionRow, error)
}

// ValidOwnerDeliveryWaiver reads the task's in-effect decisions and validates
// the named owner decision. A missing store or a read error fails closed.
func ValidOwnerDeliveryWaiver(ctx context.Context, st DeliveryDecisionLister, decisionID, todoID string, createdAt time.Time, reopenedAt *time.Time) bool {
	if st == nil || decisionID == "" {
		return false
	}
	rows, err := st.ListTodoDecisions(ctx, todoID, false)
	if err != nil {
		return false
	}
	return OwnerDeliveryWaiverDecision(rows, decisionID, createdAt, reopenedAt)
}

// OwnerDeliveryWaiver resolves the ctx-bound decision id and validates it in
// one call, returning the auditable id only when the waiver is genuine.
func OwnerDeliveryWaiver(ctx context.Context, st DeliveryDecisionLister, todoID string, createdAt time.Time, reopenedAt *time.Time) (string, bool) {
	id := DeliveryWaiverDecisionID(ctx)
	if !ValidOwnerDeliveryWaiver(ctx, st, id, todoID, createdAt, reopenedAt) {
		return "", false
	}
	return id, true
}

// DeliveryWaiverAllowsMissingPR reports whether a valid owner delivery waiver
// may close a task whose explicit completion contract still commits to a PR
// but which currently has no delivery PR link. The owner must have decided the
// delivery form changed (configuration release, deployed worker, or a cancelled
// PR replaced by another delivery). Modes that do not require a PR never reach
// this rule.
func DeliveryWaiverAllowsMissingPR(mode assistantwire.CompletionMode, waiverValid bool) bool {
	return waiverValid && RequiresDeliveryPR(mode)
}

// DeliveryWaiverLiftsUnverified is the decision-ID counterpart of
// LiftableUnverified for an owner-confirmed merged PR whose deployment target
// has no verifier. The observable merge must already be proven; only the
// unverifiable deployment leg is covered, matching the exact rejection
// CheckPRWithoutDeploymentTarget emits for explicit verified contracts.
func DeliveryWaiverLiftsUnverified(mode assistantwire.CompletionMode, state string, merged, waiverValid bool) bool {
	return waiverValid && LiftableUnverified(mode, state, merged, true)
}

// DecisionWaiverAttestation records the exact owner decision that authorized a
// delivery-form waiver in the existing owner-attestation audit slot. It carries
// only the decision reference: freshness and provenance are re-validated on
// every qualification, so a stale or forged id never authorizes anything.
func DecisionWaiverAttestation(decisionID string) *assistantwire.TodoOwnerAttestation {
	if decisionID == "" {
		return nil
	}
	return &assistantwire.TodoOwnerAttestation{DecisionID: decisionID}
}
