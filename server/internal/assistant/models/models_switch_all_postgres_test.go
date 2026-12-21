package models

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// The rig's Service has no logical conversation store: picks live in the model pick book only.
func (h *overrideTestHost) StoreInstalled() bool { return false }

func (h *overrideTestHost) LogicalUpdatePick(context.Context, string, func(ModelPick, bool) (*ModelPick, bool)) (bool, error) {
	return false, nil
}

func (h *overrideTestHost) LogicalPickConversation(context.Context, string, string) (*db.LogicalConversation, error) {
	return nil, nil
}

func (r *overrideRig) switchAll(in assistantwire.ModelSwitchAllRequest) *httptest.ResponseRecorder {
	return r.request(http.MethodPost, assistantwire.ModelSwitchAllPath, r.h.manager, "full", "en", in)
}

func (r *overrideRig) switchResult(w *httptest.ResponseRecorder) assistantwire.ModelSwitchAllResult {
	r.t.Helper()
	requireOverrideStatus(r.t, w, http.StatusOK, "")
	var out assistantwire.ModelSwitchAllResult
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		r.t.Fatal(err)
	}
	if out.Changes == nil || out.Skipped == nil || out.Conversations == nil {
		r.t.Fatalf("missing result arrays: %s", w.Body)
	}
	return out
}

func switchChange(out assistantwire.ModelSwitchAllResult, kind assistantwire.ModelSwitchTargetKind, id string) (assistantwire.ModelSwitchChange, bool) {
	i := slices.IndexFunc(out.Changes, func(c assistantwire.ModelSwitchChange) bool { return c.Kind == kind && string(c.ID) == id })
	if i < 0 {
		return assistantwire.ModelSwitchChange{}, false
	}
	return out.Changes[i], true
}

func switchSkip(out assistantwire.ModelSwitchAllResult, kind assistantwire.ModelSwitchTargetKind, id string) (assistantwire.ModelSwitchSkipped, bool) {
	i := slices.IndexFunc(out.Skipped, func(c assistantwire.ModelSwitchSkipped) bool { return c.Kind == kind && string(c.ID) == id })
	if i < 0 {
		return assistantwire.ModelSwitchSkipped{}, false
	}
	return out.Skipped[i], true
}

