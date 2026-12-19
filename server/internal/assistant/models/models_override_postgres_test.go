package models

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/aiwire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/proto"
)

type overrideTestHost struct {
	*inheritanceTestHost
	triagePlugins []string
	triageErr     error
	leads         map[string]bool // direction leads (direction_pins.go)
	acrossAgents  bool            // assistant.follow_defaults_across_agents
}

func (h *overrideTestHost) IsDirectionLead(_ context.Context, sid string) bool { return h.leads[sid] }
func (h *overrideTestHost) FollowAcrossAgents(context.Context) bool            { return h.acrossAgents }

// LogicalExecutionMachine answers as the root does for a conversation with no logical record (the rig keeps none): the
// machine it names. Switch all's follow plan asks it for every conversation pick (#30846).
func (h *overrideTestHost) LogicalExecutionMachine(_ context.Context, machine, _ string) string {
	return machine
}

func (h *overrideTestHost) DirectionLeads(context.Context) []string {
	return slices.Sorted(maps.Keys(h.leads))
}

func (h *overrideTestHost) AppCall(ctx context.Context, app, method string, params, out any) error {
	if app == assistantwire.AppPlugins && method == assistantwire.PluginsNeedTriage {
		if h.triageErr != nil {
			return h.triageErr
		}
		raw, err := json.Marshal(map[string][]string{"names": h.triagePlugins})
		if err != nil {
			return err
		}
		return json.Unmarshal(raw, out)
	}
	return h.inheritanceTestHost.AppCall(ctx, app, method, params, out)
}

type overrideRig struct {
	t   *testing.T
	url string
	db  *db.DB
	c   *Component
	h   *overrideTestHost
}

func newOverrideRig(t *testing.T) *overrideRig {
	t.Helper()
	url := newMigratedDatabase(t, db.ManagerSet)
	d, err := db.Open(t.Context(), url, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	f := newFakeHub().withMachine()
	f.ownModels = true
	f.hello.ModelOverrideWrites = true
	f.hello.ModelSwitchAll = true
	f.hello.Models.AI = aiwire.Config{API: "messages", BaseURL: "https://models.example.invalid", APIKey: "fixture-api-key", Model: "claude-configured"}
	f.hello.Assistant.Machines = []string{"server", "inbox"}
	f.hello.Models.InboxAgentMachine = "inbox"
	f.sessions["inbox"] = nil
	f.modelExts = []assistantwire.ModelExtension{{ID: "example", StorageID: "stored-example", Name: "Example"}}
	f.devices = []assistantwire.Device{
		{ID: "server", Online: true, ClaudeVersion: "2.1.0"},
		{ID: "inbox", Online: true, ClaudeVersion: "2.1.0"},
	}
	c := newServiceOn(t, f, d)
	h := &overrideTestHost{inheritanceTestHost: &inheritanceTestHost{serviceHost: f, manager: "fixture-manager",
		voice: []assistantwire.VoicePlugin{{ID: "fixture-voice", Name: "Voice", Default: "speech-default",
			Models: []assistantwire.ModelChoice{{ID: "speech-default"}, {ID: "speech-custom"}}}},
	}}
	c.host = h
	rig := &overrideRig{t: t, url: url, db: d, c: c, h: h}
	rig.launchers("inbox", proto.Launcher{Name: "claude", Source: "builtin", Agent: "claude"})
	rig.launchers("server", proto.Launcher{Name: "claude", Source: "builtin", Agent: "claude"})
	return rig
}

func (r *overrideRig) launchers(machine string, list ...proto.Launcher) {
	r.h.mu.Lock()
	if r.h.zshrc == nil {
		r.h.zshrc = make(map[string][]proto.Launcher)
	}
	r.h.zshrc[machine] = list
	r.h.mu.Unlock()
}

func (r *overrideRig) catalog() inheritanceCatalog {
	return inheritanceTestCatalog(r.t, r.h.inheritanceTestHost, "en")
}

func (r *overrideRig) put(key string, value any) {
	r.t.Helper()
	if err := r.db.PutSetting(r.t.Context(), key, value); err != nil {
		r.t.Fatal(err)
	}
}

func (r *overrideRig) binding(id string, b assistantwire.ModelBinding) {
	r.put(ModelRecordKey(id), ModelRecord{Revision: 3, Binding: b})
}

func (r *overrideRig) row(id string) overrideRow {
	r.t.Helper()
	var row overrideRow
	revision, found, err := r.db.SettingWithRevision(r.t.Context(), ModelRecordKey(id), &row.raw)
	if err != nil || !found {
		r.t.Fatalf("read %s: found=%v, err=%v", id, found, err)
	}
	if err := json.Unmarshal(row.raw, &row.record); err != nil {
		r.t.Fatal(err)
	}
	row.revision = revision
	return row
}

func (r *overrideRig) request(method, path, manager, role, lang string, body any) *httptest.ResponseRecorder {
	r.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		r.t.Fatal(err)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(raw)).WithContext(r.t.Context())
	req.Header.Set(assistantwire.ManagerHeader, manager)
	req.Header.Set(assistantwire.RoleHeader, role)
	req.Header.Set("Accept-Language", lang)
	response := httptest.NewRecorder()
	r.h.ServeHTTP(response, withRequestLang(req))
	return response
}

