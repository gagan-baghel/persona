package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/proto"
)

const workspaceApply = "sample_workspace_apply"
const workspaceProposal = `{"object_ref":"obj_7f2a","base_revision":18,"operations":[{"op":"update_entry","entry_id":"entry_03","text":"Pack water"}],"approval_summary":"Update the packing list."}`

func (*workspaceTestConnector) Actions() []proto.Tool { return []proto.Tool{{Name: workspaceApply}} }

func (provider *workspaceTestConnector) Describe(ctx context.Context, name string, raw json.RawMessage) (connector.Action, string, error) {
	if !connector.ConfirmsEach(ctx) || json.Unmarshal(raw, &provider.described) != nil || provider.described.RequestID == "" || provider.described.Scope != "checklist" {
		return connector.Action{}, "", errors.New("missing workspace envelope")
	}
	return connector.Action{Name: name}, "Change one item.", nil
}

func (provider *workspaceTestConnector) Do(ctx context.Context, name string, raw json.RawMessage) (string, error) {
	provider.applied.Add(1)
	var request wire.WorkspaceApplyRequest
	caller, ok := connector.CallContextOf(ctx)
	if name != workspaceApply || !ok || !connector.OwnerCallerOf(ctx) || caller.OriginDeviceID != "first-device" || caller.Track != "main" || caller.Categories == nil ||
		json.Unmarshal(raw, &request) != nil || !reflect.DeepEqual(request, provider.described) || string(request.RequestID) != connector.WorkspaceWriteID(ctx, provider) {
		return "", errors.New("approval did not preserve original change and caller")
	}
	if provider.writeErr != nil {
		return "", provider.writeErr
	}
	if provider.wrongID {
		request.RequestID = "req_other"
	}
	result, _ := json.Marshal(wire.WorkspaceApplyResult{Scope: request.Scope, ObjectRef: request.ObjectRef, RequestID: request.RequestID, Revision: 19, Changed: []wire.WorkspaceEntryID{"entry_03"}, Summary: "Updated one item."})
	return string(result), nil
}

func writableWorkspace(t *testing.T) workspaceToolFixture {
	t.Helper()
	fixture := boundWorkspace(t)
	declaration := &fixture.target.installed.Manifest.ConversationScopes[0]
	declaration.Operations = append(declaration.Operations, wire.WorkspaceOperationProposeUpdate)
	fixture.manager.connectors = connector.NewRegistry([]connector.Rule{{Connector: "sample", Action: workspaceApply, Decision: connector.Allow}})
	if err := fixture.manager.connectors.Add(fixture.provider); err != nil {
		t.Fatal(err)
	}
	return fixture
}

func workspaceAnswer(allowed bool) proto.Resolution { return proto.Resolution{Allow: &allowed} }

func (fixture workspaceToolFixture) pendingChange(t *testing.T) approval.Durable {
	t.Helper()
	var durable approval.Durable
	fixture.manager.opts.AskPrepared = func(_ context.Context, card proto.Interaction, op approval.Operation) (approval.Outcome, error) {
		if op.Durable == nil || !strings.Contains(card.Summary, "obj_7f2a") || !strings.Contains(card.Summary, "Update the packing list.") || len(card.AutoAllowOptions) != 0 || !strings.Contains(string(card.ToolInput), "Pack water") {
			t.Fatalf("incomplete card: %+v", card)
		}
		raw, err := json.Marshal(op.Durable)
		if err != nil || json.Unmarshal(raw, &durable) != nil {
			t.Fatalf("durable approval: %v", err)
		}
		return approval.Outcome{Clarifying: true, Text: "Pending"}, nil
	}
	if result := fixture.call(fixture.ctx, workspaceApply, workspaceProposal); result.IsError || durable.InteractionID() == "" || fixture.provider.applied.Load() != 0 {
		t.Fatalf("before approval: %+v", result)
	}
	return durable
}

