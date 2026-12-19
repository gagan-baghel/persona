package integration_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/knowledge"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/modapi"
)

type ackKBHub struct{}

func (ackKBHub) Hello(context.Context) (assistantwire.Hello, error) {
	return assistantwire.Hello{Locale: "en", KB: &assistantwire.KBSettings{}}, nil
}
func (ackKBHub) DeviceCall(context.Context, assistantwire.DeviceCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
func (ackKBHub) CredentialRevoked(context.Context, string) (bool, error) { return false, nil }
func (ackKBHub) AppCall(context.Context, assistantwire.AppCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
func (ackKBHub) NotifyRequest(context.Context, assistantwire.NotifyRequest) (assistantwire.NotifyResult, error) {
	return assistantwire.NotifyResult{}, nil
}
func (ackKBHub) Broadcast(context.Context, assistantwire.Broadcast) {}
func (ackKBHub) Snapshot(context.Context, assistantwire.Snapshot) (assistantwire.SnapshotResult, error) {
	return assistantwire.SnapshotResult{}, nil
}
func (ackKBHub) InboxChanged(context.Context, assistantwire.InboxChanged) {}
func (ackKBHub) Tell(string, any) error                                   { return nil }

type ackKBModel struct{}

func (ackKBModel) JSONMax(_ context.Context, _, _ string, _ int, out any) error {
	return json.Unmarshal([]byte(`{"summary":"First summary","one_line":"First line"}`), out)
}

func TestKBAckTimelineThroughMCPTool(t *testing.T) {
	_, store := openTerminalTestDB(t)
	ctx := t.Context()
	dir := t.TempDir()
	st, err := kb.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	engine := &kb.Engine{Store: st, Model: ackKBModel{}, Owner: "me", Logf: func(string, ...any) {}}
	if _, err := engine.Apply(kb.KindProject, "ack", kb.Update{Log: "First evidence"}); err != nil {
		t.Fatal(err)
	}
	if n := engine.RefreshProjects(ctx, 1); n != 1 {
		t.Fatalf("refresh = %d", n)
	}
	detail, err := engine.Get(kb.KindProject, "ack", 0)
	if err != nil {
		t.Fatal(err)
	}
	before := detail.Summary
	if _, err := engine.Apply(kb.KindProject, "ack", kb.Update{Summary: before}); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Apply(kb.KindProject, "ack", kb.Update{Log: "Second evidence"}); err != nil {
		t.Fatal(err)
	}
	detail, err = engine.Get(kb.KindProject, "ack", 0)
	if err != nil {
		t.Fatal(err)
	}
	through, hash := detail.Freshness.TimelineEnd, detail.Freshness.TimelineHash

	svc := assistant.New(assistant.Options{
		Hub:     ackKBHub{},
		Store:   func() assistant.Store { return store },
		Modules: []modapi.Module{},
		KB:      &knowledge.Options{Dir: dir},
		Logf:    func(string, ...any) {},
	})
	if _, err := runToolJSON(t, svc, "conv1", "kb_update", map[string]any{
		"kind": "projects", "id": "ack", "ack_timeline_through": through, "ack_timeline_hash": hash,
	}); err != nil {
		t.Fatalf("standalone ack rejected through MCP tool: %v", err)
	}
	for field, value := range map[string]any{
		"summary": "", "lock_lists": true, "lock": false, "unmerge": false,
		"remove_chats": []string{}, "source_urls": []string{}, "parent": "", "milestone": map[string]any{}, "op_id": "keyed-ack",
	} {
		if _, err := runToolJSON(t, svc, "conv1", "kb_update", map[string]any{
			"kind": "projects", "id": "ack", "ack_timeline_through": through, "ack_timeline_hash": hash, field: value,
		}); err == nil || !strings.Contains(err.Error(), "cannot be combined with other fields") {
			t.Fatalf("combined ack with %s was not refused through MCP tool: %v", field, err)
		}
	}
	detail, err = engine.Get(kb.KindProject, "ack", 0)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Summary != before {
		t.Fatalf("summary body changed: %q != %q", detail.Summary, before)
	}
	view := detail.Freshness.Fields["summary"]
	if view.NeedsReview || view.UncoveredEvidenceCount != nil && *view.UncoveredEvidenceCount != 0 {
		t.Fatalf("ack did not drain review through MCP tool: %+v", view)
	}
}