func (r *overrideRig) reset(revision string, kind assistantwire.ModelOverrideScopeKind, id string, dry bool) *httptest.ResponseRecorder {
	return r.request(http.MethodPost, assistantwire.ModelOverrideResetPath, r.h.manager, "full", "en", assistantwire.ModelOverrideResetRequest{
		Scope: assistantwire.ModelOverrideScope{Kind: kind, ID: assistantwire.ModelPurposeID(id)}, ExpectedRevision: revision, DryRun: dry,
	})
}

func (r *overrideRig) restore(receipt assistantwire.ModelOverrideUndoReceipt) *httptest.ResponseRecorder {
	return r.request(http.MethodPost, assistantwire.ModelOverrideRestorePath, r.h.manager, "full", "en",
		assistantwire.ModelOverrideRestoreRequest{UndoReceipt: receipt})
}

func (r *overrideRig) resetResult(w *httptest.ResponseRecorder) assistantwire.ModelOverrideResetResult {
	r.t.Helper()
	var out assistantwire.ModelOverrideResetResult
	requireOverrideStatus(r.t, w, http.StatusOK, "")
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		r.t.Fatal(err)
	}
	if out.Planned == nil || out.Applied == nil || out.Skipped == nil || out.Unchanged == nil {
		r.t.Fatalf("missing result arrays: %s", w.Body)
	}
	return out
}

func requireOverrideStatus(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if w.Code != status || code != "" && !strings.Contains(w.Body.String(), `"code":"`+code+`"`) {
		t.Fatalf("response = %d %s, want %d %s", w.Code, w.Body, status, code)
	}
}

func (r *overrideRig) unchanged(id string, before overrideRow) {
	r.t.Helper()
	after := r.row(id)
	if after.revision != before.revision || !bytes.Equal(after.raw, before.raw) {
		r.t.Fatalf("%s changed from %s (%d) to %s (%d)", id, before.raw, before.revision, after.raw, after.revision)
	}
}

func withoutModelRevision(t *testing.T, raw json.RawMessage) map[string]json.RawMessage {
	t.Helper()
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	delete(doc, "revision")
	return doc
}

