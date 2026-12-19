package extmgr

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	workspaceProjectionBytes   = 8192
	workspaceProjectionEntries = 8
)

type workspaceBindingStore interface {
	ActiveExtensionBinding(context.Context, assistantwire.SessionRef, string, extension.Record) (*db.ExtensionConversationBinding, error)
}

type workspaceProvider interface {
	connector.Connector
	connector.IdentifiedConnector
	WorkspaceAccount(context.Context) (string, error)
}

type workspaceAccess struct {
	provider   workspaceProvider
	binding    *db.ExtensionConversationBinding
	target     extension.WorkspaceTarget
	readTarget extension.WorkspaceTarget
	installed  *extension.Extension
	account    string
}

func workspaceRefused() proto.ToolResult {
	return proto.ErrorResult(proto.ToolErrorUnavailable, errWorkspaceUnavailable.Error(), 0)
}

func (manager *Manager) workspaceAccess(ctx context.Context, by asker, name string, operation wire.WorkspaceOperation) (workspaceAccess, error) {
	store, ok := manager.store.(workspaceBindingStore)
	if !ok || by.machine == "" || by.session == "" {
		return workspaceAccess{}, errWorkspaceUnavailable
	}
	provider, ok := manager.connectors.Owner(name).(workspaceProvider)
	if !ok || connector.StatusOf(ctx, provider).State != connector.StateOK || !provider.Manifest().Listed(name) || !workspaceOffers(provider, name, operation) {
		return workspaceAccess{}, errWorkspaceUnavailable
	}
	identity, ok := provider.ExtensionIdentity()
	if !ok || identity.InstallationScope == "" {
		return workspaceAccess{}, errWorkspaceUnavailable
	}
	installed, epoch := manager.extensions.reg.SnapshotExactWithSettingsEpoch(identity.Extension)
	if installed == nil || installed.Record.InstalledAt.IsZero() || installed.Problem != "" || installed.Manifest == nil || installed.Manifest.ID != identity.Extension ||
		!installed.Record.Enabled || installed.Record.Version != identity.Version || !installed.Record.UpdatedAt.Equal(identity.UpdatedAt) ||
		!slices.Contains(installed.Manifest.Items("connectors"), provider.ID()) {
		return workspaceAccess{}, errWorkspaceUnavailable
	}
	root := assistantwire.SessionRef{MachineID: by.machine, SessionID: by.session}
	row, err := store.ActiveExtensionBinding(ctx, root, cmp.Or(manager.opts.ManagerID, assistantwire.AssistantID), installed.Record)
	if err != nil || row == nil || row.InstallationScope != identity.InstallationScope || manager.extensions.reg.SettingsMoved(identity.Extension, epoch) {
		return workspaceAccess{}, errWorkspaceUnavailable
	}
	if caller := principalOf(ctx); caller.Hub != "" && workspaceOwner(ctx) != row.OwnerScope {
		return workspaceAccess{}, errWorkspaceUnavailable
	}
	scope, err := installed.WorkspaceScope(wire.ConversationScopeID(row.ScopeKind))
	if err != nil {
		return workspaceAccess{}, errWorkspaceUnavailable
	}
	target, err := scope.CheckTarget(wire.ConversationScopeID(row.ScopeKind), wire.WorkspaceObjectRef(row.ObjectRef), operation)
	if err != nil {
		return workspaceAccess{}, errWorkspaceUnavailable
	}
	readTarget := target
	if operation == wire.WorkspaceOperationProposeUpdate {
		readName := provider.ID() + "_workspace_read"
		readTarget, err = scope.CheckTarget(wire.ConversationScopeID(row.ScopeKind), wire.WorkspaceObjectRef(row.ObjectRef), wire.WorkspaceOperationRead)
		if err != nil || !provider.Manifest().Listed(readName) || !workspaceOffers(provider, readName, wire.WorkspaceOperationRead) {
			return workspaceAccess{}, errWorkspaceUnavailable
		}
	}
	return workspaceAccess{provider: provider, binding: row, target: target, readTarget: readTarget, installed: installed}, nil
}

func workspaceOffers(provider connector.Connector, name string, operation wire.WorkspaceOperation) bool {
	match := func(tool proto.Tool) bool { return tool.Name == name }
	reader, ok := connector.As[connector.ReadTools](provider)
	read := ok && slices.ContainsFunc(reader.Tools(), match)
	writer, ok := connector.As[connector.Actions](provider)
	write := ok && slices.ContainsFunc(writer.Actions(), match)
	return read != write && read == (operation == wire.WorkspaceOperationRead)
}

