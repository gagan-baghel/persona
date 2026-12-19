package webpublishadapt

import (
	"context"
	"errors"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

type SnapshotClient interface {
	ArtifactsDraftSubmit(context.Context, assistantwire.ArtifactDraftSubmitParams) (assistantwire.ArtifactDraftSubmitResult, error)
	ArtifactsConversationList(context.Context, assistantwire.ArtifactConversationListParams) (assistantwire.ArtifactConversationListResult, error)
	ArtifactsUnpublish(context.Context, assistantwire.ArtifactUnpublishParams) (assistantwire.ArtifactUnpublishResult, error)
}

func (caller resolvedCaller) submitSnapshot(ctx context.Context, client SnapshotClient, draft assistantwire.ArtifactDraftSubmitParams) (assistantwire.ArtifactDraftSubmitResult, error) {
	draft.SourceKind = caller.SourceKind
	draft.MachineID = wireids.MachineID(caller.CanonMachine)
	draft.SourceMachineName = caller.MachineName
	draft.ConversationID = wireids.ConversationID(caller.SessionID)
	draft.SourceSessionTitle = caller.SessionTitle
	draft.SourceTodoID = caller.TodoID
	draft.SourceTodoTitle = caller.TodoTitle
	draft.Interactive = caller.Interactive
	draft.AllowAutoUpdateOptIn = caller.Interactive
	return client.ArtifactsDraftSubmit(ctx, draft)
}

func (caller resolvedCaller) listSnapshots(ctx context.Context, client SnapshotClient) (assistantwire.ArtifactConversationListResult, error) {
	return client.ArtifactsConversationList(ctx, assistantwire.ArtifactConversationListParams{
		SourceKind:     caller.SourceKind,
		MachineID:      wireids.MachineID(caller.CanonMachine),
		ConversationID: wireids.ConversationID(caller.SessionID),
	})
}

func (caller resolvedCaller) revokeSnapshot(ctx context.Context, client SnapshotClient, id assistantwire.ArtifactID, note string) (assistantwire.ArtifactUnpublishResult, error) {
	if caller.SourceKind != assistantwire.ArtifactSourceAssistantTool || !caller.Interactive {
		return assistantwire.ArtifactUnpublishResult{}, errors.New("only interactive owner assistant conversations may unpublish a live page")
	}
	if strings.TrimSpace(string(id)) == "" {
		return assistantwire.ArtifactUnpublishResult{}, errors.New("target_artifact_id is required for action=unpublish")
	}
	return client.ArtifactsUnpublish(ctx, assistantwire.ArtifactUnpublishParams{
		ArtifactID:     id,
		MachineID:      wireids.MachineID(caller.CanonMachine),
		ConversationID: wireids.ConversationID(caller.SessionID),
		Interactive:    caller.Interactive,
		Reason:         strings.TrimSpace(note),
	})
}