func TestOverrideResetPostgresRoundTrip(t *testing.T) {
	r := newOverrideRig(t)
	r.binding("assistant", assistantwire.ModelBinding{Provider: "launcher.claude"})
	r.put(ModelRecordKey(PurposeMain), json.RawMessage(`{"revision":8,"pool":"test-pool","binding":{"provider":"launcher.claude","model":"claude-custom","effort":"high","permission_mode":"acceptEdits","config_dir":"legacy","runtime":"agentsdk"}}`))
	const ext = "extension.stored-example"
	r.put(ModelRecordKey(ext), ModelRecord{
		Revision: 9, Binding: assistantwire.ModelBinding{Provider: "legacy.ai", Model: "claude-extension"},
		Candidates: &CandidateSetting{Mode: CandidatesCustom, Custom: []assistantwire.ModelBinding{{Provider: "legacy.ai", Model: "claude-candidate"}}},
	})
	r.put(ModelRecordKey(PurposeSupervise), ModelRecord{
		Revision: 4, Binding: assistantwire.ModelBinding{Provider: "launcher.claude", Model: "claude-supervisor"},
		Role: &supervisionRole{DisplayName: "Supervisor", Description: "Tracks work", Prompt: "Summarize progress",
			Speed: "fast", Fallbacks: []TierCandidate{{Launcher: "claude", Model: "claude-other"}}},
	})
	r.binding("task.morning", assistantwire.ModelBinding{Model: "claude-morning"})
	r.binding("task.retired", assistantwire.ModelBinding{Model: "claude-retired"})
	r.binding(PurposeReviewCode, assistantwire.ModelBinding{Provider: "launcher.claude"})
	r.binding("plugin.fixture-voice", assistantwire.ModelBinding{Model: "speech-custom"})
	ids := []string{PurposeMain, PurposeSupervise, ext, "task.morning"}
	unaffected := []string{"assistant", "task.retired", PurposeReviewCode, "plugin.fixture-voice"}
	before := map[string]overrideRow{}
	for _, id := range append(slices.Clone(ids), unaffected...) {
		before[id] = r.row(id)
	}
	catalog := r.catalog()
	if !catalog.OverrideWrites || catalog.Counts.Total != 4 || catalog.Counts.Plugins != 1 {
		t.Fatalf("catalog metadata = %+v", catalog.ModelInheritanceCatalog)
	}
	r.h.mu.Lock()
	r.h.hello.ModelOverrideWrites = false
	r.h.mu.Unlock()
	if old := r.catalog(); old.OverrideWrites || old.OverridesRevision != catalog.OverridesRevision {
		t.Fatalf("old Hub catalog = %+v", old.ModelInheritanceCatalog)
	}
	r.h.mu.Lock()
	r.h.hello.ModelOverrideWrites = true
	r.h.mu.Unlock()
	preview := r.resetResult(r.reset(catalog.OverridesRevision, assistantwire.ModelOverrideScopeKindAll, "", true))
	if preview.Revision != catalog.OverridesRevision || preview.Counts.Total != 0 || len(preview.Planned) != 4 || len(preview.Applied) != 0 || preview.UndoReceipt != "" {
		t.Fatalf("preview = %+v", preview)
	}
	for _, id := range ids {
		r.unchanged(id, before[id])
	}
	for _, plan := range preview.Planned {
		if plan.ID == PurposeSupervise && plan.ReasonCode != assistantwire.ModelResetReasonSupervisionDefaults {
			t.Fatalf("supervision preview = %+v", plan)
		}
	}
	result := r.resetResult(r.reset(catalog.OverridesRevision, assistantwire.ModelOverrideScopeKindAll, "", false))
	if len(result.Applied) != 4 || result.UndoReceipt == "" || result.Revision == catalog.OverridesRevision || r.catalog().OverridesRevision != result.Revision {
		t.Fatalf("reset = %+v", result)
	}
	main := r.row(PurposeMain)
	if main.record.Binding != (assistantwire.ModelBinding{PermissionMode: "acceptEdits", ConfigDir: "legacy"}) ||
		main.record.Pool != "test-pool" || !bytes.Contains(main.raw, []byte("agentsdk")) {
		t.Fatalf("main retained fields = %s", main.raw)
	}
	if after := r.row(ext); !reflect.DeepEqual(after.record.Candidates, before[ext].record.Candidates) {
		t.Fatalf("extension candidates = %s", after.raw)
	}
	if role := r.row(PurposeSupervise).record.Role; role.Speed != "" || len(role.Fallbacks) != 0 ||
		role.DisplayName != "Supervisor" || role.Description != "Tracks work" || role.Prompt != "Summarize progress" {
		t.Fatalf("supervision role after reset = %+v", role)
	}
	for _, id := range unaffected {
		r.unchanged(id, before[id])
	}
	noOp := r.resetResult(r.reset(result.Revision, assistantwire.ModelOverrideScopeKindPurpose, PurposeMain, false))
	if noOp.Revision != result.Revision || !slices.Equal(noOp.Unchanged, []assistantwire.ModelPurposeID{PurposeMain}) || noOp.UndoReceipt != "" {
		t.Fatalf("no-op = %+v", noOp)
	}
	r.unchanged(PurposeMain, main)
	taskNoOp := r.resetResult(r.reset(result.Revision, assistantwire.ModelOverrideScopeKindPurpose, "task.morning", false))
	if !slices.Equal(taskNoOp.Unchanged, []assistantwire.ModelPurposeID{"task.morning"}) || taskNoOp.UndoReceipt != "" {
		t.Fatalf("unchanged active task = %+v", taskNoOp)
	}
	requireOverrideStatus(t, r.reset(result.Revision, assistantwire.ModelOverrideScopeKindPurpose, "task.retired", false), http.StatusNotFound, "")
	requireOverrideStatus(t, r.reset(catalog.OverridesRevision, assistantwire.ModelOverrideScopeKindAll, "", false), http.StatusConflict, "")
	var restored assistantwire.ModelOverrideRestoreResult
	w := r.restore(result.UndoReceipt)
	requireOverrideStatus(t, w, http.StatusOK, "")
	if err := json.Unmarshal(w.Body.Bytes(), &restored); err != nil {
		t.Fatal(err)
	}
	if len(restored.Restored) != 4 || restored.Counts.Total != 4 || restored.Revision != r.catalog().OverridesRevision {
		t.Fatalf("restore = %+v", restored)
	}
	for _, id := range ids {
		after, old := r.row(id), before[id]
		// Compare the full sparse document including obsolete fields, ignoring only the intentional revision change.
		if !reflect.DeepEqual(withoutModelRevision(t, after.raw), withoutModelRevision(t, old.raw)) ||
			after.revision != old.revision+2 || after.record.Revision != old.record.Revision+2 {
			t.Fatalf("restore %s = %s, earlier %s", id, after.raw, old.raw)
		}
	}
	requireOverrideStatus(t, r.restore(result.UndoReceipt), http.StatusConflict, "")
	if events := r.h.Events(); len(events) != 2 || events[0]["type"] != "model_profile" || events[1]["type"] != "model_profile" {
		t.Fatalf("change notifications = %v", events)
	}
	plugin := r.resetResult(r.reset(restored.Revision, assistantwire.ModelOverrideScopeKindPlugins, "", false))
	if len(plugin.Applied) != 1 || plugin.Applied[0].ID != "plugin.fixture-voice" || plugin.Counts.Total != 4 || plugin.Counts.Plugins != 0 {
		t.Fatalf("plugin scope = %+v", plugin)
	}
}

