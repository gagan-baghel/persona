package models

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

type sourceTestHost struct{ pinTestHost }

func (h sourceTestHost) LogicalAdapterPick(context.Context, string, proto.Session, string) error {
	return nil
}

func (h sourceTestHost) Session(_ context.Context, machine, sid string) (proto.Session, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, s := range h.sessions[machine] {
		if s.SessionID == sid {
			return s, true
		}
	}
	return proto.Session{}, false
}

// Every write site records its ModelPickSource, conversation-picks and switch-all preview expose it, and legacy stored
// picks without a source load and serialize cleanly with no error.
func TestModelPickSourcesAndLegacyCompatibility(t *testing.T) {
	r := newPinRig(t)
	r.c.host = sourceTestHost{pinTestHost{r.h}}
	ctx := t.Context()
	r.h.mu.Lock()
	r.h.sessions["server"] = []proto.Session{
		{SessionID: "s-app", MachineID: "server", Launcher: "claude", Agent: "claude", Assistant: true},
		{SessionID: "s-start", MachineID: "server", Launcher: "claude", Agent: "claude", Assistant: true},
		{SessionID: "s-tier", MachineID: "server", Launcher: "claude", Agent: "claude", Assistant: true},
		{SessionID: "s-switch", MachineID: "server", Launcher: "claude", Agent: "claude", Assistant: true},
		{SessionID: "s-chat", MachineID: "server", Launcher: "claude", Agent: "claude", Assistant: true},
		{SessionID: "s-lastgood", MachineID: "server", Launcher: "claude", Agent: "claude", Assistant: true},
		{SessionID: "s-send", MachineID: "server", Launcher: "claude", Agent: "claude", Assistant: true},
		{SessionID: "s-legacy", MachineID: "server", Launcher: "claude", Agent: "claude", Assistant: true},
	}
	r.h.mu.Unlock()

	// Seed a legacy pick saved before source existed (raw JSON with no "source" key).
	if err := r.db.PutSetting(ctx, ModelPicksKey, json.RawMessage(`{"s-legacy":{"machine_id":"server","launcher":"claude","model":"claude-legacy","at":"2026-12-01T00:00:00Z"}}`)); err != nil {
		t.Fatal(err)
	}
	// Reset in-memory cache so the raw legacy entry loads from Postgres.
	r.c.modelPicks.mu.Lock()
	r.c.modelPicks.loaded = false
	r.c.modelPicks.mu.Unlock()

	// 1. app (in-conversation picker)
	if p, err := r.c.PickModel(ctx, "s-app", "server", proto.ModelPick{Launcher: "claude", Model: "claude-app"}, "en"); err != nil || p.Source != assistantwire.ModelPickSourceApp {
		t.Fatalf("PickModel = %+v, %v", p, err)
	}
	// 2. app (explicit model on follow-up send)
	r.c.KeepSendPick(ctx, "server", "s-send", "claude", true, true, map[string]any{"launcher": "claude", "model": "claude-send"})
	if p, ok := r.c.ModelPickOf(ctx, "server", "s-send"); !ok || p.Source != assistantwire.ModelPickSourceApp {
		t.Fatalf("KeepSendPick = %+v (ok=%v)", p, ok)
	}
	// 3. start (started on this model)
	startSess := proto.Session{SessionID: "s-start", MachineID: "server", Launcher: "claude", Agent: "claude", Model: "claude-start"}
	r.c.KeepStartPick(ctx, &startSess, "claude", "claude-start", "", "", "", false)
	if p, ok := r.c.ModelPickOf(ctx, "server", "s-start"); !ok || p.Source != assistantwire.ModelPickSourceStart {
		t.Fatalf("KeepStartPick = %+v (ok=%v)", p, ok)
	}
	// 4. tier (started on a tier)
	tierPick := ModelPick{MachineID: "server", Launcher: "claude", Model: "claude-tier", At: time.Now().UTC(), Source: assistantwire.ModelPickSourceTier}
	if err := r.c.SetModelPick(ctx, "s-tier", &tierPick); err != nil {
		t.Fatal(err)
	}
	// 5. switch (conversation switch)
	if p, err := r.c.PickModelWithSource(ctx, "s-switch", "server", proto.ModelPick{Launcher: "claude", Model: "claude-switch"}, "en", assistantwire.ModelPickSourceSwitch); err != nil || p.Source != assistantwire.ModelPickSourceSwitch {
		t.Fatalf("PickModelWithSource(switch) = %+v, %v", p, err)
	}
	// 6. chat (chat command)
	if p, err := r.c.PickModelWithSource(ctx, "s-chat", "server", proto.ModelPick{Launcher: "claude", Model: "claude-chat"}, "en", assistantwire.ModelPickSourceChat); err != nil || p.Source != assistantwire.ModelPickSourceChat {
		t.Fatalf("PickModelWithSource(chat) = %+v, %v", p, err)
	}
	// 7. last_good (restore last working setting)
	if p, err := r.c.PickModelWithSource(ctx, "s-lastgood", "server", proto.ModelPick{Launcher: "claude", Model: "claude-good"}, "en", assistantwire.ModelPickSourceLastGood); err != nil || p.Source != assistantwire.ModelPickSourceLastGood {
		t.Fatalf("PickModelWithSource(last_good) = %+v, %v", p, err)
	}

	// Verify GET /api/v1/model-config/conversation-picks returns every source and omits source on legacy picks.
	w := r.request(http.MethodGet, assistantwire.ModelConversationPicksPath, r.h.manager, "full", "en", nil)
	requireOverrideStatus(t, w, http.StatusOK, "")
	var listed assistantwire.ModelConversationPicks
	if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	want := map[string]assistantwire.ModelPickSource{
		"s-app":      assistantwire.ModelPickSourceApp,
		"s-send":     assistantwire.ModelPickSourceApp,
		"s-start":    assistantwire.ModelPickSourceStart,
		"s-tier":     assistantwire.ModelPickSourceTier,
		"s-switch":   assistantwire.ModelPickSourceSwitch,
		"s-chat":     assistantwire.ModelPickSourceChat,
		"s-lastgood": assistantwire.ModelPickSourceLastGood,
		"s-legacy":   "",
	}
	got := map[string]assistantwire.ModelPickSource{}
	for _, conv := range listed.Conversations {
		got[string(conv.SessionID)] = conv.Source
	}
	for sid, wsrc := range want {
		if got[sid] != wsrc {
			t.Fatalf("conversation-picks %s source = %q, want %q", sid, got[sid], wsrc)
		}
	}
	// Raw JSON for legacy entry omits "source".
	if strings.Contains(w.Body.String(), `"session_id":"s-legacy"`) && strings.Contains(w.Body.String(), `"source":""`) {
		t.Fatalf("empty source was serialized instead of omitted: %s", w.Body.String())
	}

	// Verify switch-all dry_run with follow_defaults returns the same sources.
	preview := r.switchResult(r.switchAll(assistantwire.ModelSwitchAllRequest{
		Provider:         "launcher.claude",
		Model:            "claude-new",
		FollowDefaults:   true,
		DryRun:           true,
		ExpectedRevision: r.catalog().OverridesRevision,
	}))
	previewSources := map[string]assistantwire.ModelPickSource{}
	for _, conv := range preview.Conversations {
		previewSources[string(conv.SessionID)] = conv.Source
	}
	for sid, wsrc := range want {
		if previewSources[sid] != wsrc {
			t.Fatalf("switch-all preview %s source = %q, want %q", sid, previewSources[sid], wsrc)
		}
	}
}
