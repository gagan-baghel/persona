package db

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func bindingKey(reference string) ExtensionConversationKey {
	return ExtensionConversationKey{
		ExtensionInstallation: ExtensionInstallation{OwnerScope: "owner", ManagerScope: "manager", InstallationScope: "install", ExtensionID: "example"},
		ScopeKind:             "list", ObjectRef: reference,
	}
}

func bindingRoot(t *testing.T, store *DB, session string) assistantwire.SessionRef {
	t.Helper()
	root := assistantwire.SessionRef{MachineID: "machine", SessionID: session}
	if err := store.AdoptConversation(t.Context(), root.MachineID, session, "segment-"+session, "codex", "history-"+session); err != nil {
		t.Fatal(err)
	}
	return root
}

func readBinding(t *testing.T, store *DB, key ExtensionConversationKey, status string, root assistantwire.SessionRef) *ExtensionConversationBinding {
	t.Helper()
	row, err := store.ExtensionConversationBinding(t.Context(), key)
	if err != nil || row == nil || row.ExtensionConversationKey != key || row.Status != status || row.Conversation != root ||
		row.Revision <= 0 || row.CreatedAt.IsZero() || row.UpdatedAt.Before(row.CreatedAt) {
		t.Fatalf("want %s binding to %+v, got %+v, %v", status, root, row, err)
	}
	return row
}

func TestExtensionBindingWriteReceipt(t *testing.T) {
	store, _ := historyDB(t)
	ctx, key := t.Context(), bindingKey("obj_aaaa")
	revision, err := store.CreateExtensionConversationBinding(ctx, key, bindingRoot(t, store, "root"))
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Minute)
	if err := store.ClaimExtensionWrite(ctx, "expired", revision, time.Now().Add(-time.Minute)); !errors.Is(err, ErrExtensionBindingConflict) {
		t.Fatalf("expired claim: %v", err)
	}
	if err := store.ClaimExtensionWrite(ctx, "request", revision, deadline); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ExtensionWriteReceipt(ctx, "request"); !errors.Is(err, ErrExtensionBindingConflict) {
		t.Fatalf("in-flight replay: %v", err)
	}
	if err := store.CompleteExtensionWrite(ctx, "request", json.RawMessage(`{"revision":19}`)); err != nil {
		t.Fatal(err)
	}
	if err := store.CompleteExtensionWrite(ctx, "request", json.RawMessage(`{"revision":20}`)); !errors.Is(err, ErrExtensionBindingConflict) {
		t.Fatalf("receipt overwritten: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE extension_write_receipts SET expires_at=now() WHERE request_id='request'`); err != nil {
		t.Fatal(err)
	}
	if err := store.ClaimExtensionWrite(ctx, "another", revision, deadline); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ExtensionWriteReceipt(ctx, "request"); !errors.Is(err, ErrExtensionBindingConflict) {
		t.Fatalf("expired replay: %v", err)
	}
	if err := store.ClaimExtensionWrite(ctx, "request", revision, deadline); !errors.Is(err, ErrExtensionBindingConflict) {
		t.Fatalf("reused request: %v", err)
	}
	if err := store.UnbindExtensionConversation(ctx, key, revision); err != nil {
		t.Fatal(err)
	}
	if err := store.ClaimExtensionWrite(ctx, "revoked", revision, deadline); !errors.Is(err, ErrExtensionBindingConflict) {
		t.Fatalf("revoked claim: %v", err)
	}
}