func TestWorkspaceWriteRequiresExactProposal(t *testing.T) {
	fixture := boundWorkspace(t)
	if !fixture.call(fixture.ctx, workspaceApply, workspaceProposal).IsError {
		t.Fatal("write in read-only scope")
	}
	fixture = writableWorkspace(t)
	_, tools := fixture.manager.AgentTools(connector.WithWorkspaceDiscovery(fixture.ctx, fixture.root.MachineID, fixture.root.SessionID), true)
	if !slices.ContainsFunc(tools, func(tool proto.Tool) bool {
		return tool.Name == workspaceApply && !strings.Contains(string(tool.InputSchema), "request_id")
	}) {
		t.Fatal("missing scoped action")
	}
	fixture.manager.opts.AskPrepared = func(context.Context, proto.Interaction, approval.Operation) (approval.Outcome, error) {
		t.Fatal("invalid proposal reached approval")
		return approval.Outcome{}, nil
	}
	for _, args := range []string{
		strings.Replace(workspaceProposal, "obj_7f2a", "obj_aaaa", 1), strings.Replace(workspaceProposal, "18", "17", 1),
		strings.Replace(workspaceProposal, "update_entry", "delete_entry", 1), strings.Replace(workspaceProposal, "{", `{"scope":"checklist",`, 1),
		strings.Replace(workspaceProposal, "{", `{"request_id":"reused",`, 1), strings.Replace(workspaceProposal, "{", `{"account":"original",`, 1),
	} {
		if !fixture.call(fixture.ctx, workspaceApply, args).IsError {
			t.Fatalf("accepted %s", args)
		}
	}
	if _, res := fixture.manager.connectors.PrepareCall(fixture.ctx, workspaceApply, json.RawMessage(workspaceProposal)); res == nil || !res.IsError {
		t.Fatal("raw connector bypass")
	}
	if fixture.provider.applied.Load() != 0 || fixture.provider.described.RequestID != "" {
		t.Fatal("invalid proposal reached connector action")
	}
}

func TestWorkspaceWriteLiveApproval(t *testing.T) {
	for _, mode := range []string{"approve", "decline", "remembered", "switch", "conflict", "wrong-receipt"} {
		t.Run(mode, func(t *testing.T) {
			fixture := writableWorkspace(t)
			cards := 0
			fixture.manager.opts.AskPrepared = func(_ context.Context, _ proto.Interaction, op approval.Operation) (approval.Outcome, error) {
				cards++
				answer := workspaceAnswer(true)
				switch mode {
				case "decline":
					return approval.Outcome{Text: op.Denied}, nil
				case "remembered":
					answer.Remembered = true
				case "switch":
					fixture.provider.setStatus(connector.Status{State: connector.StateOK, Account: "different"})
				case "conflict":
					fixture.provider.writeErr = errors.New("version conflict: expected 18, found 20")
				case "wrong-receipt":
					fixture.provider.wrongID = true
				}
				text, err := op.Apply(foreignResolutionCtx(), answer)
				return approval.Outcome{Text: text}, err
			}
			result := fixture.call(fixture.ctx, workspaceApply, workspaceProposal)
			if cards != 1 || result.IsError != (mode != "approve") || (fixture.provider.applied.Load() == 1) != (mode == "approve" || mode == "conflict" || mode == "wrong-receipt") {
				t.Fatalf("cards=%d writes=%d: %+v", cards, fixture.provider.applied.Load(), result)
			}
			if mode == "conflict" && result.Content[0].Text != fixture.provider.writeErr.Error() {
				t.Fatalf("lost conflict: %+v", result)
			}
			if mode == "wrong-receipt" {
				if replay := fixture.call(fixture.ctx, workspaceApply, workspaceProposal); !replay.IsError || cards != 1 || fixture.provider.applied.Load() != 1 {
					t.Fatalf("retried an ambiguous write: %+v", replay)
				}
			}
			if mode == "approve" {
				fixture.provider.projection = strings.Replace(exampleProjection, "18", "19", 1)
				replay := fixture.call(fixture.ctx, workspaceApply, workspaceProposal)
				if !reflect.DeepEqual(result, replay) || cards != 1 || fixture.provider.applied.Load() != 1 {
					t.Fatalf("replay: %+v", replay)
				}
			}
		})
	}
}

