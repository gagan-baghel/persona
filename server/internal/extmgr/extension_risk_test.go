package extmgr

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistant/autonomy"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestGuidedTier1ExtensionRisk(t *testing.T) {
	for _, f := range []extension.Field{{Name: "other"}, {Name: "limit", Secret: &extension.SecretSpec{}}, {Name: "limit", ClearsSecret: true}, {Name: "limit", Confirm: "confirm"}, {Name: "limit", Section: "connection"}, {Name: "limit", Format: "uri"}, {Name: "limit", Format: "email"}, {Name: "limit", Format: "hostname"}, {Name: "limit", Format: "model"}, {Name: "limit", Format: "launcher"}} {
		f.Type = "integer"
		p := &extension.Extension{Schema: &extension.Schema{Fields: []extension.Field{f}}}
		if AssessExtensionPatch(p, savedSettings([]byte(`{"limit":2}`))).Tier() == autonomy.Tier1InternalReversible {
			t.Fatal(f)
		}
	}
}

func TestGuidedTier1ExtensionRollback(t *testing.T) {
	h := extensionSettingsHub(t)
	ctx := context.Background()
	change, err := h.setExtensionSettings("example-chat", "Example", []byte(`{"hours":12}`))
	if err != nil || change.runtime == nil {
		t.Fatalf("missing runtime change: %v", err)
	}
	id, base, b, a := change.runtime.Snapshot()
	rev, err := change.runtime.Commit(ctx)
	if err != nil || rev == base {
		t.Fatal(err)
	}
	if err := h.RestoreExtensionConfig(ctx, id, base, b, a); err == nil {
		t.Fatal("stale revision")
	}
	if err := h.RestoreExtensionConfig(ctx, id, rev, b, a); err != nil {
		t.Fatal(err)
	}
	if !sameValue(savedSettings(h.extensions.reg.Snapshot(id).Record.Config)["hours"], json.RawMessage("8")) {
		t.Fatal("restore failed")
	}
}

func TestGuidedTier1PreparedExtension(t *testing.T) {
	ctx := context.Background()
	h := extensionSettingsHub(t)
	engine, st := autonomy.NewEngine(), newBotStore()
	d := autonomy.EvaluateCallerTrust(autonomy.NewCallerContext("guided", "server", "s1").WithRoles(true, false, false, false))
	h.opts.AskPrepared = func(ctx context.Context, ix proto.Interaction, op approval.Operation) (approval.Outcome, error) {
		gate := autonomy.EvaluatePreparedCard(d, ix, func() bool { return false }, nil, op)
		if !gate.Allowed() {
			t.Fatalf("unexpected card: %s", gate.Reason())
		}
		return autonomy.ExecutePreparedCard(ctx, engine, st, d, gate, ix, op, autonomy.CaptureHooks{})
	}
	_, err := h.toolPersonaSettings(ctx, "server", "s1", json.RawMessage(`{"action":"set","key":"extension.example-chat","value":{"hours":10}}`))
	if err != nil {
		t.Fatal(err)
	}
	list, err := engine.List(ctx, st, autonomy.NewListFilter(2))
	if err != nil || len(list.Entries) != 1 || list.Entries[0].Tier != "guided" || !list.Entries[0].Reversible {
		t.Fatalf("audit: %v %v", list, err)
	}
	hours := func() string {
		return string(savedSettings(h.extensions.reg.Snapshot("example-chat").Record.Config)["hours"])
	}
	if hours() != "10" {
		t.Fatal("not committed")
	}
	if _, err := engine.Rollback(ctx, st, list.Entries[0].ID, autonomy.RollbackHooks{}.WithExtensionConfig(h)); err != nil || hours() != "8" {
		t.Fatalf("restore: %v", err)
	}
}

func TestGuidedTier1ExtensionOwnerOnly(t *testing.T) {
	h := extensionSettingsHub(t)
	for _, raw := range []string{`{"hours":3,"hours":4}`, `{"agent":true}`, `{"agent_machine":"other"}`, `{"hours":5,"agent":false}`, `{"unknown":2}`} {
		c, err := h.setExtensionSettings("example-chat", "Example", []byte(raw))
		if err == nil && c.runtime != nil {
			t.Fatal(raw)
		}
	}
}