func TestExtensionBindingSameSessionAcrossMachines(t *testing.T) {
	store, _ := historyDB(t)
	ctx := t.Context()
	var widened bool
	if err := store.pool.QueryRow(ctx, `SELECT indisunique AND indnkeyatts = 2 AND indpred IS NOT NULL
		AND pg_get_indexdef(indexrelid, 1, false) = 'machine_ref'
		AND pg_get_indexdef(indexrelid, 2, false) = 'logical_conversation_id'
		FROM pg_index WHERE indexrelid = 'extension_binding_active_conversation'::regclass`).Scan(&widened); err != nil || !widened {
		t.Fatalf("active conversation index: %v, %v", widened, err)
	}
	key, other := bindingKey("obj_aaaa"), bindingKey("obj_bbbb")
	first := bindingRoot(t, store, "shared")
	second := assistantwire.SessionRef{MachineID: "another", SessionID: first.SessionID}
	if err := store.AdoptConversation(ctx, second.MachineID, second.SessionID, "another-segment", "codex", "another-history"); err != nil {
		t.Fatal(err)
	}
	revision, err := store.CreateExtensionConversationBinding(ctx, key, first)
	if err != nil {
		t.Fatal(err)
	}
	occupied, err := store.CreateExtensionConversationBinding(ctx, other, second)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UnbindExtensionConversation(ctx, other, occupied); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReplaceExtensionConversationBinding(ctx, key, revision, second); err != nil {
		t.Fatal(err)
	}
	readBinding(t, store, key, "active", second)
}

func TestExtensionBindingLifecycle(t *testing.T) {
	store, _ := historyDB(t)
	ctx := t.Context()
	key, other := bindingKey("obj_aaaa"), bindingKey("obj_bbbb")
	first, second := bindingRoot(t, store, "first"), bindingRoot(t, store, "second")
	if err := store.PutConversationPage(ctx, ConversationPage{MachineID: first.MachineID, SessionID: first.SessionID,
		History: "history-first", Revision: 1, ThroughSeq: 1, Tail: true, Items: []proto.Item{historyItem("message", 1, "Keep me")}}); err != nil {
		t.Fatal(err)
	}
	if row, err := store.ExtensionConversationBinding(ctx, key); err != nil || row != nil {
		t.Fatalf("lookup created a binding: %+v, %v", row, err)
	}
	revision, err := store.CreateExtensionConversationBinding(ctx, key, first)
	if err != nil {
		t.Fatal(err)
	}
	if readBinding(t, store, key, "active", first).Revision != revision {
		t.Fatal("wrong initial revision")
	}
	occupied, err := store.CreateExtensionConversationBinding(ctx, other, second)
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []assistantwire.SessionRef{first, second, {MachineID: "wrong", SessionID: "first"}} {
		if _, err := store.ReplaceExtensionConversationBinding(ctx, key, revision, target); !errors.Is(err, ErrExtensionBindingConflict) {
			t.Fatalf("bad replacement %+v: %v", target, err)
		}
		if readBinding(t, store, key, "active", first).Revision != revision {
			t.Fatal("failed replacement changed the old binding")
		}
	}
	if err := store.UnbindExtensionConversation(ctx, other, occupied); err != nil {
		t.Fatal(err)
	}
	readBinding(t, store, other, "unbound", assistantwire.SessionRef{})
	next, err := store.ReplaceExtensionConversationBinding(ctx, key, revision, second)
	if err != nil || next <= revision {
		t.Fatalf("replace: %d, %v", next, err)
	}
	var prior string
	if err := store.pool.QueryRow(ctx, `SELECT status FROM extension_conversation_bindings WHERE logical_conversation_id='first'`).Scan(&prior); err != nil || prior != "replaced" {
		t.Fatalf("former binding: %q, %v", prior, err)
	}
	if err := store.UnbindExtensionConversation(ctx, key, revision); !errors.Is(err, ErrExtensionBindingConflict) {
		t.Fatalf("stale unbind: %v", err)
	}
	if readBinding(t, store, key, "active", second).Revision != next {
		t.Fatal("unexpected replacement revision")
	}
	if err := store.InvalidateExtensionConversation(ctx, key, next); err != nil {
		t.Fatal(err)
	}
	readBinding(t, store, key, "invalidated", assistantwire.SessionRef{})
	if _, err := store.CreateExtensionConversationBinding(ctx, key, first); err != nil {
		t.Fatal(err)
	}
	if err := store.UnbindExtensionConversation(ctx, key, revision); !errors.Is(err, ErrExtensionBindingConflict) {
		t.Fatalf("stale unbind after rebinding the same root: %v", err)
	}
	items, err := store.ConversationItems(ctx, first.MachineID, first.SessionID, "history-first", 0, 1, 10, true)
	if err != nil || len(items) != 1 || items[0].Item.Text != "Keep me" {
		t.Fatalf("lost history: %v, %v", items, err)
	}
}