func TestOverrideResetPostgresCapabilities(t *testing.T) {
	r := newOverrideRig(t)
	claude := proto.Launcher{Name: "claude", Agent: "claude", Source: "builtin"}
	agy := proto.Launcher{Name: "agy", Agent: "agy", Source: proto.HostAgy, Assistant: true}
	r.launchers("server", claude, agy)
	r.put(LaunchersZshrcKey, r.h.zshrc)
	r.binding("assistant", assistantwire.ModelBinding{Provider: "launcher.agy"})
	r.binding(kb.PurposeMeetingRoom, assistantwire.ModelBinding{Provider: "launcher.claude"})
	r.binding(PurposeMain, assistantwire.ModelBinding{Provider: "launcher.claude"})
	room := r.row(kb.PurposeMeetingRoom)
	catalog := r.catalog()
	out := r.resetResult(r.reset(catalog.OverridesRevision, assistantwire.ModelOverrideScopeKindRoot, "assistant", false))
	if len(out.Applied) != 1 || out.Applied[0].ID != PurposeMain || len(out.Skipped) != 1 ||
		out.Skipped[0].ID != kb.PurposeMeetingRoom || out.Skipped[0].Code != assistantwire.ModelResetReasonMeetingGuestIsolationRequired {
		t.Fatalf("ordinary Antigravity reset = %+v", out)
	}
	r.unchanged(kb.PurposeMeetingRoom, room)
	requireOverrideStatus(t, r.request(http.MethodPatch, "/api/v1/model-config/purposes/meeting.room", r.h.manager, "full", "en",
		map[string]any{"provider": nil, "revision": room.record.Revision}), http.StatusBadRequest, "")
	r.unchanged(kb.PurposeMeetingRoom, room)
	// A live capability change does not change the revision or require a second catalog refresh.
	agy.GuestIsolation = true
	r.launchers("server", claude, agy)
	reset := r.resetResult(r.reset(out.Revision, assistantwire.ModelOverrideScopeKindPurpose, kb.PurposeMeetingRoom, false))
	if len(reset.Applied) != 1 || reset.Planned[0].EffectiveResolved.Provider != "launcher.agy" {
		t.Fatalf("isolated Antigravity reset = %+v", reset)
	}

	// Inbox is hosted on a different computer. The same launcher name there needs InboxPolicy and permitted mode.
	r.binding("agent.new", assistantwire.ModelBinding{Provider: "launcher.agy"})
	r.binding(PurposeAgent, assistantwire.ModelBinding{Provider: "launcher.claude", PermissionMode: "auto"})
	r.launchers("inbox", claude, agy)
	catalog = r.catalog()
	preview := r.resetResult(r.reset(catalog.OverridesRevision, assistantwire.ModelOverrideScopeKindPurpose, PurposeAgent, true))
	if len(preview.Skipped) != 1 || preview.Skipped[0].Code != assistantwire.ModelResetReasonInboxLauncherUnsupported {
		t.Fatalf("Inbox eligibility = %+v", preview)
	}
	inboxAgy := agy
	inboxAgy.BuiltinCompanion, inboxAgy.InboxPolicy = true, true
	r.launchers("inbox", claude, inboxAgy)
	noOp := r.resetResult(r.reset(catalog.OverridesRevision, assistantwire.ModelOverrideScopeKindPurpose, PurposeAgent, false))
	if len(noOp.Skipped) != 1 || noOp.Skipped[0].Code != assistantwire.ModelResetReasonPermissionModeUnsupported ||
		noOp.Revision != catalog.OverridesRevision || noOp.UndoReceipt != "" {
		t.Fatalf("approval mode eligibility = %+v", noOp)
	}
	r.binding(PurposeAgent, assistantwire.ModelBinding{Provider: "launcher.claude", PermissionMode: "acceptEdits"})
	inbox := r.resetResult(r.reset(r.catalog().OverridesRevision, assistantwire.ModelOverrideScopeKindPurpose, PurposeAgent, false))
	if len(inbox.Applied) != 1 || r.row(PurposeAgent).record.Binding.PermissionMode != "acceptEdits" {
		t.Fatalf("verified Inbox reset = %+v", inbox)
	}

	// Name a launcher never reported by the execution computer. A localized reason is included with the stable code.
	r.binding("assistant", assistantwire.ModelBinding{Provider: "launcher.unseen"})
	r.binding(PurposeLarkAgent, assistantwire.ModelBinding{Provider: "launcher.claude"})
	catalog = r.catalog()
	for _, lang := range []string{"en", "ja", "zh-Hans"} {
		req := assistantwire.ModelOverrideResetRequest{Scope: assistantwire.ModelOverrideScope{Kind: assistantwire.ModelOverrideScopeKindPurpose, ID: PurposeLarkAgent},
			ExpectedRevision: catalog.OverridesRevision, DryRun: false}
		out := r.resetResult(r.request(http.MethodPost, assistantwire.ModelOverrideResetPath, r.h.manager, "full", lang, req))
		if len(out.Skipped) != 1 || out.Skipped[0].Code != assistantwire.ModelResetReasonCapabilityUnknown ||
			out.Skipped[0].Reason != Mc(i18n.Lang(lang), "reset_capability_unknown") ||
			out.Revision != catalog.OverridesRevision || out.UndoReceipt != "" {
			t.Fatalf("%s unknown eligibility = %+v", lang, out)
		}
	}
}