// Switch all writes the defaults, the explicit overrides and the scheduled tasks it was asked to in one write, and the
// override restore puts every row back from its receipt.
func TestSwitchAllPostgresRoundTrip(t *testing.T) {
	r := newOverrideRig(t)
	r.binding("assistant", assistantwire.ModelBinding{Provider: "launcher.claude", Model: "claude-old"})
	r.binding("agent.new", assistantwire.ModelBinding{Provider: "launcher.claude", Model: "claude-old", Effort: "low"})
	r.binding(PurposeMain, assistantwire.ModelBinding{Provider: "launcher.claude", Model: "claude-main", PermissionMode: "acceptEdits"})
	r.binding("task.morning", assistantwire.ModelBinding{Model: "claude-morning"})
	ids := []string{"assistant", "agent.new", PurposeMain, "task.morning"}
	before := map[string]overrideRow{}
	for _, id := range ids {
		before[id] = r.row(id)
	}
	catalog := r.catalog()
	if !catalog.SwitchAll {
		t.Fatalf("catalog does not offer Switch all: %+v", catalog.ModelInheritanceCatalog)
	}
	req := assistantwire.ModelSwitchAllRequest{Provider: "launcher.claude", Model: "claude-new", Effort: "high", DryRun: true, ExpectedRevision: catalog.OverridesRevision}
	preview := r.switchResult(r.switchAll(req))
	if preview.Applied || preview.UndoReceipt != "" || preview.Revision == catalog.OverridesRevision {
		t.Fatalf("preview = %+v", preview)
	}
	for _, id := range []string{"assistant", "agent.new"} {
		if change, ok := switchChange(preview, assistantwire.ModelSwitchTargetKindDefault, id); !ok || change.After.Model != "claude-new" || change.After.Effort != "high" {
			t.Fatalf("preview of %s = %+v", id, preview)
		}
	}
	if _, ok := switchChange(preview, assistantwire.ModelSwitchTargetKindOverride, PurposeMain); ok {
		t.Fatalf("an override changed without include_overrides: %+v", preview)
	}
	for _, id := range ids {
		r.unchanged(id, before[id])
	}

	req.DryRun, req.IncludeOverrides, req.ClearRoutineOverrides = false, true, true
	result := r.switchResult(r.switchAll(req))
	if !result.Applied || result.UndoReceipt == "" || result.Revision != r.catalog().OverridesRevision {
		t.Fatalf("switch = %+v", result)
	}
	if _, ok := switchChange(result, assistantwire.ModelSwitchTargetKindOverride, PurposeMain); !ok {
		t.Fatalf("main chat override not switched: %+v", result)
	}
	if _, ok := switchChange(result, assistantwire.ModelSwitchTargetKindRoutine, "task.morning"); !ok {
		t.Fatalf("scheduled task not reset: %+v", result)
	}
	for _, id := range []string{"assistant", "agent.new"} {
		if b := r.row(id).record.Binding; b.Provider != "launcher.claude" || b.Model != "claude-new" || b.Effort != "high" {
			t.Fatalf("%s after switch = %+v", id, b)
		}
	}
	if b := r.row(PurposeMain).record.Binding; b.Model != "claude-new" || b.PermissionMode != "acceptEdits" {
		t.Fatalf("main chat after switch keeps its permission mode only: %+v", b)
	}
	if b := r.row("task.morning").record.Binding; len(modelOverrideFields(b)) != 0 {
		t.Fatalf("scheduled task after switch = %+v", b)
	}
	requireOverrideStatus(t, r.switchAll(req), http.StatusConflict, "")

	w := r.restore(result.UndoReceipt)
	requireOverrideStatus(t, w, http.StatusOK, "")
	for _, id := range ids {
		after, old := r.row(id), before[id]
		if !reflect.DeepEqual(withoutModelRevision(t, after.raw), withoutModelRevision(t, old.raw)) || after.revision != old.revision+2 {
			t.Fatalf("restore %s = %s, earlier %s", id, after.raw, old.raw)
		}
	}
	requireOverrideStatus(t, r.restore(result.UndoReceipt), http.StatusConflict, "")
}

// A default with no saved record becomes one on the switch, and the receipt takes its model fields away again.
func TestSwitchAllPostgresCreatesAndRestoresAMissingDefault(t *testing.T) {
	r := newOverrideRig(t)
	catalog := r.catalog()
	result := r.switchResult(r.switchAll(assistantwire.ModelSwitchAllRequest{
		Provider: "launcher.claude", Model: "claude-new", ExpectedRevision: catalog.OverridesRevision,
	}))
	if !result.Applied {
		t.Fatalf("switch = %+v", result)
	}
	if b := r.row("agent.new").record.Binding; b.Provider != "launcher.claude" || b.Model != "claude-new" {
		t.Fatalf("agent.new after switch = %+v", b)
	}
	requireOverrideStatus(t, r.restore(result.UndoReceipt), http.StatusOK, "")
	if b := r.row("agent.new").record.Binding; len(modelOverrideFields(b)) != 0 {
		t.Fatalf("agent.new after undo = %+v", b)
	}
}