func TestExtensionBindingIsolationAndDisable(t *testing.T) {
	store, _ := historyDB(t)
	ctx := t.Context()
	key := bindingKey("obj_aaaa")
	root := bindingRoot(t, store, "first")
	revision, err := store.CreateExtensionConversationBinding(ctx, key, root)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*ExtensionConversationKey){
		func(key *ExtensionConversationKey) { key.OwnerScope = "other" },
		func(key *ExtensionConversationKey) { key.ManagerScope = "other" },
		func(key *ExtensionConversationKey) { key.InstallationScope = "other" },
		func(key *ExtensionConversationKey) { key.ExtensionID = "other" },
		func(key *ExtensionConversationKey) { key.ScopeKind = "other" },
		func(key *ExtensionConversationKey) { key.ObjectRef = "obj_bbbb" },
	} {
		other := key
		change(&other)
		if row, err := store.ExtensionConversationBinding(ctx, other); err != nil || row != nil {
			t.Fatalf("foreign read: %+v, %v", row, err)
		}
		if err := store.InvalidateExtensionConversation(ctx, other, revision); !errors.Is(err, ErrExtensionBindingConflict) {
			t.Fatalf("foreign write: %v", err)
		}
	}
	other := key
	other.InstallationScope = "reinstalled"
	second := bindingRoot(t, store, "second")
	if _, err := store.CreateExtensionConversationBinding(ctx, other, second); err != nil {
		t.Fatal(err)
	}
	if err := store.InvalidateExtensionInstallation(ctx, key.ExtensionInstallation); err != nil {
		t.Fatal(err)
	}
	invalidated := readBinding(t, store, key, "invalidated", assistantwire.SessionRef{})
	var revoked bool
	if err := store.pool.QueryRow(ctx, `SELECT installation_revoked FROM extension_conversation_bindings WHERE revision=$1`, invalidated.Revision).Scan(&revoked); err != nil || !revoked {
		t.Fatalf("installation revocation treated as object deletion: %v", err)
	}
	readBinding(t, store, other, "active", second)
}

