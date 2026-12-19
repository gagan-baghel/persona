package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistant/boundthread"
	"github.com/nwverse/persona/server/internal/assistant/startops"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

const firstWorkspaceOp = "293aabae-a0cc-4a80-8097-cb2b5bbedbd0"
const otherWorkspaceOp = "3a92eb31-a963-40e7-a4fa-79b981927193"

func workspaceTurnFixture(t *testing.T) (*Manager, context.Context, WorkspaceIntent, *db.DB) {
	t.Helper()
	manager, ctx, source := workspaceFixture(t)
	store, managerID := tokenRecordOn(t)
	if err := store.TruncateForTest(ctx); err != nil {
		t.Fatal(err)
	}
	manager.store, manager.opts.ManagerID = store, managerID
	installed := manager.extensions.reg.GetExact(source.Record.ID)
	installed.Record.UpdatedAt = installed.Record.InstalledAt
	installed.Record.Manifest = json.RawMessage(`{}`)
	if err := store.PutExtension(ctx, installed.Record); err != nil {
		t.Fatal(err)
	}
	target, err := manager.ValidateWorkspaceIntent(ctx, manager.extensions.reg.SnapshotExact(source.Record.ID), "lists", json.RawMessage(listIntent))
	if err != nil {
		t.Fatal(err)
	}
	manager.opts.WorkspaceTurns = workspaceTurnHost(store, proto.Launcher{Name: "local", Agent: "claude", Source: "path"})
	return manager, ctx, target, store
}

func workspaceTurnHost(store *db.DB, launcher proto.Launcher) func() WorkspaceTurns {
	return func() WorkspaceTurns {
		return startops.NewWorkspaceTurns(store, func(context.Context) (string, string) { return "machine", launcher.Name },
			func(context.Context, string) ([]assistantwire.ConfiguredLauncher, error) {
				return []assistantwire.ConfiguredLauncher{{Launcher: launcher}}, nil
			}, func() string { return "root-" + randomHex(12) }, nil)
	}
}

