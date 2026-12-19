package extmgr

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant/boundthread"
	"github.com/nwverse/persona/server/internal/assistant/boundthread/boundthreadadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
	"github.com/nwverse/persona/server/internal/extension"
)

var errWorkspaceUnavailable = errors.New("workspace: target unavailable")

type WorkspaceTurns interface {
	Available(context.Context) bool
	Admit(context.Context, db.ExtensionTurnScope, string, string, string) (*db.AssistantTurn, error)
}

// WorkspaceIntent is host-owned. Neither the installation nor the owner can be supplied by the intent JSON.
type WorkspaceIntent struct {
	key       boundthread.Key
	installed *extension.Extension
	epoch     uint64
}

type workspaceBindingReader interface {
	ExtensionConversationBinding(context.Context, db.ExtensionConversationKey) (*db.ExtensionConversationBinding, error)
}

// The hub owns the personal workspace. The principal ID names a device, not a separate owner.
func workspaceOwner(ctx context.Context) string {
	caller := principalOf(ctx)
	if caller.Extension != "" || caller.Role != roleFull || caller.Paired || !(caller.Owner || byOwnDevice(ctx)) {
		return ""
	}
	return caller.Hub
}

func (manager *Manager) workspaceInstallation(ctx context.Context, source *extension.Extension) (db.ExtensionInstallation, *extension.Extension, uint64, error) {
	owner := workspaceOwner(ctx)
	if owner == "" || source == nil || source.Record.InstalledAt.IsZero() {
		return db.ExtensionInstallation{}, nil, 0, errWorkspaceUnavailable
	}
	current, epoch := manager.extensions.reg.SnapshotExactWithSettingsEpoch(source.Record.ID)
	if !sameExtensionRevision(current, source) || current.Record.StorageKey() != source.Record.StorageKey() ||
		!current.Record.Enabled || current.Problem != "" || current.Manifest == nil || current.Manifest.ID != current.Record.ID || epoch&1 != 0 {
		return db.ExtensionInstallation{}, nil, 0, errWorkspaceUnavailable
	}
	return db.ExtensionInstallation{
		OwnerScope: owner, ManagerScope: cmp.Or(manager.opts.ManagerID, assistantwire.AssistantID),
		InstallationScope: db.ExtensionInstallationScope(current.Record.StorageKey(), current.Record.InstalledAt),
		ExtensionID:       current.Record.ID,
	}, current, epoch, nil
}

// ValidateWorkspaceIntent takes the host's originating installation snapshot and page, plus only the raw conversation intent.
func (manager *Manager) ValidateWorkspaceIntent(ctx context.Context, source *extension.Extension, page wire.WorkspaceUIID, raw json.RawMessage) (WorkspaceIntent, error) {
	installation, current, epoch, err := manager.workspaceInstallation(ctx, source)
	if err != nil {
		return WorkspaceIntent{}, err
	}
	intent, err := current.ParseConversationIntent(page, raw)
	if err != nil {
		return WorkspaceIntent{}, err
	}
	key, failure := outcome.Unpack(boundthreadadapt.Target(installation.OwnerScope, installation.ManagerScope,
		installation.InstallationScope, installation.ExtensionID, intent))
	if failure != nil {
		return WorkspaceIntent{}, errWorkspaceUnavailable
	}
	return WorkspaceIntent{key: key, installed: current, epoch: epoch}, nil
}

func (manager *Manager) workspaceKey(ctx context.Context, target WorkspaceIntent) (db.ExtensionConversationKey, error) {
	installation, _, epoch, err := manager.workspaceInstallation(ctx, target.installed)
	if err != nil || epoch != target.epoch {
		return db.ExtensionConversationKey{}, errWorkspaceUnavailable
	}
	verified := boundthreadadapt.Lookup(target.key)
	if verified.OwnerScope != installation.OwnerScope || verified.ManagerScope != installation.ManagerScope ||
		verified.InstallationScope != installation.InstallationScope || verified.ExtensionID != installation.ExtensionID {
		return db.ExtensionConversationKey{}, errWorkspaceUnavailable
	}
	return db.ExtensionConversationKey{ExtensionInstallation: installation, ScopeKind: verified.ScopeKind, ObjectRef: verified.ObjectRef}, nil
}

func (manager *Manager) WorkspaceStartAvailable(ctx context.Context, target WorkspaceIntent) bool {
	_, err := manager.workspaceKey(ctx, target)
	return err == nil && manager.opts.WorkspaceTurns != nil && manager.opts.WorkspaceTurns().Available(ctx)
}

type workspaceBinding struct {
	status       boundthread.Status
	conversation *assistantwire.SessionRef
	revision     int64
}