func TestExtensionBindingLogicalRoot(t *testing.T) {
	store, _ := historyDB(t)
	ctx := t.Context()
	operation := prepareLogicalSwitch(t, store)
	if err := store.ActivateConversationSegment(ctx, "root-machine", "root-chat", operation.OperationID, 1); err != nil {
		t.Fatal(err)
	}
	key := bindingKey("obj_aaaa")
	segment := assistantwire.SessionRef{MachineID: "target-machine", SessionID: "target-chat"}
	if _, err := store.CreateExtensionConversationBinding(ctx, key, segment); !errors.Is(err, ErrExtensionBindingConflict) {
		t.Fatalf("accepted physical alias: %v", err)
	}
	root := assistantwire.SessionRef{MachineID: "root-machine", SessionID: "root-chat"}
	if _, err := store.CreateExtensionConversationBinding(ctx, key, root); err != nil {
		t.Fatal(err)
	}
	if err := store.PutSetting(ctx, conversationArchivedKey, map[string]string{root.SessionID: "2026-01-01T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	if !readBinding(t, store, key, "active", root).Archived {
		t.Fatal("archive not visible")
	}
	if err := store.PutConversationDeletion(ctx, root.MachineID, root.SessionID, json.RawMessage(`{"session_id":"root-chat"}`)); err != nil {
		t.Fatal(err)
	}
	readBinding(t, store, key, "active", assistantwire.SessionRef{})
}

func TestExtensionBindingRevocationRetainsWork(t *testing.T) {
	store, _ := historyDB(t)
	ctx := t.Context()
	record, scope := storageFixture(t, store, "example")
	if _, err := store.ExtensionStorage(ctx, scope, fixtureInitial(), fixtureStorageUpdate("saved work")); err != nil {
		t.Fatal(err)
	}
	key := bindingKey("obj_aaaa")
	key.InstallationScope = ExtensionInstallationScope(record.StorageKey(), record.InstalledAt)
	root := bindingRoot(t, store, "discussion")
	for _, action := range []string{"unbound", "invalidated", "disable", "uninstall"} {
		revision, err := store.CreateExtensionConversationBinding(ctx, key, root)
		if err != nil {
			t.Fatal(err)
		}
		switch action {
		case "unbound":
			err = store.UnbindExtensionConversation(ctx, key, revision)
		case "invalidated":
			err = store.InvalidateExtensionConversation(ctx, key, revision)
		case "disable":
			record.NewInstallation, record.Enabled = false, false
			err = store.PutExtension(ctx, record)
		case "uninstall":
			err = store.DeleteExtensionRecordRetainingData(ctx, record, true)
		}
		if err != nil {
			t.Fatal(err)
		}
		if action == "disable" {
			record.Enabled = true
			if err := store.PutExtension(ctx, record); err != nil {
				t.Fatal(err)
			}
		}
		want := "invalidated"
		if action == "unbound" {
			want = action
		}
		readBinding(t, store, key, want, assistantwire.SessionRef{})
		var work string
		if err := store.pool.QueryRow(ctx, `SELECT state->>'value' FROM extension_storage_spaces WHERE extension_key=$1`, record.ID).Scan(&work); err != nil || work != "saved work" {
			t.Fatalf("%s lost work: %s, %v", action, work, err)
		}
	}
}

func TestExtensionBindingRemovalFollowsInstallation(t *testing.T) {
	for _, mode := range []string{"record", "slot"} {
		t.Run(mode, func(t *testing.T) {
			store, _ := historyDB(t)
			ctx := t.Context()
			record, _ := storageFixture(t, store, "example")
			key := bindingKey("obj_aaaa")
			key.InstallationScope = ExtensionInstallationScope(record.StorageKey(), record.InstalledAt)
			root := bindingRoot(t, store, "discussion")
			if _, err := store.CreateExtensionConversationBinding(ctx, key, root); err != nil {
				t.Fatal(err)
			}
			stale := record
			stale.Version = "older"
			if err := store.DeleteExtensionRecord(ctx, stale); err == nil {
				t.Fatal("stale removal succeeded")
			}
			readBinding(t, store, key, "active", root)
			var err error
			if mode == "record" {
				err = store.DeleteExtensionRecord(ctx, record)
			} else {
				err = store.DeleteExtension(ctx, record.StorageKey())
			}
			if err != nil {
				t.Fatal(err)
			}
			readBinding(t, store, key, "invalidated", assistantwire.SessionRef{})
		})
	}
}

func TestExtensionBindingConcurrentClaims(t *testing.T) {
	for _, conflict := range []string{"object", "conversation", "replace"} {
		t.Run(conflict, func(t *testing.T) {
			store, _ := historyDB(t)
			ctx := t.Context()
			key := bindingKey("obj_aaaa")
			keys := [2]ExtensionConversationKey{key, key}
			roots := [2]assistantwire.SessionRef{bindingRoot(t, store, "first"), bindingRoot(t, store, "second")}
			var revision int64
			switch conflict {
			case "conversation":
				keys[1].OwnerScope = "another-owner"
				roots[1] = roots[0]
			case "replace":
				var err error
				revision, err = store.CreateExtensionConversationBinding(ctx, key, bindingRoot(t, store, "initial"))
				if err != nil {
					t.Fatal(err)
				}
			}
			start := make(chan struct{})
			results := make(chan error, len(keys))
			for index := range keys {
				go func() {
					<-start
					var err error
					if conflict == "replace" {
						_, err = store.ReplaceExtensionConversationBinding(ctx, keys[index], revision, roots[index])
					} else {
						_, err = store.CreateExtensionConversationBinding(ctx, keys[index], roots[index])
					}
					results <- err
				}()
			}
			close(start)
			first, second := <-results, <-results
			if first == nil {
				first, second = second, first
			}
			if !errors.Is(first, ErrExtensionBindingConflict) || second != nil {
				t.Fatalf("expected one winner, got %v and %v", first, second)
			}
			var active int
			if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM extension_conversation_bindings WHERE status='active'`).Scan(&active); err != nil || active != 1 {
				t.Fatalf("active rows = %d, %v", active, err)
			}
		})
	}
}
