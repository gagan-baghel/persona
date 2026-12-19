package db

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

type ExtensionTurnScope struct {
	Key             ExtensionConversationKey
	StorageID       string
	UpdatedAt       time.Time
	ReplaceRevision int64
}

type ExtensionTurnInput struct {
	Key             ExtensionConversationKey `json:"key"`
	ReplaceRevision int64                    `json:"replace_revision,omitempty"`
	Root            assistantwire.SessionRef `json:"root"`
	Launcher        string                   `json:"launcher"`
	Text            string                   `json:"text"`
}

func ExtensionInstallationScope(storage string, installed time.Time) string {
	return storage + "@" + strconv.FormatInt(installed.UnixMicro(), 10)
}

func (store *DB) EnqueueExtensionTurn(ctx context.Context, turn AssistantTurn, scope ExtensionTurnScope, root assistantwire.SessionRef) (*AssistantTurn, error) {
	var receipt *AssistantTurn
	err := conversationTransaction(ctx, store, func(ctx context.Context, tx pgx.Tx) error {
		turn.TargetKey = root.MachineID + "/" + root.SessionID
		var err error
		receipt, err = insertAssistantTurn(ctx, tx, turn)
		if err != nil || receipt == nil {
			return err
		}
		var installed time.Time
		err = tx.QueryRow(ctx, `SELECT installed_at FROM plugins WHERE id=$1 AND enabled AND updated_at=$2
			AND COALESCE(NULLIF(public_id,''),id)=$3 FOR SHARE`, scope.StorageID, scope.UpdatedAt, scope.Key.ExtensionID).Scan(&installed)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && ExtensionInstallationScope(scope.StorageID, installed) != scope.Key.InstallationScope {
			return ErrExtensionBindingConflict
		}
		if err != nil {
			return err
		}
		key := scope.Key
		var revision int64
		var status string
		var revoked bool
		err = tx.QueryRow(ctx, `SELECT revision, status, installation_revoked FROM extension_conversation_bindings WHERE `+extensionBindingObject+`
			ORDER BY revision DESC LIMIT 1 FOR UPDATE`, key.OwnerScope, key.ManagerScope, key.InstallationScope,
			key.ExtensionID, key.ScopeKind, key.ObjectRef).Scan(&revision, &status, &revoked)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		switch {
		case scope.ReplaceRevision != 0 && scope.ReplaceRevision != revision:
			return ErrExtensionBindingConflict
		case status == "invalidated":
			if scope.ReplaceRevision == 0 && !revoked {
				return ErrExtensionBindingConflict
			}
		case scope.ReplaceRevision != 0:
			if err := endExtensionBinding(ctx, tx, key, revision, "replaced", root); err != nil {
				return err
			}
		}
		if _, err = tx.Exec(ctx, `INSERT INTO logical_conversations(machine_id,session_id,history)
			VALUES ($1,$2,'logical:' || $2)`, root.MachineID, root.SessionID); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO conversation_segments
			(id,logical_machine,logical_session,ordinal,machine_id,session_id,engine,source_history,seq_offset,state)
			VALUES ($2,$1,$2,1,$1,$2,'claude','',0,'active')`, root.MachineID, root.SessionID); err != nil {
			return err
		}
		_, err = insertExtensionBinding(ctx, tx, scope.Key, root)
		return err
	})
	if err != nil {
		return nil, err
	}
	if receipt == nil {
		return store.AssistantTurn(ctx, turn.ID)
	}
	return receipt, nil
}
