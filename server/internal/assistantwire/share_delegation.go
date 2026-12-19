package assistantwire

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/wireids"
)

const (
	MethodShareBindTurn        = "sharing.bind_conversation_turn"
	MethodShareIssuePlanGrants = "sharing.issue_plan_grants"
)

// ShareBindTurnParams binds a hub-issued one-time conversation-start proof
// onto the newly created assistant conversation's first human turn.
type ShareBindTurnParams struct {
	Proof               string              `json:"proof"`
	ConversationMachine wireids.MachineID   `json:"conversation_machine_id"`
	ConversationSession wireids.SessionID   `json:"conversation_session_id"`
	ClientMsgID         wireids.ClientMsgID `json:"client_msg_id"`
}

// ShareBindTurnResult carries the minted short-lived turn token and admitted
// owner identity when binding succeeded on the center hub.
type ShareBindTurnResult struct {
	Bound  bool              `json:"bound"`
	Token  string            `json:"token,omitempty"`
	Caller devicewire.Caller `json:"caller,omitempty"`
}

var ShareBindTurnMethod = buswire.Method[ShareBindTurnParams, ShareBindTurnResult]{Name: MethodShareBindTurn}

// SharePlanStartItem identifies one plan item eligible for a one-time Step 2
// direct ownership grant when an enrolled owner taps Start on a plan card.
type SharePlanStartItem struct {
	TaskIndex int            `json:"task_index"`
	TodoID    wireids.TodoID `json:"todo_id"`
}

// ShareIssuePlanGrantsParams asks the center hub to consume the request-scoped
// plan-start proof and mint one-time, short-lived, item-bound grants.
type ShareIssuePlanGrantsParams struct {
	Proof              string                 `json:"proof"`
	PlanID             devicewire.SharePlanID `json:"plan_id"`
	OriginIssuer       string                 `json:"origin_issuer,omitempty"`
	OriginOwnerSubject string                 `json:"origin_owner_subject,omitempty"`
	Items              []SharePlanStartItem   `json:"items"`
}

// ShareIssuedPlanGrant is one center-hub-minted one-time plan-item grant.
type ShareIssuedPlanGrant struct {
	TaskIndex int            `json:"task_index"`
	TodoID    wireids.TodoID `json:"todo_id"`
	Token     string         `json:"token"`
	ExpiresAt time.Time      `json:"expires_at"`
}

// ShareIssuePlanGrantsResult returns the minted grants or why none were issued.
type ShareIssuePlanGrantsResult struct {
	Issued bool                   `json:"issued"`
	Reason string                 `json:"reason,omitempty"`
	Grants []ShareIssuedPlanGrant `json:"grants,omitempty"`
}

var ShareIssuePlanGrantsMethod = buswire.Method[ShareIssuePlanGrantsParams, ShareIssuePlanGrantsResult]{Name: MethodShareIssuePlanGrants}

type shareTurnStartProofKey struct{}
type sharePlanStartProofKey struct{}

// WithShareTurnStartProof attaches a hub-issued one-time start proof to ctx.
func WithShareTurnStartProof(ctx context.Context, proof string) context.Context {
	return context.WithValue(ctx, shareTurnStartProofKey{}, proof)
}

// ShareTurnStartProofOf reads the hub-issued one-time start proof from ctx.
func ShareTurnStartProofOf(ctx context.Context) string {
	proof, _ := ctx.Value(shareTurnStartProofKey{}).(string)
	return proof
}

// WithSharePlanStartProof attaches a hub-issued one-time plan-start proof to ctx.
func WithSharePlanStartProof(ctx context.Context, proof string) context.Context {
	return context.WithValue(ctx, sharePlanStartProofKey{}, proof)
}

// SharePlanStartProofOf reads the hub-issued one-time plan-start proof from ctx.
func SharePlanStartProofOf(ctx context.Context) string {
	proof, _ := ctx.Value(sharePlanStartProofKey{}).(string)
	return proof
}
