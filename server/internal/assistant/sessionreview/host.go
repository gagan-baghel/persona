// Package sessionreview is the assistant's independent review of one Agent session's work (#1808,
// docs/assistant/agent-work.md "Independent review of a session's work"): the session's menu starts a read-only
// reviewer in a disposable snapshot of its change, the acknowledged book (the manager's assistant.session_reviews
// setting, written with CAS) owns each review's identity, recovery and result card, the tick and the reviewer's turn
// end finish, time out or fail the run, and the card's Send forwards the findings to the source session once. It moved
// out of the root package as one component (docs/server/architecture.md "The assistant root package"): it reaches the
// rest of the assistant only through its Host, and the root reaches it only through its exported names.
//
//persona:layer application
package sessionreview

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/codereview"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// Host is what the session review takes from the rest of the assistant: the platform's base and its routes, the
// automatic review's coordinator and runner, which it shares, and what it asks of the fleet and its cards in its own
// words (docs/server/architecture.md "The assistant root package"). The root's sessionreview_wire.go implements it.
type Host interface {
	platform.Base
	platform.Routes

	// AnswerRefusal is why a review card refuses r before anything is sent (it takes no edited text and no sender), in
	// the errors the card routes answer with 400; nil when it takes r.
	AnswerRefusal(r proto.Resolution) error
	// AwaitListed lists pending review card id among the phone's asks and waits until the card queue has registered
	// it: the registration's error, ctx's when it ends first, or a gone error when the review is no longer pending.
	AwaitListed(ctx context.Context, id string) error
	// CodeReviewCoord is the coordinator of the reviewers' runs, which the automatic review shares.
	CodeReviewCoord() *codereview.Coordinator
	// CodeReviewHost is what the reviewers' runs ask of the assistant.
	CodeReviewHost() codereview.RunnerHost
	// FleetMachine is the id of the fleet's machine id names; false when the fleet has none.
	FleetMachine(id string) (string, bool)
	// HasPendingSessionInteraction says whether session sid on machine has a card waiting for an answer.
	HasPendingSessionInteraction(machine string, sid string) bool
	// IsHiddenReviewerBlocked says whether reviewer c (session sessionID on machine) is blocked, needs the owner or
	// has a card waiting, so its run cannot finish on its own.
	IsHiddenReviewerBlocked(machine string, sessionID string, c proto.Session) bool
	// Models is the models component: the request's language, the review model, launchers and launches.
	Models() *models.Component
	// PendingIx is card id as the card queue has it; false when it has none.
	PendingIx(id string) (proto.Interaction, bool)
	// PublishSoon reports the assistant's snapshot a moment from now, once for whatever changed meanwhile.
	PublishSoon()
	// ResolveAnswer resolves card id with the owner's answer r, remembered, with no standing authorization.
	ResolveAnswer(ctx context.Context, id string, r proto.Resolution, approver *assistantwire.HandoffApprover) error
	// ReviewChange is the change in cwd on machine as a review reads it, and its scope.
	ReviewChange(ctx context.Context, machine string, cwd string) (*proto.GitReview, string, error)
	// ReviewConfig is the owner's review settings (the reviewers' budgets among them).
	ReviewConfig(ctx context.Context) assistantwire.ReviewConfig
	// StartResolved starts resolved launch r with params as the reviewer of session parentSession on parentMachine,
	// with the review's origin in its custody.
	StartResolved(ctx context.Context, r assistantwire.ResolvedLaunchWire, params map[string]any, parentMachine,
		parentSession string) (proto.Session, error)
	// StoppedAgent says whether c is an agent that has stopped and is read-only: a message to it is refused, so the
	// findings resume it first.
	StoppedAgent(c proto.Session) bool
	// StoreInstalled says whether the assistant has a store accessor at all (a bare one in a test has none).
	StoreInstalled() bool
}

// Component is the independent session review: the review book it keeps between calls.
type Component struct {
	host           Host
	sessionReviews sessionReviewBook
}

// New is the session review on h.
func New(h Host) *Component { return &Component{host: h} }