func TestWorkspaceWriteDurableRevalidation(t *testing.T) {
	for _, mode := range []string{"decline", "account", "during-check", "rebind", "unbind", "disable", "archive", "installation", "upgrade", "permission", "caller", "payload", "expired", "revision"} {
		t.Run(mode, func(t *testing.T) {
			fixture := writableWorkspace(t)
			durable := fixture.pendingChange(t)
			ctx, target, manager := fixture.ctx, fixture.target, fixture.manager
			answer := workspaceAnswer(true)
			var err error
			switch mode {
			case "decline":
				answer = workspaceAnswer(false)
			case "account":
				fixture.provider.setStatus(connector.Status{State: connector.StateOK, Account: "different"})
			case "during-check":
				fixture.provider.onRead = func() {
					fixture.provider.setStatus(connector.Status{State: connector.StateOK, Account: "different"})
				}
			case "rebind":
				if err = manager.UnbindWorkspaceConversation(ctx, target, fixture.revision); err == nil {
					key, keyErr := manager.workspaceKey(ctx, target)
					if keyErr != nil {
						t.Fatal(keyErr)
					}
					_, err = fixture.store.CreateExtensionConversationBinding(ctx, key, fixture.root)
				}
			case "unbind":
				err = manager.UnbindWorkspaceConversation(ctx, target, fixture.revision)
			case "disable":
				record := target.installed.Record
				record.Enabled = false
				err = fixture.store.PutExtension(ctx, record)
			case "archive":
				err = fixture.store.PutSetting(ctx, "assistant.archived", map[string]time.Time{fixture.root.SessionID: time.Now()})
			case "installation":
				fixture.provider.identity.InstallationScope = "other"
			case "upgrade":
				record := target.installed.Record
				record.Version = "2.0.0"
				fixture.provider.identity.Version = record.Version
				manager.extensions.reg.GetExact(record.ID).Record.Version = record.Version
				err = fixture.store.PutExtension(ctx, record)
			case "permission":
				target.installed.Manifest.ConversationScopes[0].Operations = []wire.WorkspaceOperation{wire.WorkspaceOperationRead}
			case "caller", "payload":
				before, after := "first-device", "second-device"
				if mode == "payload" {
					before, after = "Pack water", "Discard everything"
				}
				raw, _ := json.Marshal(durable)
				err = json.Unmarshal([]byte(strings.ReplaceAll(string(raw), before, after)), &durable)
			case "expired":
				durable = durable.WithExpiresAt(time.Now().Add(-time.Minute))
			case "revision":
				fixture.provider.projection = strings.Replace(exampleProjection, "18", "20", 1)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err = manager.ExecuteDurableApproval(foreignResolutionCtx(), durable, answer); !errors.Is(err, approval.ErrNotApplied) || fixture.provider.applied.Load() != 0 {
				t.Fatalf("writes=%d err=%v", fixture.provider.applied.Load(), err)
			}
		})
	}
}

func TestWorkspaceWriteRestoreExactRevision(t *testing.T) {
	for _, revision := range []string{"0", "18", "9007199254740993", "9223372036854775807"} {
		input := `{"base_revision":` + revision + `}`
		canonical, err := proto.CanonicalJSON([]byte(input))
		if err != nil {
			t.Fatal(err)
		}
		restored, err := restoreWorkspaceChange(canonical)
		if err != nil || string(restored) != input {
			t.Fatalf("%s restored as %s: %v", input, restored, err)
		}
	}
	for _, invalid := range []string{"0.1", "9223372036854775808", `"18"`, "null"} {
		if _, err := restoreWorkspaceChange([]byte(`{"base_revision":` + invalid + `}`)); err == nil {
			t.Fatalf("accepted %s", invalid)
		}
	}
}

func TestWorkspaceWriteConcurrentDurableReplay(t *testing.T) {
	fixture := writableWorkspace(t)
	durable := fixture.pendingChange(t)
	invoke := func() (string, error) {
		return fixture.manager.ExecuteDurableApproval(foreignResolutionCtx(), durable, workspaceAnswer(true))
	}
	results := make(chan string, 2)
	for range 2 {
		go func() { text, _ := invoke(); results <- text }()
	}
	first, second := <-results, <-results
	replay, err := invoke()
	if err != nil || replay == "" || !strings.Contains(replay, "Updated one item.") || first != replay && second != replay || first != "" && first != replay || second != "" && second != replay || fixture.provider.applied.Load() != 1 {
		t.Fatalf("writes=%d results=%q, %q, %q, err=%v", fixture.provider.applied.Load(), first, second, replay, err)
	}
}