func TestGuidedTier1MeetingAndSecretBindingRequireApproval(t *testing.T) {
	schema, err := extension.ParseSchema([]byte(`{"type":"object","properties":{"hours":{"type":"integer"}},"x-speech-provider":{"credential":"token","meeting_transcription":"listen"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if !schema.HasMeetingSwitch() || AssessExtensionPatch(&extension.Extension{Schema: schema}, savedSettings([]byte(`{"hours":10}`))).Tier() != autonomy.Tier3HardRedLine {
		t.Fatal("meeting consent was not protected")
	}
	h := extensionSettingsHub(t)
	h.extensions.reg.BoundSecrets = func(_ *extension.Extension, old, next json.RawMessage) []string {
		if string(savedSettings(old)["hours"]) == "8" && string(savedSettings(next)["hours"]) == "10" {
			return []string{"bound"}
		}
		return nil
	}
	called := false
	h.opts.AskPrepared = func(ctx context.Context, ix proto.Interaction, op approval.Operation) (approval.Outcome, error) {
		called = true
		d := autonomy.EvaluateCallerTrust(autonomy.NewCallerContext("guided", "server", "s1").WithRoles(true, false, false, false))
		if op.ExtensionConfig != nil || autonomy.EvaluatePreparedCard(d, ix, func() bool { return false }, nil, op).Allowed() {
			t.Fatal("bound secret change admitted for runtime commit")
		}
		return approval.Outcome{Text: op.Denied}, nil
	}
	_, err = h.toolPersonaSettings(t.Context(), "server", "s1", []byte(`{"action":"set","key":"extension.example-chat","value":{"hours":10}}`))
	if err != nil || !called || string(savedSettings(h.extensions.reg.Snapshot("example-chat").Record.Config)["hours"]) != "8" {
		t.Fatalf("expected unchanged config and approval, asked=%v err=%v", called, err)
	}
}

func TestScopedGrantExtensionSwitch(t *testing.T) {
	h, _ := extensionEnabledTestHub(t)
	installDeclarativeExt(t, h.extensions.reg, `{"manifest_version":1,"id":"example-switch","name":"Example","version":"1.0.0","contributes":{"providers":[{"id":"example-provider","name":"Sample","base_url":"https://example.com"}]}}`)
	e, st := autonomy.NewEngine(), newBotStore()
	ctx := t.Context()
	resolve := func(context.Context) (autonomy.TrustDecision, string, bool) {
		return autonomy.EvaluateCallerTrust(autonomy.NewCallerContext("guided", "server", "session").WithRoles(true, false, false, false)), "todo", true
	}
	cards := 0
	h.opts.AskPrepared = func(ctx context.Context, ix proto.Interaction, op approval.Operation) (approval.Outcome, error) {
		if op.ScopedSwitch == nil {
			t.Fatal("missing switch identity")
		}
		if out, ok, err := e.PrepareSwitch(ctx, st, ix, &op, resolve); ok {
			return out, err
		}
		cards++
		yes := true
		text, err := op.Apply(ctx, proto.Resolution{Allow: &yes})
		return approval.Outcome{Text: text}, err
	}
	enabled := func() bool { return h.extensions.reg.Snapshot("example-switch").Record.Enabled }
	start := enabled()
	for i := range 2 {
		raw, _ := json.Marshal(map[string]any{"key": "extension.example-switch.enabled", "action": "set", "value": !enabled(), "grant_scope": i == 0})
		if _, err := h.toolPersonaSettings(ctx, "server", "session", raw); err != nil {
			t.Fatal(err)
		}
	}
	if cards != 1 || enabled() != start {
		t.Fatalf("cards=%d enabled=%v", cards, enabled())
	}
	list, err := e.List(ctx, st, autonomy.NewListFilter(2))
	if err != nil || len(list.Entries) != 2 {
		t.Fatal(list, err)
	}
	if _, err := e.Rollback(ctx, st, list.Entries[0].ID, autonomy.RollbackHooks{}.WithExtensionConfig(h)); err != nil || enabled() == start {
		t.Fatalf("rollback: %v", err)
	}
}