// Agent presets keep their own thinking levels where the model takes them, a balanced pool is kept unless asked, and
// the receipt restores the presets with the defaults.
func TestSwitchAllPostgresPresets(t *testing.T) {
	r := newOverrideRig(t)
	pool := ModelTier{Launcher: "claude", Model: "claude-a", Candidates: []TierCandidate{{Launcher: "claude", Model: "claude-a"}, {Launcher: "claude", Model: "claude-b"}}}
	r.put(ModelProfilesKey, ModelProfiles{Revision: 4, Profiles: []ModelProfile{{ID: "daily", Name: "Daily", UpdatedAt: time.Unix(0, 0).UTC(), Tiers: map[string]ModelTier{
		"core":    {Launcher: "claude", Model: "claude-old", Effort: "xhigh", Description: "Hard work"},
		"economy": {Launcher: "claude", Model: "claude-old", Effort: "low"},
		"pool":    pool,
	}}}})
	r.put(ModelProfileStateKey, ModelProfileState{Active: "daily"})
	catalog := r.catalog()
	req := assistantwire.ModelSwitchAllRequest{Provider: "launcher.claude", Model: "claude-new", IncludeTiers: true, ExpectedRevision: catalog.OverridesRevision}
	result := r.switchResult(r.switchAll(req))
	if result.ActiveProfileID != "daily" || !result.Applied {
		t.Fatalf("switch = %+v", result)
	}
	if skip, ok := switchSkip(result, assistantwire.ModelSwitchTargetKindPreset, "pool"); !ok || skip.Code != assistantwire.ModelSwitchSkipCodeBalancedKept {
		t.Fatalf("balanced pool = %+v", result.Skipped)
	}
	profiles, _, err := r.c.ReadModelProfiles(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	tiers := profiles.Profiles[0].Tiers
	if core := tiers["core"]; core.Model != "claude-new" || core.Effort != "xhigh" || core.Description != "Hard work" {
		t.Fatalf("core after switch = %+v", core)
	}
	if economy := tiers["economy"]; economy.Model != "claude-new" || economy.Effort != "low" {
		t.Fatalf("economy after switch = %+v", economy)
	}
	if !reflect.DeepEqual(tiers["pool"], pool) || profiles.Revision != 5 {
		t.Fatalf("pool after switch = %+v (revision %d)", tiers["pool"], profiles.Revision)
	}
	w := r.restore(result.UndoReceipt)
	requireOverrideStatus(t, w, http.StatusOK, "")
	var restored assistantwire.ModelOverrideRestoreResult
	if err := json.Unmarshal(w.Body.Bytes(), &restored); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(restored.RestoredPresets, []string{"core", "economy"}) {
		t.Fatalf("restored presets = %+v", restored)
	}
	profiles, _, _ = r.c.ReadModelProfiles(t.Context())
	if core := profiles.Profiles[0].Tiers["core"]; core.Model != "claude-old" || core.Effort != "xhigh" {
		t.Fatalf("core after undo = %+v", core)
	}

	// tiers_mode all replaces the pool with the single model; the receipt brings the pool back.
	req.TiersMode, req.ExpectedRevision = assistantwire.ModelSwitchTiersModeAll, r.catalog().OverridesRevision
	result = r.switchResult(r.switchAll(req))
	profiles, _, _ = r.c.ReadModelProfiles(t.Context())
	if got := profiles.Profiles[0].Tiers["pool"]; len(got.Candidates) != 0 || got.Model != "claude-new" {
		t.Fatalf("pool with tiers_mode all = %+v", got)
	}
	// A profile edit after the switch makes its undo conflict instead of overwriting the edit.
	profiles.Revision++
	r.put(ModelProfilesKey, profiles)
	requireOverrideStatus(t, r.restore(result.UndoReceipt), http.StatusConflict, "")
}

func TestSwitchAllPostgresRequestChecks(t *testing.T) {
	r := newOverrideRig(t)
	catalog := r.catalog()
	for name, body := range map[string]any{
		"missing dry_run":  map[string]any{"provider": "launcher.claude", "expected_revision": catalog.OverridesRevision},
		"missing provider": map[string]any{"dry_run": true, "expected_revision": catalog.OverridesRevision},
		"bad tiers mode":   map[string]any{"provider": "launcher.claude", "dry_run": true, "expected_revision": catalog.OverridesRevision, "tiers_mode": "some"},
		"unknown field":    map[string]any{"provider": "launcher.claude", "dry_run": true, "expected_revision": catalog.OverridesRevision, "extra": true},
	} {
		t.Run(name, func(t *testing.T) {
			requireOverrideStatus(t, r.request(http.MethodPost, assistantwire.ModelSwitchAllPath, r.h.manager, "full", "en", body), http.StatusBadRequest, "")
		})
	}
	requireOverrideStatus(t, r.request(http.MethodPost, assistantwire.ModelSwitchAllPath, r.h.manager, "answer", "en",
		assistantwire.ModelSwitchAllRequest{Provider: "launcher.claude", DryRun: true, ExpectedRevision: catalog.OverridesRevision}), http.StatusForbidden, "")
	requireOverrideStatus(t, r.switchAll(assistantwire.ModelSwitchAllRequest{Provider: "launcher.claude", DryRun: true, ExpectedRevision: "stale"}), http.StatusConflict, "")
	requireOverrideStatus(t, r.switchAll(assistantwire.ModelSwitchAllRequest{Provider: "launcher.missing", DryRun: true, ExpectedRevision: catalog.OverridesRevision}), http.StatusUnprocessableEntity, "")

	// An older Hub does not relay the command: the catalog does not offer it, and nothing else in it changes.
	r.h.mu.Lock()
	r.h.hello.ModelSwitchAll = false
	r.h.mu.Unlock()
	if old := r.catalog(); old.SwitchAll || old.OverridesRevision != catalog.OverridesRevision || !old.OverrideWrites {
		t.Fatalf("old Hub catalog = %+v", old.ModelInheritanceCatalog)
	}
}

// follow_defaults is off by default: a switch without it never touches a conversation's own model.
func TestSwitchAllPostgresLeavesConversationPicksAlone(t *testing.T) {
	r := newOverrideRig(t)
	picks := map[string]ModelPick{"session-1": {MachineID: "server", Launcher: "claude", Model: "claude-mine", At: time.Unix(10, 0).UTC()}}
	r.put(ModelPicksKey, picks)
	catalog := r.catalog()
	result := r.switchResult(r.switchAll(assistantwire.ModelSwitchAllRequest{Provider: "launcher.claude", Model: "claude-new", ExpectedRevision: catalog.OverridesRevision}))
	if len(result.Conversations) != 0 {
		t.Fatalf("switch without follow_defaults = %+v", result)
	}
	var stored map[string]ModelPick
	if _, err := r.db.Setting(t.Context(), ModelPicksKey, &stored); err != nil || !reflect.DeepEqual(stored, picks) {
		t.Fatalf("picks after switch = %+v, %v", stored, err)
	}
	w := r.request(http.MethodGet, assistantwire.ModelConversationPicksPath, r.h.manager, "full", "en", nil)
	requireOverrideStatus(t, w, http.StatusOK, "")
	var listed assistantwire.ModelConversationPicks
	if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Conversations) != 1 || listed.Conversations[0].SessionID != "session-1" || listed.Conversations[0].Current.Model != "claude-mine" {
		t.Fatalf("conversation picks = %+v", listed)
	}

	result = r.switchResult(r.switchAll(assistantwire.ModelSwitchAllRequest{
		Provider: "launcher.claude", Model: "claude-other", FollowDefaults: true, ExpectedRevision: r.catalog().OverridesRevision,
	}))
	if len(result.Conversations) != 1 || result.Conversations[0].SessionID != "session-1" {
		t.Fatalf("switch with follow_defaults = %+v", result)
	}
	stored = nil
	if _, err := r.db.Setting(t.Context(), ModelPicksKey, &stored); err != nil || len(stored) != 0 {
		t.Fatalf("picks after following = %+v, %v", stored, err)
	}
}

