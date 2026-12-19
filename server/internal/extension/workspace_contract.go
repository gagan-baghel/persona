package extension

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/nwverse/persona/sdk/go/wire"
)

func decodeWorkspace(definition string, raw []byte, destination any) error {
	if len(raw) > wire.WorkspaceEnvelopeMost {
		return fmt.Errorf("%s exceeds %d bytes", definition, wire.WorkspaceEnvelopeMost)
	}
	if strictJSON(raw) != nil {
		return fmt.Errorf("%s: invalid or ambiguous JSON", definition)
	}
	if err := wire.ValidateJSON(definition, raw); err != nil {
		return err
	}
	return json.Unmarshal(raw, destination)
}

type ConversationScope struct {
	declaration wire.ConversationScope
}

type conversationScopes []wire.ConversationScope

func (scopes *conversationScopes) UnmarshalJSON(raw []byte) error {
	var declarations []json.RawMessage
	if err := json.Unmarshal(raw, &declarations); err != nil {
		return err
	}
	if len(declarations) == 0 || len(declarations) > 16 {
		return errors.New("conversation_scopes: expected 1 to 16 scopes")
	}
	*scopes = make(conversationScopes, len(declarations))
	for index, declaration := range declarations {
		if err := decodeWorkspace("ConversationScope", declaration, &(*scopes)[index]); err != nil {
			return fmt.Errorf("conversation_scopes[%d]: %w", index, err)
		}
	}
	return nil
}

func (installed *Extension) workspaceAvailable() bool {
	return installed != nil && installed.Record.Enabled && installed.Problem == "" && installed.Manifest != nil
}

func (installed *Extension) ParseConversationScope(raw []byte) (ConversationScope, error) {
	if !installed.workspaceAvailable() {
		return ConversationScope{}, errors.New("workspace: extension unavailable")
	}
	var declaration wire.ConversationScope
	if err := decodeWorkspace("ConversationScope", raw, &declaration); err != nil {
		return ConversationScope{}, err
	}
	return installed.Manifest.conversationScope(declaration)
}

func (manifest *Manifest) conversationScope(declaration wire.ConversationScope) (ConversationScope, error) {
	pages := manifest.Items("ui")
	for _, page := range declaration.UI {
		if !slices.Contains(pages, page.String()) {
			return ConversationScope{}, fmt.Errorf("workspace: UI %q unavailable", page)
		}
	}
	prompts := manifest.Prompts()
	for _, requested := range declaration.Prompts {
		if !slices.ContainsFunc(prompts, func(prompt PromptItem) bool {
			return prompt.ID == requested.String() && prompt.Kind == PromptQuick
		}) {
			return ConversationScope{}, fmt.Errorf("workspace: quick prompt %q unavailable", requested)
		}
	}
	return ConversationScope{declaration: declaration}, nil
}

func (installed *Extension) ParseConversationAction(origin wire.WorkspaceUIID, raw []byte) (wire.ConversationIntent, error) {
	var fields map[string]json.RawMessage
	if strictJSON(raw) != nil || json.Unmarshal(raw, &fields) != nil {
		return wire.ConversationIntent{}, errors.New("workspace: ambiguous action result")
	}
	for name := range fields {
		if strings.EqualFold(name, "open_url") || strings.EqualFold(name, "push") || strings.EqualFold(name, "pop") {
			return wire.ConversationIntent{}, errors.New("workspace: conversation cannot accompany other navigation")
		}
		if name != "conversation" && strings.EqualFold(name, "conversation") {
			return wire.ConversationIntent{}, errors.New("workspace: invalid conversation field")
		}
	}
	return installed.ParseConversationIntent(origin, fields["conversation"])
}

// ParseConversationIntent validates the original bytes against the effective declaration, before decoding can discard fields.
func (installed *Extension) ParseConversationIntent(origin wire.WorkspaceUIID, raw []byte) (wire.ConversationIntent, error) {
	if !installed.workspaceAvailable() {
		return wire.ConversationIntent{}, errors.New("workspace: extension unavailable")
	}
	var intent wire.ConversationIntent
	if err := decodeWorkspace("ConversationIntent", raw, &intent); err != nil {
		return wire.ConversationIntent{}, err
	}
	scope, err := installed.WorkspaceScope(intent.Scope)
	if err != nil {
		return wire.ConversationIntent{}, err
	}
	return scope.checkIntent(origin, intent)
}

func (installed *Extension) WorkspaceScope(id wire.ConversationScopeID) (ConversationScope, error) {
	if installed.workspaceAvailable() {
		for _, declaration := range installed.Manifest.ConversationScopes {
			if declaration.ID == id {
				return installed.Manifest.conversationScope(declaration)
			}
		}
	}
	return ConversationScope{}, errors.New("workspace: undeclared conversation scope")
}

func ParseWorkspaceArguments(raw []byte, allowed ...string) (map[string]json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if len(raw) > wire.WorkspaceEnvelopeMost || strictJSON(raw) != nil || json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, errors.New("workspace: invalid arguments")
	}
	for field := range fields {
		if !slices.Contains(allowed, field) {
			return nil, errors.New("workspace: unsupported argument")
		}
	}
	return fields, nil
}