func TestOverrideResetPostgresDesktopFallback(t *testing.T) {
	r := newOverrideRig(t)
	r.launchers("server", proto.Launcher{Name: "claude", Agent: "claude", Source: "builtin"},
		proto.Launcher{Name: "claude-desktop", Agent: "claude", Source: proto.SourceClaudeDesktop})
	r.put(LaunchersZshrcKey, r.h.zshrc)
	r.binding("assistant", assistantwire.ModelBinding{Provider: "launcher.claude-desktop"})
	r.binding(PurposeLarkAgent, assistantwire.ModelBinding{Provider: "launcher.claude"})
	catalog := r.catalog()
	bulk := r.resetResult(r.reset(catalog.OverridesRevision, assistantwire.ModelOverrideScopeKindAll, "", false))
	if len(bulk.Applied) != 0 || len(bulk.Skipped) != 1 || bulk.Skipped[0].Code != assistantwire.ModelResetReasonDesktopFallback {
		t.Fatalf("desktop bulk = %+v", bulk)
	}
	single := r.resetResult(r.reset(catalog.OverridesRevision, assistantwire.ModelOverrideScopeKindPurpose, PurposeLarkAgent, false))
	if len(single.Applied) != 1 || single.Planned[0].EffectiveResolved.Provider != "launcher.claude" ||
		single.Planned[0].ReasonCode != assistantwire.ModelResetReasonDesktopFallback {
		t.Fatalf("desktop single = %+v", single)
	}
}

func (r *overrideRig) screeningProvider() {
	r.t.Helper()
	key, err := r.c.SealKey("test-provider-key")
	if err != nil {
		r.t.Fatal(err)
	}
	r.put(LaunchersManagedKey, []StoredLauncher{{KeySealed: key, ManagedLauncher: proto.ManagedLauncher{
		Name: "screening", Kind: "api", API: "messages", BaseURL: "https://models.example.invalid", Model: "claude-screening",
		HaikuModel: "claude-haiku-custom",
	}}})
}

func TestOverrideResetPostgresParentProjection(t *testing.T) {
	r := newOverrideRig(t)
	r.screeningProvider()
	r.binding("kb", assistantwire.ModelBinding{Provider: "launcher.screening"})
	r.binding("inbox.triage", assistantwire.ModelBinding{Provider: "legacy.ai", Model: "claude-before"})
	r.binding(PurposeTranslate, assistantwire.ModelBinding{Model: "sonnet"}) // the new API connection has no Sonnet alias
	catalog := r.catalog()
	triage, translate := r.row("inbox.triage"), r.row(PurposeTranslate)
	requireOverrideStatus(t, r.reset(catalog.OverridesRevision, assistantwire.ModelOverrideScopeKindPurpose, "inbox.triage", false),
		http.StatusUnprocessableEntity, "connection_incompatible")
	r.unchanged("inbox.triage", triage)
	r.unchanged(PurposeTranslate, translate)
	bulk := r.resetResult(r.reset(catalog.OverridesRevision, assistantwire.ModelOverrideScopeKindRoot, "kb", false))
	if len(bulk.Planned) != 2 || bulk.Planned[0].ID != "inbox.triage" || bulk.Planned[1].ID != PurposeTranslate ||
		bulk.Planned[1].EffectiveResolved.Model != "claude-haiku-custom" || bulk.Revision != r.catalog().OverridesRevision {
		t.Fatalf("parent-first projection = %+v", bulk)
	}
}

