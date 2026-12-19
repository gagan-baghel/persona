package extmgr

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/proto"
)

const workspaceChangeSchema = `{
  "type":"object", "additionalProperties":false,
  "required":["object_ref","base_revision","operations","approval_summary"],
  "properties":{
    "object_ref":{"type":"string"}, "base_revision":{"type":"integer","minimum":0},
    "approval_summary":{"type":"string","maxLength":320},
    "operations":{"type":"array","minItems":1,"maxItems":16,"items":{
      "type":"object","additionalProperties":false,"required":["op","entry_id","text"],
      "properties":{"op":{"type":"string","enum":["add_entry","update_entry"]},"entry_id":{"type":"string"},"text":{"type":"string","maxLength":4096}}
    }}
  }
}`

type workspaceReceiptStore interface {
	ExtensionWriteReceipt(context.Context, wire.WorkspaceRequestID) (json.RawMessage, error)
	ClaimExtensionWrite(context.Context, wire.WorkspaceRequestID, int64, time.Time) error
	CompleteExtensionWrite(context.Context, wire.WorkspaceRequestID, json.RawMessage) error
}

func restoreWorkspaceChange(canonical json.RawMessage) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(canonical, &fields); err != nil {
		return nil, err
	}
	revision, ok := new(big.Rat).SetString(string(fields["base_revision"]))
	if !ok || !revision.IsInt() || !revision.Num().IsInt64() {
		return nil, errWorkspaceUnavailable
	}
	fields["base_revision"] = json.RawMessage(revision.Num().String())
	return json.Marshal(fields)
}

func (access workspaceAccess) requestID(ctx context.Context, request wire.WorkspaceApplyRequest) wire.WorkspaceRequestID {
	request.RequestID = ""
	record := access.installed.Record
	input, _ := json.Marshal([]any{access.provider.ID(), access.account, record.Version, record.UpdatedAt.UnixMicro(), access.binding.ExtensionConversationKey,
		access.binding.Revision, access.binding.Conversation, snapshotConnectorCallOrigin(ctx).meta(), request})
	digest := sha256.Sum256(input)
	return wire.WorkspaceRequestID(hex.EncodeToString(digest[:]))
}

func (manager *Manager) proposeWorkspace(ctx context.Context, by asker, name string, access workspaceAccess, raw json.RawMessage) proto.ToolResult {
	fields, err := extension.ParseWorkspaceArguments(raw, "object_ref", "base_revision", "operations", "approval_summary")
	if err != nil {
		return workspaceRefused()
	}
	fields["scope"], _ = json.Marshal(access.binding.ScopeKind)
	var proposal wire.WorkspaceApplyRequest
	input, _ := json.Marshal(fields)
	if json.Unmarshal(input, &proposal) != nil {
		return workspaceRefused()
	}
	fields["request_id"], _ = json.Marshal(access.requestID(ctx, proposal))
	input, _ = json.Marshal(fields)
	request, result, err := manager.checkWorkspaceChange(ctx, by, name, access, input)
	if err != nil || result != nil {
		return workspaceChangeResult(result, err)
	}
	args, _ := json.Marshal(request)
	return manager.callConnector(connector.WithWorkspaceWriter(ctx, access.provider, request.RequestID), by, name, args)
}

func workspaceChangeResult(result json.RawMessage, err error) proto.ToolResult {
	if err != nil {
		return proto.TextResult(err.Error(), true)
	}
	return proto.TextResult(string(result), false)
}

func (manager *Manager) checkWorkspaceChange(ctx context.Context, by asker, name string, access workspaceAccess, args json.RawMessage) (wire.WorkspaceApplyRequest, json.RawMessage, error) {
	var proposal wire.WorkspaceApplyRequest
	store, ok := manager.store.(workspaceReceiptStore)
	if !ok || json.Unmarshal(args, &proposal) != nil {
		return proposal, nil, errWorkspaceUnavailable
	}
	request, err := access.target.ParseApplyRequest(access.requestID(ctx, proposal), proposal.BaseRevision, args)
	if err != nil {
		return proposal, nil, errWorkspaceUnavailable
	}
	replay, err := store.ExtensionWriteReceipt(ctx, request.RequestID)
	if err != nil {
		return request, nil, errWorkspaceUnavailable
	}
	if replay != nil {
		result, err := extension.ParseWorkspaceApplyResult(request, replay)
		if err != nil {
			return request, nil, errWorkspaceUnavailable
		}
		raw, _ := json.Marshal(result)
		return request, raw, nil
	}
	projection, err := access.projection(ctx)
	if err != nil {
		return request, nil, errWorkspaceUnavailable
	}
	if projection.Revision != request.BaseRevision {
		return request, nil, errors.New("workspace: version conflict")
	}
	fresh, err := manager.authorizeWorkspace(ctx, by, name, wire.WorkspaceOperationProposeUpdate)
	if err != nil || !access.same(fresh) {
		return request, nil, errWorkspaceUnavailable
	}
	return request, nil, nil
}

func (manager *Manager) applyConnector(ctx context.Context, by asker, name string, args json.RawMessage, expires time.Time, answer proto.Resolution, run func(context.Context) (proto.ToolResult, error)) (proto.ToolResult, error) {
	operation := connector.WorkspaceOperation(name)
	if operation == "" {
		return run(ctx)
	}
	if operation != wire.WorkspaceOperationProposeUpdate || !answer.UserAllowed() || answer.Remembered || !expires.After(time.Now()) {
		return workspaceRefused(), connector.ErrPrecheckFailed
	}
	access, err := manager.authorizeWorkspace(ctx, by, name, operation)
	if err != nil {
		return workspaceRefused(), connector.ErrPrecheckFailed
	}
	request, replay, err := manager.checkWorkspaceChange(ctx, by, name, access, args)
	if err != nil {
		return workspaceChangeResult(nil, err), fmt.Errorf("%w: %v", connector.ErrPrecheckFailed, err)
	}
	if replay != nil {
		return workspaceChangeResult(replay, nil), nil
	}
	store := manager.store.(workspaceReceiptStore)
	if err = store.ClaimExtensionWrite(ctx, request.RequestID, access.binding.Revision, expires); err != nil {
		return workspaceRefused(), connector.ErrPrecheckFailed
	}
	result, err := run(connector.WithWorkspaceWriter(ctx, access.provider, request.RequestID))
	if err != nil {
		return result, err
	}
	text, err := toolText(result)
	if err != nil {
		return result, err
	}
	confirmed, err := extension.ParseWorkspaceApplyResult(request, []byte(text))
	if err != nil {
		return workspaceRefused(), errWorkspaceUnavailable
	}
	raw, _ := json.Marshal(confirmed)
	if err = store.CompleteExtensionWrite(ctx, request.RequestID, raw); err != nil {
		return workspaceRefused(), err
	}
	manager.extensions.invalidateWorkspace(access.installed, request.Scope)
	return workspaceChangeResult(raw, nil), nil
}

func (extensions *extensions) invalidateWorkspace(installed *extension.Extension, id wire.ConversationScopeID) {
	runtime := extensions.runtimeAt(installed.Record.ID)
	if runtime == nil {
		return
	}
	for _, scope := range installed.Manifest.ConversationScopes {
		if scope.ID != id {
			continue
		}
		for _, page := range scope.UI {
			extensions.invalidateUI(runtime, installed, page.String())
		}
	}
}