func (manager *Manager) SendWorkspaceFirstTurn(ctx context.Context, target WorkspaceIntent, operationID, text string) (*db.AssistantTurn, workspaceBinding, error) {
	return manager.admitWorkspaceTurn(ctx, target, 0, operationID, text)
}

func (manager *Manager) ReplaceWorkspaceConversation(ctx context.Context, target WorkspaceIntent, revision int64, operationID, text string) (*db.AssistantTurn, workspaceBinding, error) {
	if revision <= 0 {
		return nil, workspaceBinding{}, db.ErrExtensionBindingConflict
	}
	return manager.admitWorkspaceTurn(ctx, target, revision, operationID, text)
}

func (manager *Manager) admitWorkspaceTurn(ctx context.Context, target WorkspaceIntent, revision int64, operationID, text string) (*db.AssistantTurn, workspaceBinding, error) {
	key, err := manager.workspaceKey(ctx, target)
	if err != nil || manager.opts.WorkspaceTurns == nil {
		return nil, workspaceBinding{}, errWorkspaceUnavailable
	}
	scope := db.ExtensionTurnScope{Key: key, StorageID: target.installed.Record.StorageKey(), UpdatedAt: target.installed.Record.UpdatedAt, ReplaceRevision: revision}
	row, err := manager.opts.WorkspaceTurns().Admit(ctx, scope, principalOf(ctx).ID, operationID, text)
	if err != nil && !errors.Is(err, db.ErrExtensionBindingConflict) {
		return nil, workspaceBinding{}, err
	}
	status, root, currentRevision, resolveErr := manager.ResolveWorkspaceConversation(ctx, target)
	if resolveErr != nil {
		return nil, workspaceBinding{}, resolveErr
	}
	current := workspaceBinding{status: status, conversation: root, revision: currentRevision}
	if err != nil || status != boundthread.StatusActive() || row.TargetKey != root.MachineID+"/"+root.SessionID {
		return nil, current, db.ErrExtensionBindingConflict
	}
	return row, current, nil
}

func (manager *Manager) CheckWorkspaceBinding(ctx context.Context, target WorkspaceIntent, root assistantwire.SessionRef, revision int64) error {
	status, bound, current, err := manager.ResolveWorkspaceConversation(ctx, target)
	if err != nil {
		return err
	}
	if status != boundthread.StatusActive() || bound == nil || *bound != root || current != revision {
		return errWorkspaceUnavailable
	}
	return nil
}

type workspaceBindingWriter interface {
	UnbindExtensionConversation(context.Context, db.ExtensionConversationKey, int64) error
	InvalidateExtensionConversation(context.Context, db.ExtensionConversationKey, int64) error
}

func (manager *Manager) UnbindWorkspaceConversation(ctx context.Context, target WorkspaceIntent, revision int64) error {
	key, err := manager.workspaceKey(ctx, target)
	writer, ok := manager.store.(workspaceBindingWriter)
	if err != nil || !ok {
		return errWorkspaceUnavailable
	}
	return writer.UnbindExtensionConversation(ctx, key, revision)
}

func (manager *Manager) WorkspaceObjectDeleted(ctx context.Context, target WorkspaceIntent, revision int64) error {
	key, err := manager.workspaceKey(ctx, target)
	writer, ok := manager.store.(workspaceBindingWriter)
	if err != nil || !ok {
		return errWorkspaceUnavailable
	}
	return writer.InvalidateExtensionConversation(ctx, key, revision)
}

// ResolveWorkspaceConversation returns the state, optional logical root and revision for a host-side preflight.
// It never lists conversations or returns a target to the extension.
func (manager *Manager) ResolveWorkspaceConversation(ctx context.Context, target WorkspaceIntent) (boundthread.Status, *assistantwire.SessionRef, int64, error) {
	var absent boundthread.Status
	key, err := manager.workspaceKey(ctx, target)
	reader, ok := manager.store.(workspaceBindingReader)
	if err != nil || !ok {
		return absent, nil, 0, errWorkspaceUnavailable
	}
	row, err := reader.ExtensionConversationBinding(ctx, key)
	if err != nil {
		return absent, nil, 0, err
	}
	if manager.extensions.reg.SettingsMoved(key.ExtensionID, target.epoch) {
		return absent, nil, 0, errWorkspaceUnavailable
	}
	if row == nil {
		return boundthread.StatusUnbound(), nil, 0, nil
	}
	if row.ExtensionConversationKey != key {
		return absent, nil, 0, errWorkspaceUnavailable
	}
	status, failure := outcome.Unpack(boundthreadadapt.Resolve(row.Status, row.Conversation, row.Archived))
	if failure != nil {
		return absent, nil, 0, errWorkspaceUnavailable
	}
	if !status.HasConversation() {
		return status, nil, row.Revision, nil
	}
	return status, &row.Conversation, row.Revision, nil
}
