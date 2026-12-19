package planproposal

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// Host is the narrow surface planproposal needs from the assistant core.
type Host interface {
	platform.Routes
	platform.Request

	// ProposeTaskPlan runs Persona Core's canonical eligibility, dispatch_guard, dispatch_policy, launch.Resolve,
	// start_defaults, workspace, brief, privacy, and open-plan publishing pipeline for req. It never starts Agents.
	ProposeTaskPlan(ctx context.Context, req assistantwire.TaskPlanProposalExec) (assistantwire.TaskPlanProposalResult, error)

	// LoadPlanForProposal loads planID with its hub-owned provenance metadata for replay and GET isolation checks.
	LoadPlanForProposal(ctx context.Context, planID string, lang i18n.Lang) (assistantwire.ProposedPlanView, bool, error)

	// ConversationHiddenFromExtension reports whether conv belongs to a space hidden from extensions.
	ConversationHiddenFromExtension(ctx context.Context, conv string) bool

	// StartOwnerBackendPlan creates and starts an idempotent owner backend-workspace TaskPlan on todoID.
	StartOwnerBackendPlan(ctx context.Context, todoID, startID, operationID, host, launcher, prompt string) (json.RawMessage, error)

	// WriteBackendWorkspaceError maps a backend-workspace error onto its HTTP status and JSON body.
	WriteBackendWorkspaceError(w http.ResponseWriter, err error)
}