func (manager *Manager) workspaceTools(ctx context.Context) []proto.Tool {
	machine, session := connector.WorkspaceDiscovery(ctx)
	if machine == "" || session == "" {
		return nil
	}
	var tools []proto.Tool
	for _, provider := range manager.connectors.All() {
		name := provider.ID() + "_workspace_read"
		if _, ok := provider.(workspaceProvider); !ok || !workspaceOffers(provider, name, wire.WorkspaceOperationRead) {
			continue
		}
		if _, err := manager.workspaceAccess(ctx, asker{machine, session}, name, wire.WorkspaceOperationRead); err == nil {
			tools = append(tools, proto.Tool{Name: name, Description: name, InputSchema: json.RawMessage(`{"type":"object","properties":{"object_ref":{"type":"string"}},"additionalProperties":false}`)})
			writeName := provider.ID() + "_workspace_apply"
			if _, err := manager.workspaceAccess(ctx, asker{machine, session}, writeName, wire.WorkspaceOperationProposeUpdate); err == nil {
				tools = append(tools, proto.Tool{Name: writeName, Description: writeName, InputSchema: json.RawMessage(workspaceChangeSchema)})
			}
		}
	}
	return tools
}

func (manager *Manager) authorizeWorkspace(ctx context.Context, by asker, name string, operation wire.WorkspaceOperation) (workspaceAccess, error) {
	caller, ok := connector.CallContextOf(ctx)
	if !ok || !connector.OwnerCallerOf(ctx) || caller.ConversationID != by.session || caller.Track != "main" || caller.Categories == nil {
		return workspaceAccess{}, errWorkspaceUnavailable
	}
	access, err := manager.workspaceAccess(ctx, by, name, operation)
	if err != nil {
		return workspaceAccess{}, err
	}
	access.account, err = access.provider.WorkspaceAccount(ctx)
	if err != nil || access.account == "" {
		return workspaceAccess{}, errWorkspaceUnavailable
	}
	return access, nil
}

func (manager *Manager) callWorkspace(ctx context.Context, by asker, name string, args json.RawMessage, operation wire.WorkspaceOperation) proto.ToolResult {
	access, err := manager.authorizeWorkspace(ctx, by, name, operation)
	if err != nil {
		return workspaceRefused()
	}
	if operation == wire.WorkspaceOperationProposeUpdate {
		return manager.proposeWorkspace(ctx, by, name, access, args)
	}
	fields, err := extension.ParseWorkspaceArguments(args, "object_ref")
	if err != nil {
		return workspaceRefused()
	}
	if raw, ok := fields["object_ref"]; ok {
		var object string
		if json.Unmarshal(raw, &object) != nil || object != access.binding.ObjectRef {
			return workspaceRefused()
		}
	}
	projection, err := access.projection(ctx)
	if err != nil {
		return workspaceRefused()
	}
	fresh, err := manager.authorizeWorkspace(ctx, by, name, operation)
	if err != nil || !access.same(fresh) {
		return workspaceRefused()
	}
	return boundedWorkspaceProjection(projection)
}

func (access workspaceAccess) same(other workspaceAccess) bool {
	return access.provider == other.provider && sameExtensionRevision(access.installed, other.installed) && access.account == other.account &&
		access.binding.ExtensionConversationKey == other.binding.ExtensionConversationKey && access.binding.Revision == other.binding.Revision
}

func (access workspaceAccess) projection(ctx context.Context) (wire.WorkspaceProjection, error) {
	reader, ok := connector.As[connector.ReadTools](access.provider)
	if !ok {
		return wire.WorkspaceProjection{}, errWorkspaceUnavailable
	}
	args, _ := json.Marshal(map[string]string{"scope": access.binding.ScopeKind, "object_ref": access.binding.ObjectRef})
	raw, err := reader.Call(ctx, access.provider.ID()+"_workspace_read", args)
	if err != nil {
		return wire.WorkspaceProjection{}, err
	}
	projection, err := access.readTarget.ParseProjection("", []byte(raw))
	if err != nil || slices.ContainsFunc(projection.Attached, func(label wire.WorkspaceSourceLabel) bool { return label != "object" }) {
		return wire.WorkspaceProjection{}, errWorkspaceUnavailable
	}
	return projection, nil
}

func boundedWorkspaceProjection(projection wire.WorkspaceProjection) proto.ToolResult {
	projection.Entries = projection.Entries[:min(len(projection.Entries), workspaceProjectionEntries)]
	for {
		raw, err := json.Marshal(projection)
		if err == nil && len(raw) <= workspaceProjectionBytes {
			return proto.TextResult(string(raw), false)
		}
		if len(projection.Entries) == 0 {
			return workspaceRefused()
		}
		projection.Entries = projection.Entries[:len(projection.Entries)-1]
	}
}