func TestOverrideResetPostgresTriageDependencies(t *testing.T) {
	r := newOverrideRig(t)
	r.screeningProvider()
	r.binding("kb", assistantwire.ModelBinding{Provider: "legacy.kb"})
	r.h.mu.Lock()
	r.h.hello.Models.AI = aiwire.Config{}
	r.h.mu.Unlock()
	r.binding("inbox.triage", assistantwire.ModelBinding{Provider: "launcher.screening"})
	catalog := r.catalog()
	before := r.row("inbox.triage")
	r.h.triagePlugins = []string{"Dependent example"}
	for _, dry := range []bool{true, false} {
		out := r.reset(catalog.OverridesRevision, assistantwire.ModelOverrideScopeKindRoot, "kb", dry)
		requireOverrideStatus(t, out, http.StatusUnprocessableEntity, "triage_model_in_use")
		if !strings.Contains(out.Body.String(), `"plugins":["Dependent example"]`) {
			t.Fatalf("missing dependency list: %s", out.Body)
		}
		r.unchanged("inbox.triage", before)
	}
	r.h.triageErr = errors.New("fixture inventory unavailable")
	requireOverrideStatus(t, r.reset(catalog.OverridesRevision, assistantwire.ModelOverrideScopeKindRoot, "kb", false),
		http.StatusServiceUnavailable, "")
	r.unchanged("inbox.triage", before)

	// If nobody depends on screening it can be skipped, and its child still derives from the kept connection.
	r.h.triagePlugins, r.h.triageErr = nil, nil
	r.binding(PurposeTranslate, assistantwire.ModelBinding{Model: "claude-translation"})
	partial := r.resetResult(r.reset(r.catalog().OverridesRevision, assistantwire.ModelOverrideScopeKindRoot, "kb", false))
	if len(partial.Skipped) != 1 || partial.Skipped[0].ID != "inbox.triage" || len(partial.Planned) != 1 ||
		partial.Planned[0].ID != PurposeTranslate || partial.Planned[0].EffectiveResolved.Model != "claude-haiku-custom" {
		t.Fatalf("children must use the retained parent's binding: %+v", partial)
	}
	r.unchanged("inbox.triage", before)
}

