package startops

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

var ErrWorkspaceStartUnavailable = errors.New("workspace: stable session identity unavailable")
var ErrWorkspaceOperationReused = errors.New("workspace: operation id reused with different input")

type WorkspaceStore interface {
	InteractiveStore
	EnqueueExtensionTurn(context.Context, db.AssistantTurn, db.ExtensionTurnScope, assistantwire.SessionRef) (*db.AssistantTurn, error)
	ExtensionConversationBinding(context.Context, db.ExtensionConversationKey) (*db.ExtensionConversationBinding, error)
}

type WorkspaceTurns struct {
	store     WorkspaceStore
	defaults  func(context.Context) (string, string)
	launchers func(context.Context, string) ([]assistantwire.ConfiguredLauncher, error)
	newID     func() string
	wake      chan<- struct{}
}

func NewWorkspaceTurns(store WorkspaceStore, defaults func(context.Context) (string, string), launchers func(context.Context, string) ([]assistantwire.ConfiguredLauncher, error), newID func() string, wake chan<- struct{}) WorkspaceTurns {
	return WorkspaceTurns{store, defaults, launchers, newID, wake}
}

func (turns WorkspaceTurns) supports(ctx context.Context, machine, name string) bool {
	if turns.store == nil || machine == "" || name == "" || proto.IsExternalLauncher(name) {
		return false
	}
	launchers, err := turns.launchers(ctx, machine)
	if err != nil {
		return false
	}
	for _, launcher := range launchers {
		if launcher.Name == name {
			return !launcher.Assistant && cmp.Or(launcher.AgentType, launcher.Agent, launcher.Name) == "claude" &&
				(launcher.Source == "" || launcher.Source == "zshrc" || launcher.Source == "path" || launcher.Source == "persona")
		}
	}
	return false
}

func (turns WorkspaceTurns) Available(ctx context.Context) bool {
	machine, launcher := turns.defaults(ctx)
	return turns.supports(ctx, machine, launcher)
}

func (turns WorkspaceTurns) Admit(ctx context.Context, scope db.ExtensionTurnScope, device, id, text string) (*db.AssistantTurn, error) {
	op, ok := NormalizeOpID(id)
	if !ok || strings.TrimSpace(text) == "" {
		return nil, i18n.Err("http-status.bad_request")
	}
	if turns.store == nil {
		return nil, ErrWorkspaceStartUnavailable
	}
	input := db.ExtensionTurnInput{Key: scope.Key, ReplaceRevision: scope.ReplaceRevision, Text: text}
	intent, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(intent)
	turn := db.AssistantTurn{ID: string(op), DeviceID: sanitizeDeviceID(device), Digest: hex.EncodeToString(digest[:])}
	row, err := turns.store.AssistantTurn(ctx, turn.ID)
	if err == nil && row == nil {
		machine, launcher := turns.defaults(ctx)
		if !turns.supports(ctx, machine, launcher) {
			return nil, ErrWorkspaceStartUnavailable
		}
		input.Root = assistantwire.SessionRef{MachineID: machine, SessionID: turns.newID()}
		input.Launcher = launcher
		turn.Input, err = json.Marshal(struct {
			Workspace db.ExtensionTurnInput `json:"workspace"`
			Lang      i18n.Lang             `json:"lang,omitempty"`
		}{input, i18n.From(ctx)})
		if err != nil {
			return nil, err
		}
		row, err = turns.store.EnqueueExtensionTurn(ctx, turn, scope, input.Root)
	}
	if err != nil {
		return nil, err
	}
	if row == nil || row.Digest != turn.Digest {
		return nil, ErrWorkspaceOperationReused
	}
	WakeInteractiveTurns(turns.wake)
	return row, nil
}

func (turns WorkspaceTurns) Prepare(ctx context.Context, input db.ExtensionTurnInput, id string) (assistantwire.StartParams, error) {
	if !turns.supports(ctx, input.Root.MachineID, input.Launcher) {
		return assistantwire.StartParams{}, ErrWorkspaceStartUnavailable
	}
	row, err := turns.store.ExtensionConversationBinding(ctx, input.Key)
	if err != nil {
		return assistantwire.StartParams{}, err
	}
	if row == nil || row.Status != "active" || row.Archived || row.Conversation != input.Root {
		return assistantwire.StartParams{}, db.ErrExtensionBindingConflict
	}
	return assistantwire.StartParams{Text: input.Text, Launcher: input.Launcher, RequireLauncher: true,
		MachineID: input.Root.MachineID, NewSessionID: input.Root.SessionID, ClientMsgID: id}, nil
}