// resetRoutine evaluates the task's post-reset effective binding against the planned defaults:
// (1) when global defaults already match the new source and only a task overrides an old source,
// (2) when defaults and the task reset happen in the same batch, and
// (3) when a task's explicit override happens to match the current global default.
func TestSwitchAllPostgresRoutineResetEvaluation(t *testing.T) {
	addAltClaudeLauncher := func(r *overrideRig) {
		list := []proto.Launcher{
			{Name: "claude", Source: "builtin", Agent: "claude"},
			{Name: "claude-alt", Source: "zshrc", Agent: "claude"},
		}
		r.h.mu.Lock()
		r.h.launcherList = list
		r.h.mu.Unlock()
		r.launchers("server", list...)
		r.launchers("inbox", list...)
		r.put(LaunchersZshrcKey, map[string][]proto.Launcher{"server": list, "inbox": list})
	}

	t.Run("default already on new source", func(t *testing.T) {
		r := newOverrideRig(t)
		addAltClaudeLauncher(r)
		r.binding("assistant", assistantwire.ModelBinding{Provider: "launcher.claude-alt", Effort: "high"})
		r.binding("task.morning", assistantwire.ModelBinding{Provider: "launcher.claude"})
		beforeTask := r.row("task.morning")

		req := assistantwire.ModelSwitchAllRequest{
			Provider:              "launcher.claude-alt",
			ClearRoutineOverrides: true,
			DryRun:                true,
			ExpectedRevision:      r.catalog().OverridesRevision,
		}
		preview := r.switchResult(r.switchAll(req))
		if skip, ok := switchSkip(preview, assistantwire.ModelSwitchTargetKindDefault, "assistant"); !ok || skip.Code != assistantwire.ModelSwitchSkipCodeAlreadyMatches {
			t.Fatalf("assistant skip = %+v (found=%v); preview = %+v", skip, ok, preview)
		}
		ch, ok := switchChange(preview, assistantwire.ModelSwitchTargetKindRoutine, "task.morning")
		if !ok {
			t.Fatalf("routine change missing: %+v", preview)
		}
		if ch.Before.Provider != "launcher.claude" || ch.After.Provider != "launcher.claude-alt" {
			t.Fatalf("routine change before=%+v after=%+v, want claude -> claude-alt", ch.Before, ch.After)
		}
		r.unchanged("task.morning", beforeTask)

		req.DryRun = false
		applied := r.switchResult(r.switchAll(req))
		if !applied.Applied || applied.UndoReceipt == "" {
			t.Fatalf("applied = %+v", applied)
		}
		if b := r.row("task.morning").record.Binding; len(modelOverrideFields(b)) != 0 {
			t.Fatalf("task.morning after apply = %+v, want cleared overrides", b)
		}
		requireOverrideStatus(t, r.restore(applied.UndoReceipt), http.StatusOK, "")
		if b := r.row("task.morning").record.Binding; b.Provider != "launcher.claude" {
			t.Fatalf("task.morning after undo = %+v, want launcher.claude", b)
		}
	})

	t.Run("same batch switches default and resets routine", func(t *testing.T) {
		r := newOverrideRig(t)
		addAltClaudeLauncher(r)
		r.binding("assistant", assistantwire.ModelBinding{Provider: "launcher.claude", Effort: "high"})
		r.binding("task.morning", assistantwire.ModelBinding{Provider: "launcher.claude", Model: "claude-morning"})

		req := assistantwire.ModelSwitchAllRequest{
			Provider:              "launcher.claude-alt",
			ClearRoutineOverrides: true,
			DryRun:                true,
			ExpectedRevision:      r.catalog().OverridesRevision,
		}
		preview := r.switchResult(r.switchAll(req))
		if def, ok := switchChange(preview, assistantwire.ModelSwitchTargetKindDefault, "assistant"); !ok || def.After.Provider != "launcher.claude-alt" {
			t.Fatalf("assistant change = %+v (found=%v); preview = %+v", def, ok, preview)
		}
		ch, ok := switchChange(preview, assistantwire.ModelSwitchTargetKindRoutine, "task.morning")
		if !ok {
			t.Fatalf("routine change missing: %+v", preview)
		}
		if ch.Before.Provider != "launcher.claude" || ch.Before.Model != "claude-morning" || ch.After.Provider != "launcher.claude-alt" || ch.After.Model != "" {
			t.Fatalf("routine change before=%+v after=%+v, want claude/claude-morning -> claude-alt/default", ch.Before, ch.After)
		}

		req.DryRun = false
		applied := r.switchResult(r.switchAll(req))
		if !applied.Applied {
			t.Fatalf("applied = %+v", applied)
		}
		if b := r.row("assistant").record.Binding; b.Provider != "launcher.claude-alt" {
			t.Fatalf("assistant after apply = %+v", b)
		}
		if b := r.row("task.morning").record.Binding; len(modelOverrideFields(b)) != 0 {
			t.Fatalf("task.morning after apply = %+v", b)
		}
	})

	t.Run("routine override matches current default", func(t *testing.T) {
		r := newOverrideRig(t)
		addAltClaudeLauncher(r)
		r.binding("assistant", assistantwire.ModelBinding{Provider: "launcher.claude", Effort: "high"})
		r.binding("task.morning", assistantwire.ModelBinding{Provider: "launcher.claude", Effort: "high"})

		req := assistantwire.ModelSwitchAllRequest{
			Provider:              "launcher.claude",
			ClearRoutineOverrides: true,
			DryRun:                true,
			ExpectedRevision:      r.catalog().OverridesRevision,
		}
		preview := r.switchResult(r.switchAll(req))
		if skip, ok := switchSkip(preview, assistantwire.ModelSwitchTargetKindDefault, "assistant"); !ok || skip.Code != assistantwire.ModelSwitchSkipCodeAlreadyMatches {
			t.Fatalf("assistant skip = %+v (found=%v); preview = %+v", skip, ok, preview)
		}
		ch, ok := switchChange(preview, assistantwire.ModelSwitchTargetKindRoutine, "task.morning")
		if !ok {
			t.Fatalf("routine change missing when override equals default: %+v", preview)
		}
		if ch.Before.Provider != "launcher.claude" || ch.After.Provider != "launcher.claude" || ch.Before.Model != "" || ch.After.Model != "" {
			t.Fatalf("routine change before=%+v after=%+v, want claude/default -> claude/default", ch.Before, ch.After)
		}

		req.DryRun = false
		applied := r.switchResult(r.switchAll(req))
		if !applied.Applied {
			t.Fatalf("applied = %+v", applied)
		}
		if b := r.row("task.morning").record.Binding; len(modelOverrideFields(b)) != 0 {
			t.Fatalf("task.morning after apply = %+v, want cleared override so it follows defaults", b)
		}
	})
}