func (scope ConversationScope) ParseIntent(origin wire.WorkspaceUIID, raw []byte) (wire.ConversationIntent, error) {
	var intent wire.ConversationIntent
	if err := decodeWorkspace("ConversationIntent", raw, &intent); err != nil {
		return wire.ConversationIntent{}, err
	}
	return scope.checkIntent(origin, intent)
}

func (scope ConversationScope) checkIntent(origin wire.WorkspaceUIID, intent wire.ConversationIntent) (wire.ConversationIntent, error) {
	if intent.Scope != scope.declaration.ID || !slices.Contains(scope.declaration.UI, origin) {
		return wire.ConversationIntent{}, errors.New("workspace: intent outside declared UI or scope")
	}
	if intent.PromptID != "" && !slices.Contains(scope.declaration.Prompts, intent.PromptID) {
		return wire.ConversationIntent{}, errors.New("workspace: undeclared quick prompt")
	}
	return intent, nil
}

type WorkspaceTarget struct {
	scope     wire.ConversationScopeID
	object    wire.WorkspaceObjectRef
	operation wire.WorkspaceOperation
}

func (scope ConversationScope) CheckTarget(boundScope wire.ConversationScopeID, boundObject wire.WorkspaceObjectRef,
	permitted wire.WorkspaceOperation) (WorkspaceTarget, error) {
	if boundScope != scope.declaration.ID || !slices.Contains(scope.declaration.Operations, permitted) {
		return WorkspaceTarget{}, errors.New("workspace: operation outside declared scope")
	}
	if err := wire.Validate("WorkspaceObjectRef", boundObject); err != nil {
		return WorkspaceTarget{}, err
	}
	return WorkspaceTarget{scope: boundScope, object: boundObject, operation: permitted}, nil
}

func (target WorkspaceTarget) permits(operation wire.WorkspaceOperation, scope wire.ConversationScopeID, object wire.WorkspaceObjectRef) bool {
	return target.operation == operation && target.scope == scope && target.object == object
}

func (target WorkspaceTarget) ParseProjection(focus wire.WorkspaceContextRef, raw []byte) (wire.WorkspaceProjection, error) {
	var projection wire.WorkspaceProjection
	if err := decodeWorkspace("WorkspaceProjection", raw, &projection); err != nil {
		return wire.WorkspaceProjection{}, err
	}
	if !target.permits(wire.WorkspaceOperationRead, projection.Scope, projection.ObjectRef) || projection.ContextRef != focus {
		return wire.WorkspaceProjection{}, errors.New("workspace: projection outside permitted target or focus")
	}
	for _, excluded := range projection.NotAttached {
		if slices.Contains(projection.Attached, excluded) {
			return wire.WorkspaceProjection{}, errors.New("workspace: conflicting source labels")
		}
	}
	seen := make(map[wire.WorkspaceEntryID]bool)
	for _, entry := range projection.Entries {
		if seen[entry.EntryID] || !slices.Contains(projection.Attached, entry.Source) {
			return wire.WorkspaceProjection{}, errors.New("workspace: duplicate entry or unattached source")
		}
		seen[entry.EntryID] = true
	}
	return projection, nil
}

func (target WorkspaceTarget) ParseApplyRequest(requestID wire.WorkspaceRequestID, revision int64, raw []byte) (wire.WorkspaceApplyRequest, error) {
	var request wire.WorkspaceApplyRequest
	if err := decodeWorkspace("WorkspaceApplyRequest", raw, &request); err != nil {
		return wire.WorkspaceApplyRequest{}, err
	}
	if !target.permits(wire.WorkspaceOperationProposeUpdate, request.Scope, request.ObjectRef) {
		return wire.WorkspaceApplyRequest{}, errors.New("workspace: proposal outside permitted target")
	}
	if request.RequestID != requestID || request.BaseRevision != revision {
		return wire.WorkspaceApplyRequest{}, errors.New("workspace: wrong request id or stale base revision")
	}
	seen := make(map[wire.WorkspaceEntryID]bool)
	for _, change := range request.Operations {
		if seen[change.EntryID] {
			return wire.WorkspaceApplyRequest{}, errors.New("workspace: multiple changes to one entry")
		}
		seen[change.EntryID] = true
	}
	return request, nil
}

func ParseWorkspaceApplyResult(request wire.WorkspaceApplyRequest, raw []byte) (wire.WorkspaceApplyResult, error) {
	var result wire.WorkspaceApplyResult
	if err := decodeWorkspace("WorkspaceApplyResult", raw, &result); err != nil {
		return wire.WorkspaceApplyResult{}, err
	}
	if result.Scope != request.Scope || result.ObjectRef != request.ObjectRef || result.RequestID != request.RequestID {
		return wire.WorkspaceApplyResult{}, errors.New("workspace: result belongs to another request")
	}
	if result.Revision <= request.BaseRevision || len(result.Changed) != len(request.Operations) {
		return wire.WorkspaceApplyResult{}, errors.New("workspace: expected a newer revision and a complete change set")
	}
	for _, change := range request.Operations {
		if !slices.Contains(result.Changed, change.EntryID) {
			return wire.WorkspaceApplyResult{}, errors.New("workspace: changed entries differ from the proposal")
		}
	}
	return result, nil
}
