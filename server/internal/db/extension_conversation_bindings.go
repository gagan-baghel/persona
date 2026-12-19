package db

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extension"
)

var ErrExtensionBindingConflict = errors.New("extension conversation binding changed or unavailable")

type ExtensionInstallation struct {
	OwnerScope, ManagerScope, InstallationScope, ExtensionID string
}

type ExtensionConversationKey struct {
	ExtensionInstallation
	ScopeKind, ObjectRef string
}

type ExtensionConversationBinding struct {
	ExtensionConversationKey
	Revision             int64
	Status               string
	Conversation         assistantwire.SessionRef
	Archived             bool
	CreatedAt, UpdatedAt time.Time
}

const extensionBindingInstallation = `owner_scope=$1 AND manager_scope=$2 AND installation_scope=$3 AND extension_id=$4`
const extensionBindingObject = extensionBindingInstallation + ` AND scope_kind=$5 AND object_ref=$6`

func (store *DB) ActiveExtensionBinding(ctx context.Context, root assistantwire.SessionRef, manager string, installed extension.Record) (*ExtensionConversationBinding, error) {
	row := &ExtensionConversationBinding{Conversation: root}
	err := store.pool.QueryRow(ctx, `SELECT binding.owner_scope, binding.manager_scope, binding.installation_scope,
		binding.extension_id, binding.scope_kind, binding.object_ref, binding.revision, binding.status
		FROM extension_conversation_bindings binding
		JOIN logical_conversations root ON root.machine_id=binding.machine_ref AND root.session_id=binding.logical_conversation_id
		JOIN plugins plugin ON plugin.id=$4 AND COALESCE(NULLIF(plugin.public_id,''),plugin.id)=binding.extension_id
		LEFT JOIN settings archive ON archive.key=$9
		WHERE binding.machine_ref=$1 AND binding.logical_conversation_id=$2 AND binding.manager_scope=$3
		AND binding.status='active' AND binding.installation_scope=$5 AND binding.extension_id=$6
		AND plugin.enabled AND plugin.updated_at=$7 AND plugin.version=$8 AND plugin.installed_at=$10
		AND root.deleted_at IS NULL AND NOT coalesce(archive.value->root.session_id <> 'null'::jsonb, false)`,
		root.MachineID, root.SessionID, manager, installed.StorageKey(), ExtensionInstallationScope(installed.StorageKey(), installed.InstalledAt),
		installed.ID, installed.UpdatedAt, installed.Version, conversationArchivedKey, installed.InstalledAt).
		Scan(&row.OwnerScope, &row.ManagerScope, &row.InstallationScope, &row.ExtensionID, &row.ScopeKind, &row.ObjectRef, &row.Revision, &row.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return row, err
}

// ExtensionConversationBinding reads the object and its logical root in one snapshot. History never supplies a target.
func (store *DB) ExtensionConversationBinding(ctx context.Context, key ExtensionConversationKey) (*ExtensionConversationBinding, error) {
	row := &ExtensionConversationBinding{ExtensionConversationKey: key}
	err := store.pool.QueryRow(ctx, `SELECT binding.revision, binding.status, binding.created_at, binding.updated_at,
		coalesce(root.machine_id,''), coalesce(root.session_id,''), coalesce(archive.value->root.session_id <> 'null'::jsonb, false)
		FROM (SELECT * FROM extension_conversation_bindings WHERE `+extensionBindingObject+`
			ORDER BY (status='active') DESC, revision DESC LIMIT 1) binding
		LEFT JOIN logical_conversations root ON binding.status='active' AND root.machine_id=binding.machine_ref
			AND root.session_id=binding.logical_conversation_id AND root.deleted_at IS NULL
		LEFT JOIN settings archive ON archive.key=$7`,
		key.OwnerScope, key.ManagerScope, key.InstallationScope, key.ExtensionID, key.ScopeKind, key.ObjectRef, conversationArchivedKey).
		Scan(&row.Revision, &row.Status, &row.CreatedAt, &row.UpdatedAt, &row.Conversation.MachineID, &row.Conversation.SessionID, &row.Archived)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return row, nil
}

func insertExtensionBinding(ctx context.Context, query conversationQuerier, key ExtensionConversationKey, root assistantwire.SessionRef) (int64, error) {
	var revision int64
	err := query.QueryRow(ctx, `INSERT INTO extension_conversation_bindings
		(owner_scope, manager_scope, installation_scope, extension_id, scope_kind, object_ref, machine_ref, logical_conversation_id)
		SELECT $1,$2,$3,$4,$5,$6,machine_id,session_id FROM logical_conversations
		WHERE machine_id=$7 AND session_id=$8 AND deleted_at IS NULL FOR SHARE
		ON CONFLICT DO NOTHING RETURNING revision`,
		key.OwnerScope, key.ManagerScope, key.InstallationScope, key.ExtensionID, key.ScopeKind, key.ObjectRef, root.MachineID, root.SessionID).Scan(&revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrExtensionBindingConflict
	}
	return revision, err
}

func (store *DB) CreateExtensionConversationBinding(ctx context.Context, key ExtensionConversationKey, root assistantwire.SessionRef) (int64, error) {
	return insertExtensionBinding(ctx, store.pool, key, root)
}

// Each transition consumes the observed revision. A later binding, even to the same root, gets a fresh revision.
func endExtensionBinding(ctx context.Context, query conversationQuerier, key ExtensionConversationKey, revision int64, status string, replacement assistantwire.SessionRef) error {
	var ended int64
	err := query.QueryRow(ctx, `UPDATE extension_conversation_bindings SET status=$8, revision=DEFAULT, updated_at=now()
		WHERE `+extensionBindingObject+` AND revision=$7 AND status='active'
		AND (machine_ref, logical_conversation_id) IS DISTINCT FROM ($9, $10)
		RETURNING revision`, key.OwnerScope, key.ManagerScope, key.InstallationScope, key.ExtensionID, key.ScopeKind, key.ObjectRef,
		revision, status, replacement.MachineID, replacement.SessionID).Scan(&ended)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrExtensionBindingConflict
	}
	return err
}

func (store *DB) UnbindExtensionConversation(ctx context.Context, key ExtensionConversationKey, revision int64) error {
	return endExtensionBinding(ctx, store.pool, key, revision, "unbound", assistantwire.SessionRef{})
}

func (store *DB) InvalidateExtensionConversation(ctx context.Context, key ExtensionConversationKey, revision int64) error {
	return endExtensionBinding(ctx, store.pool, key, revision, "invalidated", assistantwire.SessionRef{})
}

func (store *DB) InvalidateExtensionInstallation(ctx context.Context, installation ExtensionInstallation) error {
	_, err := store.pool.Exec(ctx, `UPDATE extension_conversation_bindings SET status='invalidated', installation_revoked=true, revision=DEFAULT, updated_at=now()
		WHERE `+extensionBindingInstallation+` AND status='active'`, installation.OwnerScope, installation.ManagerScope,
		installation.InstallationScope, installation.ExtensionID)
	return err
}

func (store *DB) ReplaceExtensionConversationBinding(ctx context.Context, key ExtensionConversationKey, revision int64, root assistantwire.SessionRef) (int64, error) {
	var next int64
	err := conversationTransaction(ctx, store, func(ctx context.Context, tx pgx.Tx) error {
		if err := endExtensionBinding(ctx, tx, key, revision, "replaced", root); err != nil {
			return err
		}
		var err error
		next, err = insertExtensionBinding(ctx, tx, key, root)
		return err
	})
	if err != nil {
		return 0, err
	}
	return next, nil
}