// Background processing (kb and explicit overrides rooted under kb) stays unchanged by default unless include_background
// is set, in both single-source and balanced-pool modes, and participates in Undo when opted in.
func TestSwitchAllPostgresBackgroundKeptByDefaultAndOptIn(t *testing.T) {
	r := newOverrideRig(t)
	addCodexLauncher(r)
	const extPurpose = "extension.example-bg"
	r.h.modelExts = []assistantwire.ModelExtension{{ID: "example-bg", Name: "Example background"}}
	r.binding("assistant", assistantwire.ModelBinding{Provider: "launcher.claude", Model: "claude-old"})
	r.binding("kb", assistantwire.ModelBinding{Provider: "legacy.ai", Model: "bg-old"})
	r.binding("inbox.triage", assistantwire.ModelBinding{Provider: "legacy.ai", Model: "triage-old"})
	r.binding(PurposeTranslate, assistantwire.ModelBinding{Provider: "legacy.ai", Model: "translate-old"})
	r.binding(extPurpose, assistantwire.ModelBinding{Provider: "legacy.ai", Model: "ext-old"})
	r.binding(PurposeMain, assistantwire.ModelBinding{Provider: "launcher.claude", Model: "claude-main"})

	beforeKb := r.row("kb")
	beforeTriage := r.row("inbox.triage")
	beforeTranslate := r.row(PurposeTranslate)
	beforeExt := r.row(extPurpose)

	// 1. Default (include_background omitted/false) with include_overrides: true skips kb and all kb-rooted overrides.
	req := assistantwire.ModelSwitchAllRequest{
		Provider:         "launcher.claude",
		Model:            "claude-new",
		IncludeOverrides: true,
		DryRun:           true,
		ExpectedRevision: r.catalog().OverridesRevision,
	}
	preview := r.switchResult(r.switchAll(req))
	if _, ok := switchChange(preview, assistantwire.ModelSwitchTargetKindDefault, "kb"); ok {
		t.Fatalf("kb changed without include_background: %+v", preview)
	}
	for _, want := range []struct {
		kind assistantwire.ModelSwitchTargetKind
		id   string
	}{
		{assistantwire.ModelSwitchTargetKindDefault, "kb"},
		{assistantwire.ModelSwitchTargetKindOverride, "inbox.triage"},
		{assistantwire.ModelSwitchTargetKindOverride, PurposeTranslate},
		{assistantwire.ModelSwitchTargetKindOverride, extPurpose},
	} {
		skip, ok := switchSkip(preview, want.kind, want.id)
		if !ok || skip.Code != assistantwire.ModelSwitchSkipCodeBackgroundKept || skip.Reason == "" {
			t.Fatalf("missing background_kept skip for %s/%s: %+v", want.kind, want.id, preview.Skipped)
		}
		if _, changed := switchChange(preview, want.kind, want.id); changed {
			t.Fatalf("%s/%s was both changed and skipped: %+v", want.kind, want.id, preview)
		}
	}
	if _, ok := switchChange(preview, assistantwire.ModelSwitchTargetKindOverride, PurposeMain); !ok {
		t.Fatalf("non-background override should still switch: %+v", preview)
	}

	// Balanced pool mode (non-tiers_only) also keeps kb and kb-rooted overrides unchanged when include_background is false.
	balPreview := r.switchResult(r.switchAll(assistantwire.ModelSwitchAllRequest{
		Provider: "launcher.claude",
		Sources: []assistantwire.ModelSwitchSourceTarget{
			{Provider: "launcher.claude", Model: "claude-new"},
			{Provider: "launcher.codex", Model: "gpt-5.4"},
		},
		IncludeOverrides: true,
		DryRun:           true,
		ExpectedRevision: r.catalog().OverridesRevision,
	}))
	if skip, ok := switchSkip(balPreview, assistantwire.ModelSwitchTargetKindDefault, "kb"); !ok || skip.Code != assistantwire.ModelSwitchSkipCodeBackgroundKept {
		t.Fatalf("balanced preview kb skip = %+v (found=%v)", skip, ok)
	}
	if skip, ok := switchSkip(balPreview, assistantwire.ModelSwitchTargetKindOverride, "inbox.triage"); !ok || skip.Code != assistantwire.ModelSwitchSkipCodeBackgroundKept {
		t.Fatalf("balanced preview inbox.triage skip = %+v (found=%v)", skip, ok)
	}

	// Apply with include_background false leaves kb and all kb-rooted rows untouched on disk.
	req.DryRun = false
	applied := r.switchResult(r.switchAll(req))
	if !applied.Applied {
		t.Fatalf("applied = %+v", applied)
	}
	r.unchanged("kb", beforeKb)
	r.unchanged("inbox.triage", beforeTriage)
	r.unchanged(PurposeTranslate, beforeTranslate)
	r.unchanged(extPurpose, beforeExt)

	// 2. Opting in with include_background: true switches kb and kb-rooted overrides and restores them on Undo.
	optIn := assistantwire.ModelSwitchAllRequest{
		Provider:          "launcher.claude",
		Model:             "claude-bg-new",
		IncludeBackground: true,
		IncludeOverrides:  true,
		DryRun:            false,
		ExpectedRevision:  r.catalog().OverridesRevision,
	}
	switched := r.switchResult(r.switchAll(optIn))
	if !switched.Applied || switched.UndoReceipt == "" {
		t.Fatalf("opt-in switch = %+v", switched)
	}
	for _, want := range []struct {
		kind assistantwire.ModelSwitchTargetKind
		id   string
	}{
		{assistantwire.ModelSwitchTargetKindDefault, "kb"},
		{assistantwire.ModelSwitchTargetKindOverride, "inbox.triage"},
		{assistantwire.ModelSwitchTargetKindOverride, PurposeTranslate},
		{assistantwire.ModelSwitchTargetKindOverride, extPurpose},
	} {
		if ch, ok := switchChange(switched, want.kind, want.id); !ok || ch.After.Model != "claude-bg-new" {
			t.Fatalf("opt-in change for %s/%s = %+v (found=%v); all=%+v", want.kind, want.id, ch, ok, switched)
		}
	}
	if b := r.row("kb").record.Binding; b.Provider != "launcher.claude" || b.Model != "claude-bg-new" {
		t.Fatalf("kb after opt-in = %+v", b)
	}
	if b := r.row("inbox.triage").record.Binding; b.Provider != "launcher.claude" || b.Model != "claude-bg-new" {
		t.Fatalf("inbox.triage after opt-in = %+v", b)
	}

	requireOverrideStatus(t, r.restore(switched.UndoReceipt), http.StatusOK, "")
	if b := r.row("kb").record.Binding; b.Provider != "legacy.ai" || b.Model != "bg-old" {
		t.Fatalf("kb after undo = %+v", b)
	}
	if b := r.row("inbox.triage").record.Binding; b.Provider != "legacy.ai" || b.Model != "triage-old" {
		t.Fatalf("inbox.triage after undo = %+v", b)
	}
	if b := r.row(PurposeTranslate).record.Binding; b.Provider != "legacy.ai" || b.Model != "translate-old" {
		t.Fatalf("translate after undo = %+v", b)
	}
	if b := r.row(extPurpose).record.Binding; b.Provider != "legacy.ai" || b.Model != "ext-old" {
		t.Fatalf("extension after undo = %+v", b)
	}
}