func TestOverrideResetPostgresAtomicFailure(t *testing.T) {
	freshDatabases(t)
	r := newOverrideRig(t)
	r.binding("agent.delegate", assistantwire.ModelBinding{Model: "claude-assessment"})
	r.binding(PurposeTranslate, assistantwire.ModelBinding{Model: "claude-translation"})
	first, last := r.row("agent.delegate"), r.row(PurposeTranslate)
	revision := r.catalog().OverridesRevision
	conn, err := pgx.Connect(t.Context(), r.url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	_, err = conn.Exec(t.Context(), `
		CREATE SEQUENCE override_test_writes;
		CREATE FUNCTION override_test_fail() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF NEW.key = 'model_config.agent.delegate' THEN
				PERFORM nextval('override_test_writes');
			ELSIF NEW.key = 'model_config.translate' THEN
				RAISE EXCEPTION 'fixture failure after first row';
			END IF;
			RETURN NEW;
		END
		$$;
		CREATE TRIGGER override_test_fail BEFORE UPDATE ON settings
		FOR EACH ROW EXECUTE FUNCTION override_test_fail();
	`)
	if err != nil {
		t.Fatal(err)
	}
	requireOverrideStatus(t, r.reset(revision, assistantwire.ModelOverrideScopeKindRoot, "kb", false), http.StatusInternalServerError, "")
	var attempted bool
	if err := conn.QueryRow(t.Context(), "SELECT is_called FROM override_test_writes").Scan(&attempted); err != nil || !attempted {
		t.Fatalf("first UPDATE did not run before the failure: attempted=%v, err=%v", attempted, err)
	}
	r.unchanged("agent.delegate", first)
	r.unchanged(PurposeTranslate, last)
	if r.catalog().OverridesRevision != revision || len(r.h.Events()) != 0 {
		t.Fatal("failed transaction changed the revision or emitted a notification")
	}
}

// Embed a narrow port so the test can let another database connection win between planning and the transaction.
type competingOverrideStore struct {
	*db.DB
	beforeCompare func() error
}

func (s competingOverrideStore) CompareSettingsRevisions(ctx context.Context, expected map[string]int64, writes map[string]any) (map[string]int64, bool, error) {
	if err := s.beforeCompare(); err != nil {
		return nil, false, err
	}
	return s.DB.CompareSettingsRevisions(ctx, expected, writes)
}

func TestOverrideResetPostgresAtomicCAS(t *testing.T) {
	r := newOverrideRig(t)
	r.binding("agent.delegate", assistantwire.ModelBinding{Model: "claude-assessment"})
	r.binding(PurposeTranslate, assistantwire.ModelBinding{Model: "claude-translation"})
	first, last := r.row("agent.delegate"), r.row(PurposeTranslate)
	stale := r.catalog().OverridesRevision
	conn, err := pgx.Connect(t.Context(), r.url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	r.h.SetStore(competingOverrideStore{DB: r.db, beforeCompare: func() error {
		// Advance the database row revision without changing the JSON revision to verify which CAS protects the write.
		_, err := conn.Exec(t.Context(), "UPDATE settings SET value = value WHERE key = $1", ModelRecordKey(PurposeTranslate))
		return err
	}})
	requireOverrideStatus(t, r.reset(stale, assistantwire.ModelOverrideScopeKindRoot, "kb", false), http.StatusConflict, "")
	r.unchanged("agent.delegate", first)
	conflicted := r.row(PurposeTranslate)
	if conflicted.revision != last.revision+1 || !bytes.Equal(conflicted.raw, last.raw) || len(r.h.Events()) != 0 {
		t.Fatalf("competing edit was overwritten or notified: %+v", conflicted.record)
	}
	r.h.SetStore(r.db)
	result := r.resetResult(r.reset(stale, assistantwire.ModelOverrideScopeKindRoot, "kb", false))
	first = r.row("agent.delegate")
	// Restore also guards on the database revision after validating its prospective choices.
	r.h.SetStore(competingOverrideStore{DB: r.db, beforeCompare: func() error {
		_, err := conn.Exec(t.Context(), "UPDATE settings SET value = value WHERE key = $1", ModelRecordKey(PurposeTranslate))
		return err
	}})
	requireOverrideStatus(t, r.restore(result.UndoReceipt), http.StatusConflict, "")
	r.unchanged("agent.delegate", first)
}

func TestOverrideResetPostgresConcurrentDevicesAndScope(t *testing.T) {
	r := newOverrideRig(t)
	r.binding(PurposeTranslate, assistantwire.ModelBinding{Model: "claude-translation"})
	revision := r.catalog().OverridesRevision
	start := make(chan struct{})
	responses := make(chan int, 2)
	for range 2 {
		go func() {
			<-start
			responses <- r.reset(revision, assistantwire.ModelOverrideScopeKindAll, "", false).Code
		}()
	}
	close(start)
	statuses := []int{<-responses, <-responses}
	slices.Sort(statuses)
	if !slices.Equal(statuses, []int{http.StatusOK, http.StatusConflict}) {
		t.Fatalf("two devices got %v", statuses)
	}
	// Adding a visible task with an override invalidates even a preview that did not include it.
	revision = r.catalog().OverridesRevision
	r.binding("task.morning", assistantwire.ModelBinding{Model: "claude-routine"})
	requireOverrideStatus(t, r.reset(revision, assistantwire.ModelOverrideScopeKindAll, "", false), http.StatusConflict, "")
	// A normal PUT between preview and commit also invalidates the catalog revision.
	revision = r.catalog().OverridesRevision
	requireOverrideStatus(t, r.request(http.MethodPut, "/api/v1/model-config/purposes/translate", r.h.manager, "full", "en",
		map[string]any{"model": "claude-device-edit", "revision": r.row(PurposeTranslate).record.Revision}), http.StatusOK, "")
	requireOverrideStatus(t, r.reset(revision, assistantwire.ModelOverrideScopeKindAll, "", false), http.StatusConflict, "")
}

func TestOverridePostgresProfileAndRoleEditsConflict(t *testing.T) {
	r := newOverrideRig(t)
	r.binding(PurposeTranslate, assistantwire.ModelBinding{Model: "claude-translation"})
	r.put(ModelProfilesKey, ModelProfiles{Revision: 1, Profiles: []ModelProfile{{
		ID: "custom", Name: "Custom", Purposes: map[string]assistantwire.ModelBinding{PurposeTranslate: {Model: "claude-profile"}},
	}}})
	stale := r.catalog().OverridesRevision
	requireOverrideStatus(t, r.request(http.MethodPost, "/api/v1/model-profiles/custom/apply", r.h.manager, "full", "en", nil), http.StatusOK, "")
	requireOverrideStatus(t, r.reset(stale, assistantwire.ModelOverrideScopeKindAll, "", false), http.StatusConflict, "")

	if err := r.h.updateSettings(t.Context(), func(v *rootSettings) { v.CollaborationRoles = new(true) }); err != nil {
		t.Fatal(err)
	}
	r.binding(PurposeSupervise, assistantwire.ModelBinding{Model: "claude-supervisor"})
	reset := r.resetResult(r.reset(r.catalog().OverridesRevision, assistantwire.ModelOverrideScopeKindPurpose, PurposeSupervise, false))
	if reset.UndoReceipt == "" {
		t.Fatalf("supervision reset = %+v", reset)
	}
	roles, err := r.c.modelRolesView(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	requireOverrideStatus(t, r.request(http.MethodPut, "/api/v1/model-roles/"+SuperviseRole, r.h.manager, "full", "en", map[string]any{
		"revision": roles.Revision, "inherit": true, "display_name": "Updated supervisor",
	}), http.StatusOK, "")
	edited := r.row(PurposeSupervise)
	requireOverrideStatus(t, r.restore(reset.UndoReceipt), http.StatusConflict, "")
	r.unchanged(PurposeSupervise, edited)
}

func TestOverrideRestorePostgresReceiptBoundaries(t *testing.T) {
	r := newOverrideRig(t)
	const roomID = kb.PurposeMeetingRoom
	claude := proto.Launcher{Name: "claude", Agent: "claude", Source: "builtin"}
	agy := proto.Launcher{Name: "agy", Agent: "agy", Source: proto.HostAgy, Assistant: true, GuestIsolation: true}
	r.launchers("server", claude, agy)
	r.put(LaunchersZshrcKey, r.h.zshrc)
	r.binding(PurposeMain, assistantwire.ModelBinding{Provider: "launcher.claude"})
	r.binding(roomID, assistantwire.ModelBinding{Provider: "launcher.agy"})
	reset := r.resetResult(r.reset(r.catalog().OverridesRevision, assistantwire.ModelOverrideScopeKindAll, "", false))
	require := func(receipt assistantwire.ModelOverrideUndoReceipt, status int, code string) {
		t.Helper()
		requireOverrideStatus(t, r.restore(receipt), status, code)
	}
	receipt := reset.UndoReceipt
	if len(reset.Applied) != 2 || receipt == "" {
		t.Fatalf("expected an undo for two changes: %+v", reset)
	}
	room, main := r.row(roomID), r.row(PurposeMain)
	bad := 'A'
	if receipt[0] == 'A' {
		bad = 'B'
	}
	require(assistantwire.ModelOverrideUndoReceipt(string(bad)+string(receipt[1:])), http.StatusBadRequest, "invalid_undo_receipt")
	// Different Manager sharing the same key material and even the same database cannot consume this receipt.
	owner := r.h.manager
	r.h.manager = "other-manager"
	require(receipt, http.StatusBadRequest, "invalid_undo_receipt")
	r.h.manager = owner
	undo, err := r.c.openOverrideUndo(receipt, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	undo.ExpiresAt = time.Now().Add(-time.Minute)
	expired, err := r.c.sealOverrideUndo(undo)
	if err != nil {
		t.Fatal(err)
	}
	require(expired, http.StatusGone, "undo_receipt_expired")
	agy.GuestIsolation = false
	r.launchers("server", claude, agy)
	require(receipt, http.StatusUnprocessableEntity, "meeting_guest_isolation_required")
	r.unchanged(roomID, room)
	r.unchanged(PurposeMain, main)
	agy.GuestIsolation = true
	r.launchers("server", claude, agy)
	require(receipt, http.StatusOK, "")
	require(receipt, http.StatusConflict, "")
}

func TestOverrideRestorePostgresRechecksTriageDependencies(t *testing.T) {
	r := newOverrideRig(t)
	r.screeningProvider()
	r.binding("inbox.triage", assistantwire.ModelBinding{Provider: "launcher.screening"})
	reset := r.resetResult(r.reset(r.catalog().OverridesRevision, assistantwire.ModelOverrideScopeKindPurpose, "inbox.triage", false))
	if reset.UndoReceipt == "" {
		t.Fatalf("screening reset = %+v", reset)
	}
	before := r.row("inbox.triage")
	r.put(LaunchersManagedKey, []StoredLauncher{})
	r.h.triagePlugins = []string{"Dependent example"}
	requireOverrideStatus(t, r.restore(reset.UndoReceipt), http.StatusUnprocessableEntity, "triage_model_in_use")
	r.unchanged("inbox.triage", before)
	r.h.triageErr = errors.New("fixture inventory unavailable")
	requireOverrideStatus(t, r.restore(reset.UndoReceipt), http.StatusServiceUnavailable, "")
	r.unchanged("inbox.triage", before)
}

func TestOverrideWritePostgresAdmission(t *testing.T) {
	r := newOverrideRig(t)
	current := r.catalog().OverridesRevision
	validReset := assistantwire.ModelOverrideResetRequest{
		Scope: assistantwire.ModelOverrideScope{Kind: assistantwire.ModelOverrideScopeKindAll}, ExpectedRevision: current, DryRun: true,
	}
	for _, path := range []string{assistantwire.ModelOverrideResetPath, assistantwire.ModelOverrideRestorePath} {
		for _, role := range []string{"", "answer", "extension"} {
			requireOverrideStatus(t, r.request(http.MethodPost, path, r.h.manager, role, "en", validReset), http.StatusForbidden, "")
		}
		requireOverrideStatus(t, r.request(http.MethodPost, path+"?manager="+r.h.manager, "", "full", "en", validReset), http.StatusBadRequest, "")
		requireOverrideStatus(t, r.request(http.MethodPost, path, "other-manager", "full", "en", validReset), http.StatusForbidden, "")
		requireOverrideStatus(t, r.request(http.MethodPost, path+"?manager=other-manager", r.h.manager, "full", "en", validReset), http.StatusBadRequest, "")
	}
	for _, body := range []any{
		map[string]any{"scope": validReset.Scope, "expected_revision": current},
		map[string]any{"scope": validReset.Scope, "expected_revision": current, "dry_run": nil},
		map[string]any{"scope": map[string]string{"kind": "all", "id": PurposeSupervise}, "expected_revision": current, "dry_run": true},
		map[string]any{"scope": map[string]string{"kind": "future"}, "expected_revision": current, "dry_run": true},
	} {
		requireOverrideStatus(t, r.request(http.MethodPost, assistantwire.ModelOverrideResetPath, r.h.manager, "full", "en", body), http.StatusBadRequest, "")
	}
}