func checkWorkspaceRows(t *testing.T, store *db.DB, want int) {
	t.Helper()
	if err := store.Transaction(t.Context(), func(tx pgx.Tx) error {
		for _, table := range []string{"assistant_turn_queue", "logical_conversations", "conversation_segments", "extension_conversation_bindings"} {
			var count int
			if err := tx.QueryRow(t.Context(), "SELECT count(*) FROM "+table).Scan(&count); err != nil || count != want {
				t.Errorf("%s: got %d rows, want %d, %v", table, count, want, err)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestWorkspaceFirstTurnConcurrent(t *testing.T) {
	for _, test := range []struct {
		name, id, text string
		want           error
	}{
		{"replay", firstWorkspaceOp, "Compare", nil},
		{"changed", firstWorkspaceOp, "Different", startops.ErrWorkspaceOperationReused},
		{"competing", otherWorkspaceOp, "Compare", db.ErrExtensionBindingConflict},
	} {
		t.Run(test.name, func(t *testing.T) {
			manager, ctx, target, store := workspaceTurnFixture(t)
			other := withPrincipal(ctx, principal{Hub: "owner-hub", ID: "second-device", Role: roleFull})
			type result struct {
				row *db.AssistantTurn
				ref *assistantwire.SessionRef
				err error
			}
			results := make(chan result, 2)
			start := make(chan struct{})
			send := func(ctx context.Context, id, text string) {
				<-start
				row, binding, err := manager.SendWorkspaceFirstTurn(ctx, target, id, text)
				results <- result{row, binding.conversation, err}
			}
			go send(ctx, firstWorkspaceOp, "Compare")
			go send(other, test.id, test.text)
			close(start)
			winner, second := <-results, <-results
			if winner.err != nil {
				winner, second = second, winner
			}
			if winner.err != nil || winner.row == nil || winner.row.State != "queued" || !errors.Is(second.err, test.want) {
				t.Fatalf("admissions: %+v, %+v", winner, second)
			}
			if test.want == nil && (second.row == nil || second.row.ID != winner.row.ID || second.row.DeviceID != winner.row.DeviceID || string(second.row.Input) != string(winner.row.Input)) {
				t.Fatal("replay did not return the original receipt")
			}
			status, root, _, err := manager.ResolveWorkspaceConversation(other, target)
			if err != nil || status != boundthread.StatusActive() || root == nil {
				t.Fatalf("first tool lookup: %v, %v, %v", status, root, err)
			}
			if test.want == db.ErrExtensionBindingConflict && (second.row != nil || second.ref == nil || *second.ref != *root) {
				t.Fatalf("loser lost its conflict target: %+v", second)
			}
			checkWorkspaceRows(t, store, 1)
			claim, err := store.ClaimAssistantTurn(ctx)
			if err != nil || claim == nil || claim.ID != winner.row.ID {
				t.Fatalf("claim: %v, %v", claim, err)
			}
			var input struct{ Workspace db.ExtensionTurnInput }
			if err := json.Unmarshal(claim.Input, &input); err != nil {
				t.Fatal(err)
			}
			params, err := manager.opts.WorkspaceTurns().(startops.WorkspaceTurns).Prepare(ctx, input.Workspace, claim.ID)
			if err != nil || params.Main || params.NewSessionID != root.SessionID || params.MachineID != root.MachineID || params.ClientMsgID != claim.ID || !params.RequireLauncher {
				t.Fatalf("reserved start: %+v, %v", params, err)
			}
			if err := store.SettleAssistantTurn(ctx, *claim, "done", json.RawMessage(`{"session":{}}`), 0); err != nil {
				t.Fatal(err)
			}
			replay, _, err := manager.SendWorkspaceFirstTurn(other, target, claim.ID, params.Text)
			if err != nil || replay == nil || replay.State != "done" || replay.Input != nil || replay.TargetKey != root.MachineID+"/"+root.SessionID {
				t.Fatalf("settled replay: %v, %v", replay, err)
			}
			if extra, err := store.ClaimAssistantTurn(ctx); err != nil || extra != nil {
				t.Fatalf("extra dispatch: %v, %v", extra, err)
			}
		})
	}
}

func TestWorkspaceReplaceInvalidatedRevision(t *testing.T) {
	manager, ctx, target, _ := workspaceTurnFixture(t)
	if _, _, err := manager.SendWorkspaceFirstTurn(ctx, target, firstWorkspaceOp, "First"); err != nil {
		t.Fatal(err)
	}
	_, first, revision, err := manager.ResolveWorkspaceConversation(ctx, target)
	if err != nil || first == nil {
		t.Fatalf("first binding: %v, %v", first, err)
	}
	if err := manager.WorkspaceObjectDeleted(ctx, target, revision); err != nil {
		t.Fatal(err)
	}
	status, _, invalidated, err := manager.ResolveWorkspaceConversation(ctx, target)
	if err != nil || status != boundthread.StatusInvalidated() || invalidated <= revision {
		t.Fatalf("invalidation: %v, %d, %v", status, invalidated, err)
	}
	if _, _, err := manager.ReplaceWorkspaceConversation(ctx, target, revision, otherWorkspaceOp, "New"); !errors.Is(err, db.ErrExtensionBindingConflict) {
		t.Fatalf("stale revision: %v", err)
	}
	if _, _, err := manager.ReplaceWorkspaceConversation(ctx, target, invalidated, otherWorkspaceOp, "New"); err != nil {
		t.Fatal(err)
	}
	_, next, current, err := manager.ResolveWorkspaceConversation(ctx, target)
	if err != nil || next == nil || *next == *first || current <= invalidated {
		t.Fatalf("new binding: %v, %d, %v", next, current, err)
	}
	if err := manager.UnbindWorkspaceConversation(ctx, target, current); err != nil {
		t.Fatal(err)
	}
	if _, _, err := manager.ReplaceWorkspaceConversation(ctx, target, invalidated, "07156a76-321a-46a6-87ac-d85d25f67022", "Stale"); !errors.Is(err, db.ErrExtensionBindingConflict) {
		t.Fatalf("historical invalidation accepted after unbind: %v", err)
	}
}

func TestWorkspaceFirstTurnRequiresAuthorityAndStableIdentity(t *testing.T) {
	manager, ctx, target, store := workspaceTurnFixture(t)
	if !manager.WorkspaceStartAvailable(ctx, target) {
		t.Fatal("native launcher unavailable")
	}
	for _, other := range []context.Context{t.Context(), withPrincipal(ctx, principal{Hub: "other", Role: roleFull, ID: "device"})} {
		if _, _, err := manager.SendWorkspaceFirstTurn(other, target, firstWorkspaceOp, "Compare"); !errors.Is(err, errWorkspaceUnavailable) {
			t.Fatalf("untrusted send: %v", err)
		}
	}
	for _, launcher := range []proto.Launcher{{Name: "codex", Agent: "codex"}, {Name: "remote", Agent: "claude", Assistant: true}, {Name: "other", Source: "runtime"}} {
		manager.opts.WorkspaceTurns = workspaceTurnHost(store, launcher)
		if manager.WorkspaceStartAvailable(ctx, target) {
			t.Fatalf("advertised %s", launcher.Name)
		}
		if _, _, err := manager.SendWorkspaceFirstTurn(ctx, target, firstWorkspaceOp, "Compare"); !errors.Is(err, startops.ErrWorkspaceStartUnavailable) {
			t.Fatalf("unsupported start: %v", err)
		}
	}
	manager.opts.WorkspaceTurns = workspaceTurnHost(store, proto.Launcher{Name: "local", Agent: "claude"})
	changed := target.installed.Record
	changed.UpdatedAt = changed.UpdatedAt.Add(time.Second)
	if err := store.PutExtension(ctx, changed); err != nil {
		t.Fatal(err)
	}
	if _, _, err := manager.SendWorkspaceFirstTurn(ctx, target, firstWorkspaceOp, "Compare"); !errors.Is(err, db.ErrExtensionBindingConflict) {
		t.Fatalf("stale installation: %v", err)
	}
	if row, err := store.AssistantTurn(ctx, firstWorkspaceOp); err != nil || row != nil {
		t.Fatalf("unauthorized receipt: %v, %v", row, err)
	}
}

func TestWorkspaceConversationLifecycle(t *testing.T) {
	manager, ctx, target, store := workspaceTurnFixture(t)
	if _, _, err := manager.SendWorkspaceFirstTurn(ctx, target, firstWorkspaceOp, "Compare"); err != nil {
		t.Fatal(err)
	}
	status, first, revision, err := manager.ResolveWorkspaceConversation(ctx, target)
	if err != nil || status != boundthread.StatusActive() || first == nil || manager.CheckWorkspaceBinding(ctx, target, *first, revision) != nil {
		t.Fatalf("active binding: %v, %v, %v", status, first, err)
	}
	if err := store.PutConversationPage(ctx, db.ConversationPage{MachineID: first.MachineID, SessionID: first.SessionID,
		History: "original", Revision: 1, ThroughSeq: 1, Tail: true, Items: []proto.Item{{ID: "line", Seq: 1, Role: "user", Kind: proto.KindText, Text: "Compare"}}}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutSetting(ctx, "assistant.archived", map[string]time.Time{first.SessionID: time.Now()}); err != nil {
		t.Fatal(err)
	}
	status, archived, current, err := manager.ResolveWorkspaceConversation(ctx, target)
	if err != nil || status != boundthread.StatusArchived() || archived == nil || *archived != *first || current != revision || manager.CheckWorkspaceBinding(ctx, target, *first, revision) == nil {
		t.Fatalf("archived binding: %v, %v, %v", status, archived, err)
	}
	if row, binding, err := manager.SendWorkspaceFirstTurn(ctx, target, otherWorkspaceOp, "New"); !errors.Is(err, db.ErrExtensionBindingConflict) || row != nil || binding.conversation == nil || *binding.conversation != *first {
		t.Fatalf("implicit replacement: %v, %v, %v", row, binding, err)
	}
	if err := store.PutSetting(ctx, "assistant.archived", map[string]time.Time{}); err != nil || manager.CheckWorkspaceBinding(ctx, target, *first, revision) != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, _, err := manager.ReplaceWorkspaceConversation(ctx, target, revision, otherWorkspaceOp, "New"); err != nil {
		t.Fatal(err)
	}
	_, next, nextRevision, err := manager.ResolveWorkspaceConversation(ctx, target)
	if err != nil || next == nil || *next == *first || nextRevision == revision || manager.CheckWorkspaceBinding(ctx, target, *first, revision) == nil {
		t.Fatalf("replacement: %v, %v", next, err)
	}
	if _, _, err := manager.ReplaceWorkspaceConversation(ctx, target, revision, otherWorkspaceOp, "New"); err != nil {
		t.Fatalf("replacement replay: %v", err)
	}
	if _, _, err := manager.SendWorkspaceFirstTurn(ctx, target, otherWorkspaceOp, "New"); !errors.Is(err, startops.ErrWorkspaceOperationReused) {
		t.Fatalf("reused operation without replacement consent: %v", err)
	}
	if err := manager.UnbindWorkspaceConversation(ctx, target, revision); !errors.Is(err, db.ErrExtensionBindingConflict) {
		t.Fatalf("stale unbind: %v", err)
	}
	if err := manager.UnbindWorkspaceConversation(ctx, target, nextRevision); err != nil {
		t.Fatal(err)
	}
	status, ref, _, err := manager.ResolveWorkspaceConversation(ctx, target)
	if err != nil || status != boundthread.StatusUnbound() || ref != nil || manager.CheckWorkspaceBinding(ctx, target, *next, nextRevision) == nil {
		t.Fatalf("unbind: %v, %v, %v", status, ref, err)
	}
	items, err := store.ConversationItems(ctx, first.MachineID, first.SessionID, "original", 0, 1, 10, true)
	if err != nil || len(items) != 1 || items[0].Item.Text != "Compare" {
		t.Fatalf("old history: %v, %v", items, err)
	}
}

func TestWorkspaceRevocationBeforeDispatch(t *testing.T) {
	for _, action := range []string{"delete-object", "disable", "uninstall"} {
		t.Run(action, func(t *testing.T) {
			manager, ctx, target, store := workspaceTurnFixture(t)
			row, _, err := manager.SendWorkspaceFirstTurn(ctx, target, firstWorkspaceOp, "Compare")
			if err != nil {
				t.Fatal(err)
			}
			_, root, revision, err := manager.ResolveWorkspaceConversation(ctx, target)
			if err != nil || root == nil {
				t.Fatalf("root: %v, %v", root, err)
			}
			var input struct{ Workspace db.ExtensionTurnInput }
			if err := json.Unmarshal(row.Input, &input); err != nil {
				t.Fatal(err)
			}
			record := target.installed.Record
			switch action {
			case "delete-object":
				err = manager.WorkspaceObjectDeleted(ctx, target, revision)
			case "disable":
				record.Enabled = false
				err = store.PutExtension(ctx, record)
			case "uninstall":
				err = store.DeleteExtensionRecordRetainingData(ctx, record, true)
			}
			if err != nil {
				t.Fatal(err)
			}
			status, ref, _, err := manager.ResolveWorkspaceConversation(ctx, target)
			if err != nil || status != boundthread.StatusInvalidated() || ref != nil || manager.CheckWorkspaceBinding(ctx, target, *root, revision) == nil {
				t.Fatalf("still authorized: %v, %v, %v", status, ref, err)
			}
			if _, err := manager.opts.WorkspaceTurns().(startops.WorkspaceTurns).Prepare(ctx, input.Workspace, row.ID); !errors.Is(err, db.ErrExtensionBindingConflict) {
				t.Fatalf("revoked dispatch: %v", err)
			}
			if _, _, err := manager.SendWorkspaceFirstTurn(ctx, target, otherWorkspaceOp, "Again"); !errors.Is(err, db.ErrExtensionBindingConflict) {
				t.Fatalf("revived with stale intent: %v", err)
			}
			if conversation, err := store.LogicalConversation(ctx, root.MachineID, root.SessionID); err != nil || conversation == nil || conversation.Deleted {
				t.Fatalf("lost conversation: %v, %v", conversation, err)
			}
		})
	}
}

func TestWorkspaceFirstTurnAfterReenable(t *testing.T) {
	manager, ctx, target, store := workspaceTurnFixture(t)
	if _, _, err := manager.SendWorkspaceFirstTurn(ctx, target, firstWorkspaceOp, "First"); err != nil {
		t.Fatal(err)
	}
	_, first, revision, err := manager.ResolveWorkspaceConversation(ctx, target)
	if err != nil || first == nil {
		t.Fatalf("first: %v, %v", first, err)
	}
	record := target.installed.Record
	setEnabled := func(enabled bool) {
		t.Helper()
		record.Enabled, record.UpdatedAt = enabled, record.UpdatedAt.Add(time.Second)
		if err := store.PutExtension(ctx, record); err != nil {
			t.Fatal(err)
		}
		manager.extensions.reg.GetExact(record.ID).Record.UpdatedAt = record.UpdatedAt
		target.installed = manager.extensions.reg.SnapshotExact(record.ID)
	}
	setEnabled(false)
	if _, _, err := manager.SendWorkspaceFirstTurn(ctx, target, otherWorkspaceOp, "Again"); !errors.Is(err, db.ErrExtensionBindingConflict) {
		t.Fatalf("disabled: %v", err)
	}
	setEnabled(true)
	if _, _, err := manager.SendWorkspaceFirstTurn(ctx, target, otherWorkspaceOp, "Again"); err != nil {
		t.Fatal(err)
	}
	status, next, current, err := manager.ResolveWorkspaceConversation(ctx, target)
	if err != nil || status != boundthread.StatusActive() || next == nil || *next == *first || current <= revision {
		t.Fatalf("after re-enable: %v, %v, %d, %v", status, next, current, err)
	}
	if err := store.PutSetting(ctx, "assistant.archived", map[string]time.Time{next.SessionID: time.Now()}); err != nil {
		t.Fatal(err)
	}
	const thirdOp = "07156a76-321a-46a6-87ac-d85d25f67022"
	if _, _, err := manager.SendWorkspaceFirstTurn(ctx, target, thirdOp, "Replace"); !errors.Is(err, db.ErrExtensionBindingConflict) {
		t.Fatalf("silently replaced archive: %v", err)
	}
	if _, _, err := manager.ReplaceWorkspaceConversation(ctx, target, current, thirdOp, "Replace"); err != nil {
		t.Fatalf("explicit replacement: %v", err)
	}
}
