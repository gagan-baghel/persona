package models

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestModelProfileCreateCapturesCodexDevUltra(t *testing.T) {
	s, f, st := modelServiceL3(t)
	ctx := context.Background()
	f.launcherList = []proto.Launcher{{Name: "codex", Agent: "codex"}}
	f.zshrc = map[string][]proto.Launcher{"server": {{Name: "codex", Agent: "codex", Source: "zshrc"}}}
	f.answerNode(assistantwire.DeviceLaunchersModels, func(_ string, _ json.RawMessage) (any, error) {
		return proto.LauncherModels{Agent: "codex", Models: []proto.AgentModel{{
			ID: "test-model", Default: true, Efforts: []string{"minimal", "high", "ultra"}, DefaultEffort: "ultra",
		}}}, nil
	})
	record := ModelRecord{Revision: 1, Binding: assistantwire.ModelBinding{Provider: "launcher.codex", Model: "test-model"}}
	if err := st.PutSetting(ctx, ModelRecordKey("agent.new"), record); err != nil {
		t.Fatal(err)
	}
	if r := request(s, http.MethodGet, "/api/v1/model-config/providers/launcher.codex/models", ""); r.Code != http.StatusOK {
		t.Fatalf("load launcher models: %d %s", r.Code, r.Body.String())
	}
	r := request(s, http.MethodPut, "/api/v1/model-profiles/coding", `{"revision":0,"name":"Coding","capture":true,"pin_resolved":true}`)
	if r.Code != http.StatusOK {
		t.Fatalf("create a profile with Codex dev at ultra: %d %s", r.Code, r.Body.String())
	}
	v := profilesOf(t, s)
	dev := v.Profiles[0].Tiers["dev"]
	if dev.Launcher != "codex" || dev.Model != "test-model" || dev.Effort != "ultra" {
		t.Fatalf("captured dev preset: %+v", dev)
	}
	if got, err := s.ModelRecord(ctx, "agent.new"); err != nil || got != record || v.Active != "" {
		t.Fatalf("capture changed the live model or active profile: %+v, %v, active %q", got, err, v.Active)
	}
}

func TestModelProfileSaveUsesLauncherEffortVocabulary(t *testing.T) {
	for _, tc := range []struct {
		name, launcher, effort string
		status                 int
	}{
		{"built-in Codex ultra", "codex", "ultra", http.StatusOK},
		{"managed Codex minimal", "custom", "minimal", http.StatusOK},
		{"managed Codex ultra", "custom", "ultra", http.StatusOK},
		{"discovered Codex minimal", "shell-wrapper", "minimal", http.StatusOK},
		{"managed Claude ultra", "claude-wrapper", "ultra", http.StatusBadRequest},
		{"managed Claude minimal", "claude-wrapper", "minimal", http.StatusBadRequest},
		{"unknown Codex-like alias", "codex-unknown", "ultra", http.StatusBadRequest},
		{"arbitrary Codex effort", "custom", "extreme", http.StatusBadRequest},
	} {
		fields := map[string]string{
			"purpose":   `"purposes":{"agent.new":{"provider":"launcher.%s","effort":%q}}`,
			"candidate": `"tiers":{"dev":{"candidates":[{"launcher":"claude","effort":"high"},{"launcher":%q,"effort":%q}]}}`,
		}
		if tc.launcher == "custom" || tc.launcher == "claude-wrapper" {
			fields["override"] = `"launchers":{%q:{"effort":%q}}`
		}
		for field, format := range fields {
			t.Run(tc.name+"/"+field, func(t *testing.T) {
				s, f, _ := modelServiceL3(t)
				f.zshrc = map[string][]proto.Launcher{"server": {{Name: "shell-wrapper", Agent: "codex", Source: "zshrc"}}}
				putLaunchers(t, s,
					StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "custom", Agent: "codex"}},
					StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "claude-wrapper", Agent: "claude"}},
				)
				body := `{"revision":0,"name":"Coding",` + fmt.Sprintf(format, tc.launcher, tc.effort) + `}`
				res := request(s, http.MethodPut, "/api/v1/model-profiles/coding", body)
				if res.Code != tc.status {
					t.Fatalf("save: got %d, want %d: %s", res.Code, tc.status, res.Body.String())
				}
				if tc.status == http.StatusBadRequest {
					if !strings.Contains(res.Body.String(), tc.effort) {
						t.Fatalf("expected effort validation error: %s", res.Body.String())
					}
					return
				}
				p := profilesOf(t, s).Profiles[0]
				var effort string
				switch field {
				case "purpose":
					effort = p.Purposes["agent.new"].Effort
				case "candidate":
					effort = p.Tiers["dev"].List()[1].Effort
				case "override":
					effort = *p.Launchers[tc.launcher].Effort
				}
				if effort != tc.effort {
					t.Fatalf("saved effort = %q, want %q", effort, tc.effort)
				}
			})
		}
	}
}

func TestUnconfiguredModelProfileFailureDoesNotWrite(t *testing.T) {
	s, _, st := modelServiceL3(t)
	before, puts := profileStoreSnapshot(st)
	if _, err := s.ApplyModelProfile(context.Background(), "missing", ProfileActor{}); !errors.Is(err, ErrModelProfileNotFound) {
		t.Fatal(err)
	}
	requireProfileStoreUnchanged(t, st, before, puts)
	if _, err := s.SaveModelProfile(context.Background(), nil, "bad", ProfileActor{}, func(p *ModelProfile, _ bool) error { return nil }); err == nil {
		t.Fatal("invalid profile was accepted")
	}
	requireProfileStoreUnchanged(t, st, before, puts)
}

func TestModelProfileCaptureDirectAPIAndUnrelatedLaunchers(t *testing.T) {
	s, _, _ := modelServiceL3(t)
	ctx := context.Background()
	putLaunchers(t, s,
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Kind: "api", Name: "direct", Model: "test-direct", BaseURL: "https://example.invalid", Effort: "high"}},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "unused", Model: "test-unused"}})
	if err := s.SaveModel(ctx, "kb", ModelRecord{Binding: assistantwire.ModelBinding{Provider: "launcher.direct"}}); err != nil {
		t.Fatal(err)
	}
	_, launchers, _, err := s.CaptureModels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(launchers) != 1 || launchers["direct"].Model == nil || *launchers["direct"].Model != "test-direct" ||
		launchers["direct"].Effort != nil || launchers["direct"].SmallModel != nil {
		t.Fatalf("capture included unsupported API or unrelated launcher fields: %+v", launchers)
	}
}

func TestModelProfileCaptureDoesNotTurnMissingAliasesIntoClears(t *testing.T) {
	s, _, store := modelServiceL3(t)
	ctx := t.Context()
	launcher := StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "work", Model: "vendor/main", SonnetModel: "vendor/standard"}}
	putLaunchers(t, s, launcher)
	if err := s.SaveModel(ctx, "agent.new", ModelRecord{Binding: assistantwire.ModelBinding{Provider: "launcher.work"}}); err != nil {
		t.Fatal(err)
	}
	_, launchers, _, err := s.CaptureModels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	modelList := launchers["work"]
	if modelList.SonnetModel == nil || *modelList.SonnetModel != "vendor/standard" || modelList.OpusModel != nil ||
		modelList.HaikuModel != nil || modelList.FableModel != nil || modelList.SubagentModel != nil {
		t.Fatal("capture did not distinguish configured aliases from missing aliases")
	}
	storeProfiles(t, store, ModelProfile{ID: "captured", Name: "Captured", Launchers: launchers})
	launcher.OpusModel = "vendor/strong"
	launcher.HaikuModel = "vendor/fast"
	launcher.FableModel = "vendor/fable"
	launcher.SubagentModel = "vendor/helper"
	putLaunchers(t, s, launcher)
	if _, err := s.ApplyModelProfile(ctx, "captured", ProfileActor{Kind: "hub"}); err != nil {
		t.Fatal(err)
	}
	got := s.StoredLaunchers(ctx)[0]
	if got.SonnetModel != "vendor/standard" || got.OpusModel != "vendor/strong" || got.HaikuModel != "vendor/fast" ||
		got.FableModel != "vendor/fable" || got.SubagentModel != "vendor/helper" {
		t.Fatalf("profile switch erased aliases set after capture: %+v", got)
	}
}

func TestModelProfileSwitchAllowsMessagesEffort(t *testing.T) {
	for _, tc := range []struct{ name, api, effort string }{
		{name: "messages", api: "messages", effort: "low"},
		{name: "legacy empty protocol", api: "", effort: "off"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, st := modelServiceL3(t)
			key, err := s.SealKey("test-key")
			if err != nil {
				t.Fatal(err)
			}
			putLaunchers(t, s, StoredLauncher{
				ManagedLauncher: proto.ManagedLauncher{Kind: "api", Name: "direct", API: tc.api, Model: "test-direct", BaseURL: "https://example.invalid"},
				KeySealed:       key,
			})
			storeProfiles(t, st, ModelProfile{ID: "selected", Name: "Selected", Purposes: map[string]assistantwire.ModelBinding{
				"inbox.triage": {Provider: "launcher.direct", Effort: tc.effort},
			}})
			if _, err := s.ApplyModelProfile(context.Background(), "selected", ProfileActor{}); err != nil {
				t.Fatalf("switch Messages profile: %v", err)
			}
			b, err := s.ResolveModel(context.Background(), "inbox.triage")
			if err != nil || b.Provider != "launcher.direct" || b.Effort != tc.effort {
				t.Fatalf("profile effort did not survive: %+v, %v", b, err)
			}
		})
	}
}

func TestModelProfileEmptyTranslationUsesProspectiveHaiku(t *testing.T) {
	s, _, st := modelServiceL3(t)
	ctx := context.Background()
	key, err := s.SealKey("translation-test-key")
	if err != nil {
		t.Fatal(err)
	}
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{
		Name: "screening", API: "messages", BaseURL: "https://example.invalid", Model: "claude-sonnet-5-5",
		HaikuModel: "live-haiku", Effort: "high",
	}, KeySealed: key})
	setModel(t, s, "inbox.triage", assistantwire.ModelBinding{Provider: "launcher.screening"})
	storeProfiles(t, st, ModelProfile{ID: "economy", Name: "Economy",
		Purposes:  map[string]assistantwire.ModelBinding{"translate": {}},
		Launchers: map[string]LauncherModels{"screening": {HaikuModel: ProfileValue("profile-haiku")}},
	})
	if live, err := s.ResolveModel(ctx, "translate"); err != nil || live.Model != "live-haiku" || live.Effort != "off" {
		t.Fatalf("live translation = %+v, %v", live, err)
	}
	preview := managedProfileM8(t, s, "economy").PurposesResolved["translate"]
	if preview.Provider != "launcher.screening" || preview.Model != "profile-haiku" || preview.Effort != "off" {
		t.Errorf("translation preview = %+v, want profile-haiku with effort off", preview)
	}
	if _, err := s.ApplyModelProfile(ctx, "economy", ProfileActor{}); err != nil {
		t.Fatal(err)
	}
	want := assistantwire.ModelBinding{Provider: preview.Provider, Model: preview.Model, Effort: preview.Effort}
	if got, err := s.ResolveModel(ctx, "translate"); err != nil || got != want {
		t.Errorf("applied translation = %+v, %v; preview was %+v", got, err, want)
	}
	if got := purposeOf(t, s, "translate").EffectiveResolved; !reflect.DeepEqual(got, &preview) {
		t.Errorf("applied translation detail = %+v, preview was %+v", got, preview)
	}
}

func TestModelProfileUnrelatedDefaultsStayIntact(t *testing.T) {
	s, f, st := modelServiceL3(t)
	ctx := context.Background()
	f.hello.Models.AI = ai.Config{API: "responses", BaseURL: "https://example.invalid", APIKey: "test-key", Model: "test-default"}
	for id, b := range map[string]assistantwire.ModelBinding{
		"assistant":      {Provider: "launcher.claude", Model: "test-current-sol", ConfigDir: AssistantConfigDirLegacy},
		"agent.new":      {Provider: "launcher.claude", Model: "test-new-sol"},
		"agent.delegate": {Model: "test-delegate"},
	} {
		if err := st.PutSetting(ctx, ModelRecordKey(id), ModelRecord{Revision: 9, Binding: b}); err != nil {
			t.Fatal(err)
		}
	}
	storeProfiles(t, st, ModelProfile{ID: "selected", Name: "Selected", Purposes: map[string]assistantwire.ModelBinding{"kb": {Model: "test-kb"}}})
	before, _ := profileStoreSnapshot(st)
	for _, rollback := range []bool{false, true} {
		var err error
		if rollback {
			_, err = s.RollbackModelProfile(ctx, ProfileActor{})
		} else {
			_, err = s.ApplyModelProfile(ctx, "selected", ProfileActor{})
		}
		if err != nil {
			t.Fatal(err)
		}
		after, _ := profileStoreSnapshot(st)
		for _, id := range []string{"assistant", "agent.new", "agent.delegate"} {
			if string(before[ModelRecordKey(id)]) != string(after[ModelRecordKey(id)]) {
				t.Fatalf("partial profile reset %s's default", id)
			}
		}
	}
}

func TestModelProfileCannotClearTriageWhilePluginsNeedIt(t *testing.T) {
	s, _, st := modelServiceL3(t)
	ctx := context.Background()
	needTriageL3(s, []string{"Test inbox plugin"})
	if err := st.PutSetting(ctx, ModelRecordKey("inbox.triage"), ModelRecord{Binding: assistantwire.ModelBinding{Provider: "launcher.current", Model: "test-current"}}); err != nil {
		t.Fatal(err)
	}
	storeProfiles(t, st, ModelProfile{ID: "selected", Name: "Selected", Purposes: map[string]assistantwire.ModelBinding{"inbox.triage": {}}})
	before, puts := profileStoreSnapshot(st)
	if _, err := s.ApplyModelProfile(ctx, "selected", ProfileActor{}); err == nil || !strings.Contains(err.Error(), "Test inbox plugin") {
		t.Fatalf("triage safety check was bypassed: %v", err)
	}
	requireProfileStoreUnchanged(t, st, before, puts)
}

// recordReadStore counts the reads of each category's record (modelRecordKey) on top of the root's memStore.
type recordReadStore struct {
	*memStoreL3
	mu    sync.Mutex
	reads map[string]int // category id -> reads
}

func (st *recordReadStore) Setting(ctx context.Context, key string, out any) (bool, error) {
	if i := slices.IndexFunc(ModelCategoryIDs, func(id string) bool { return ModelRecordKey(id) == key }); i >= 0 {
		st.mu.Lock()
		st.reads[ModelCategoryIDs[i]]++
		st.mu.Unlock()
	}
	return st.memStoreL3.Setting(ctx, key, out)
}

// takeReads is the reads counted since the last call, by category id.
func (st *recordReadStore) takeReads() map[string]int {
	st.mu.Lock()
	defer st.mu.Unlock()
	reads := st.reads
	st.reads = map[string]int{}
	return reads
}

// countRecordReads makes s read its settings through a recordReadStore on st.
func countRecordReads(s *Component, st *platformtest.MemStore) *recordReadStore {
	counter := &recordReadStore{memStoreL3: &memStoreL3{st}, reads: map[string]int{}}
	s.host.(*serviceHost).SetStore(counter)
	return counter
}

// storeManyProfiles stores a record for every category and n profiles that each name every category: the even ones
// as the records are (the main chat's profile for new conversations aside), the odd ones with other kb and
// agent.delegate choices. It returns the Changes each profile's view shows.
func storeManyProfiles(tb testing.TB, st *platformtest.MemStore, n int) [][]string {
	tb.Helper()
	ctx := context.Background()
	records := map[string]assistantwire.ModelBinding{
		"assistant":      {Provider: "launcher.current", Model: "test-chat", ConfigDir: AssistantConfigDirLegacy},
		"agent.new":      {Provider: "launcher.current", Model: "test-agents"},
		"kb":             {Model: "test-kb"},
		"inbox.triage":   {Effort: "high"},
		"agent.delegate": {Model: "test-delegate"},
		"translate":      {Model: "test-translation"},
	}
	for id, b := range records {
		if err := st.PutSetting(ctx, ModelRecordKey(id), ModelRecord{Revision: 2, Binding: b}); err != nil {
			tb.Fatal(err)
		}
	}
	profiles, want := make([]ModelProfile, n), make([][]string, n)
	for i := range profiles {
		purposes := maps.Clone(records)
		purposes["assistant"] = assistantwire.ModelBinding{Provider: "launcher.current", Model: "test-chat"}
		want[i] = []string{}
		if i%2 == 1 {
			purposes["kb"], purposes["agent.delegate"] = assistantwire.ModelBinding{Model: "test-kb-other"}, assistantwire.ModelBinding{}
			want[i] = []string{"kb", "agent.delegate"}
		}
		profiles[i] = ModelProfile{ID: fmt.Sprintf("profile-%d", i), Name: fmt.Sprintf("Profile %d", i), Purposes: purposes}
	}
	if err := st.PutSetting(ctx, ModelProfilesKey, ModelProfiles{Revision: 1, Profiles: profiles}); err != nil {
		tb.Fatal(err)
	}
	return want
}

// The view compares every profile with the configuration, but reads each category's record once, not once per
// profile (P x 5 point reads under models.mu before).
func TestModelProfilesViewReadsEachRecordOnce(t *testing.T) {
	for _, n := range []int{2, 4, 8} {
		t.Run(fmt.Sprintf("%d profiles", n), func(t *testing.T) {
			s, _, st := modelServiceL3(t)
			want := storeManyProfiles(t, st, n)
			counter := countRecordReads(s, st)
			v := profilesOf(t, s)
			if reads := counter.takeReads(); len(reads) != len(ModelCategoryIDs) || slices.ContainsFunc(ModelCategoryIDs, func(id string) bool { return reads[id] != 1 }) {
				t.Fatalf("record reads = %v, want each of %v once", reads, ModelCategoryIDs)
			}
			if len(v.Profiles) != n {
				t.Fatalf("profiles = %d, want %d", len(v.Profiles), n)
			}
			for i, p := range v.Profiles {
				if !reflect.DeepEqual(p.Changes, want[i]) {
					t.Fatalf("%s changes = %v, want %v", p.ID, p.Changes, want[i])
				}
			}
		})
	}

	// A category no profile names is not read.
	s, _, st := modelServiceL3(t)
	storeProfiles(t, st, ModelProfile{ID: "one", Name: "One", Purposes: map[string]assistantwire.ModelBinding{"kb": {Model: "test-kb"}}},
		ModelProfile{ID: "two", Name: "Two", Purposes: map[string]assistantwire.ModelBinding{"kb": {}, "assistant": {Model: "test-chat"}}})
	counter := countRecordReads(s, st)
	v := profilesOf(t, s)
	if reads := counter.takeReads(); !maps.Equal(reads, map[string]int{"assistant": 1, "kb": 1}) {
		t.Fatalf("record reads = %v, want assistant and kb once", reads)
	}
	if !reflect.DeepEqual(v.Profiles[0].Changes, []string{"kb"}) || !reflect.DeepEqual(v.Profiles[1].Changes, []string{"assistant"}) {
		t.Fatalf("changes = %v, %v", v.Profiles[0].Changes, v.Profiles[1].Changes)
	}

	// Capture shares read-through settings across model purpose and role resolution.
	s, _, st = modelServiceL3(t)
	counter = countRecordReads(s, st)
	capture := map[string]int{"assistant": 1, "agent.new": 1, "kb": 1, "inbox.triage": 1, "agent.delegate": 1, "translate": 1}
	if _, _, _, err := s.CaptureModels(context.Background()); err != nil {
		t.Fatal(err)
	}
	if reads := counter.takeReads(); !maps.Equal(reads, capture) {
		t.Fatalf("capture record reads = %v, want %v", reads, capture)
	}
	if v := profilesOf(t, s); len(v.Profiles) != 0 {
		t.Fatalf("unconfigured view: %+v", v.Profiles)
	}
	if reads := counter.takeReads(); len(reads) != 0 {
		t.Fatalf("empty profile view read live model records: %v", reads)
	}
}

// BenchmarkModelProfilesView is GET /api/v1/model-profiles' view on memStore with P stored profiles that each name
// every category; record-reads/op is the category record reads it makes.
func BenchmarkModelProfilesView(b *testing.B) {
	for _, n := range []int{2, 4, 8} {
		b.Run(fmt.Sprintf("profiles=%d", n), func(b *testing.B) {
			st := &platformtest.MemStore{}
			storeManyProfiles(b, st, n)
			s := newComponentOn(b, newFakeHub(), &memStoreL3{st})
			counter := countRecordReads(s, st)
			ctx := context.Background()
			b.ReportAllocs()
			for b.Loop() {
				if _, err := s.ModelProfilesView(ctx); err != nil {
					b.Fatal(err)
				}
			}
			reads := 0
			for _, r := range counter.takeReads() {
				reads += r
			}
			b.ReportMetric(float64(reads)/float64(b.N), "record-reads/op")
		})
	}
}

func TestModelProfileRoundTripRollbackPreservesPreSwitchConfig(t *testing.T) {
	t.Run("identical stale templates A->B->A step-by-step rollback", func(t *testing.T) {
		s, _, st := modelServiceL3(t)
		ctx := context.Background()
		key, err := s.SealKey("test-key")
		if err != nil {
			t.Fatal(err)
		}
		putLaunchers(t, s, StoredLauncher{
			ManagedLauncher: proto.ManagedLauncher{Name: "gw", API: "messages", Model: "test-default", BaseURL: "https://example.invalid"},
			KeySealed:       key,
		})
		// Store legacy templates with explicit empty bindings, as installed hubs did in #14060.
		purposes, launchers, tiers, err := s.CaptureModels(ctx)
		if err != nil {
			t.Fatal(err)
		}
		storeProfiles(t, st, ModelProfile{ID: "performance", Name: "Performance", Purposes: purposes, Launchers: launchers, Tiers: tiers},
			ModelProfile{ID: "economy", Name: "Economy", Purposes: purposes, Launchers: launchers, Tiers: tiers})
		if err := st.PutSetting(ctx, ModelProfileStateKey, ModelProfileState{Active: "performance"}); err != nil {
			t.Fatal(err)
		}
		// User customizes five live categories without updating the stale templates.
		live0 := map[string]assistantwire.ModelBinding{
			"assistant":      {Provider: "launcher.gw", Model: "live-chat"},
			"agent.new":      {Provider: "launcher.gw", Model: "live-agents"},
			"kb":             {Provider: "launcher.gw", Model: "live-kb"},
			"inbox.triage":   {Provider: "launcher.gw", Model: "live-triage", Effort: "off"},
			"agent.delegate": {Provider: "launcher.gw", Model: "live-delegate"},
		}
		for id, b := range live0 {
			if err := st.PutSetting(ctx, ModelRecordKey(id), ModelRecord{Revision: 3, Binding: b}); err != nil {
				t.Fatal(err)
			}
		}

		// Quick round-trip switch: performance -> economy -> performance overwrites all 5 purposes with empty bindings.
		if r := request(s, http.MethodPost, "/api/v1/model-profiles/economy/apply", ""); r.Code != http.StatusOK {
			t.Fatalf("apply economy: %d %s", r.Code, r.Body.String())
		}
		if r := request(s, http.MethodPost, "/api/v1/model-profiles/performance/apply", ""); r.Code != http.StatusOK {
			t.Fatalf("apply performance: %d %s", r.Code, r.Body.String())
		}
		for id := range live0 {
			if got, err := s.ModelRecord(ctx, id); err != nil || got.Binding != (assistantwire.ModelBinding{}) {
				t.Fatalf("expected stale template to clear %s, got %+v (%v)", id, got, err)
			}
		}

		v := profilesOf(t, s)
		if v.Active != "performance" || len(v.Rollbacks) != 2 || v.Rollback == nil {
			t.Fatalf("expected 2 rollback points after A->B->A: %+v", v)
		}
		if v.Rollbacks[0].To != "economy" || len(v.Rollbacks[0].Changes) != 0 ||
			v.Rollbacks[1].To != "performance" || !slices.Equal(v.Rollbacks[1].Changes, []string{"agent.delegate", "agent.new", "assistant", "inbox.triage", "kb"}) {
			t.Fatalf("unexpected rollback previews: %+v", v.Rollbacks)
		}

		// Step-by-step rollback through the existing body-less endpoint restores economy, then original live0.
		if r := request(s, http.MethodPost, "/api/v1/model-profiles/rollback", ""); r.Code != http.StatusOK {
			t.Fatalf("first rollback: %d %s", r.Code, r.Body.String())
		}
		v = profilesOf(t, s)
		if v.Active != "economy" || len(v.Rollbacks) != 1 || v.Rollback == nil || v.Rollback.To != "performance" || len(v.Rollback.Changes) != 5 {
			t.Fatalf("after first rollback: %+v", v)
		}
		if r := request(s, http.MethodPost, "/api/v1/model-profiles/rollback", ""); r.Code != http.StatusOK {
			t.Fatalf("second rollback: %d %s", r.Code, r.Body.String())
		}
		v = profilesOf(t, s)
		if v.Active != "performance" || v.Rollback == nil || !v.Rollback.Redo {
			t.Fatalf("after second rollback: %+v", v)
		}
		for id, want := range live0 {
			if got, err := s.ModelRecord(ctx, id); err != nil || got.Binding != want {
				t.Fatalf("pre-switch %s not restored: got %+v, want %+v (%v)", id, got, want, err)
			}
		}
	})

	t.Run("distinct templates direct jump composes purposes and launcher fields", func(t *testing.T) {
		s, _, st := modelServiceL3(t)
		ctx := context.Background()
		key, err := s.SealKey("test-key")
		if err != nil {
			t.Fatal(err)
		}
		putLaunchers(t, s, StoredLauncher{
			ManagedLauncher: proto.ManagedLauncher{Name: "gw", API: "messages", Model: "live-gw", SmallModel: "live-small", BaseURL: "https://example.invalid"},
			KeySealed:       key,
		})
		live0 := map[string]assistantwire.ModelBinding{
			"assistant": {Provider: "launcher.gw", Model: "live-chat"},
			"agent.new": {Provider: "launcher.gw", Model: "live-agent"},
			"kb":        {Provider: "launcher.gw", Model: "live-kb"},
		}
		for id, b := range live0 {
			if err := st.PutSetting(ctx, ModelRecordKey(id), ModelRecord{Revision: 2, Binding: b}); err != nil {
				t.Fatal(err)
			}
		}
		storeProfiles(t, st,
			ModelProfile{
				ID: "performance", Name: "Performance",
				Purposes:  map[string]assistantwire.ModelBinding{"assistant": {Provider: "launcher.gw", Model: "perf-chat"}, "agent.new": {Provider: "launcher.gw", Model: "perf-agent"}},
				Launchers: map[string]LauncherModels{"gw": {SmallModel: ProfileValue("perf-small")}},
			},
			ModelProfile{
				ID: "economy", Name: "Economy",
				Purposes:  map[string]assistantwire.ModelBinding{"assistant": {Provider: "launcher.gw", Model: "econ-chat"}, "kb": {Provider: "launcher.gw", Model: "econ-kb"}},
				Launchers: map[string]LauncherModels{"gw": {Model: ProfileValue("econ-gw")}},
			},
		)
		if err := st.PutSetting(ctx, ModelProfileStateKey, ModelProfileState{Active: "performance"}); err != nil {
			t.Fatal(err)
		}

		// performance (live0) -> economy -> performance (stale perf) touches overlapping and disjoint fields.
		if _, err := s.ApplyModelProfile(ctx, "economy", ProfileActor{Kind: "hub"}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ApplyModelProfile(ctx, "performance", ProfileActor{Kind: "hub"}); err != nil {
			t.Fatal(err)
		}
		v := profilesOf(t, s)
		if len(v.Rollbacks) != 2 {
			t.Fatalf("rollbacks = %+v, want 2", v.Rollbacks)
		}
		oldest := v.Rollbacks[1]
		wantChanges := []string{"agent.new", "assistant", "kb", "gw.model", "gw.small_model"}
		if oldest.To != "performance" || !slices.Equal(oldest.Changes, wantChanges) {
			t.Fatalf("composed rollback preview = %+v, want To=performance Changes=%v", oldest, wantChanges)
		}

		// Jump directly to the pre-round-trip point with an extra unknown optional field from a newer client.
		body := fmt.Sprintf(`{"id":%q,"future_client_hint":"v2"}`, oldest.ID)
		if r := request(s, http.MethodPost, "/api/v1/model-profiles/rollback", body); r.Code != http.StatusOK {
			t.Fatalf("direct rollback: %d %s", r.Code, r.Body.String())
		}
		for id, want := range live0 {
			if got, err := s.ModelRecord(ctx, id); err != nil || got.Binding != want {
				t.Fatalf("direct rollback %s = %+v, want %+v (%v)", id, got, want, err)
			}
		}
		gw := s.StoredLaunchers(ctx)[0]
		if gw.Model != "live-gw" || gw.SmallModel != "live-small" {
			t.Fatalf("direct rollback launcher = %+v, want live-gw/live-small", gw.ManagedLauncher)
		}
		// A second rollback redoes back to the post-switch state cleanly.
		if _, err := s.RollbackModelProfile(ctx, ProfileActor{Kind: "hub"}); err != nil {
			t.Fatal(err)
		}
		if got, _ := s.ModelRecord(ctx, "assistant"); got.Binding.Model != "perf-chat" {
			t.Fatalf("redo assistant = %+v, want perf-chat", got)
		}
		if got, _ := s.ModelRecord(ctx, "kb"); got.Binding.Model != "econ-kb" {
			t.Fatalf("redo kb = %+v, want econ-kb", got)
		}
	})

	t.Run("new forward switch clears redo entry", func(t *testing.T) {
		s, _, st := modelServiceL3(t)
		ctx := context.Background()
		putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw", Model: "live-model"}})
		storeProfiles(t, st,
			ModelProfile{ID: "economy", Name: "Economy", Launchers: map[string]LauncherModels{"gw": {Model: ProfileValue("econ-model")}}},
			ModelProfile{ID: "budget", Name: "Budget", Launchers: map[string]LauncherModels{"gw": {Model: ProfileValue("budget-model")}}},
		)
		if _, err := s.ApplyModelProfile(ctx, "economy", ProfileActor{Kind: "hub"}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.RollbackModelProfile(ctx, ProfileActor{Kind: "hub"}); err != nil {
			t.Fatal(err)
		}
		if v := profilesOf(t, s); v.Rollback == nil || !v.Rollback.Redo {
			t.Fatalf("expected redo entry after rolling back only switch: %+v", v)
		}
		if _, err := s.ApplyModelProfile(ctx, "budget", ProfileActor{Kind: "hub"}); err != nil {
			t.Fatal(err)
		}
		v := profilesOf(t, s)
		if len(v.Rollbacks) != 1 || v.Rollbacks[0].Redo || v.Rollbacks[0].To != "" {
			t.Fatalf("expected forward switch to replace redo branch: %+v", v.Rollbacks)
		}
		if _, err := s.RollbackModelProfile(ctx, ProfileActor{Kind: "hub"}); err != nil {
			t.Fatal(err)
		}
		if got := s.StoredLaunchers(ctx)[0].Model; got != "live-model" {
			t.Fatalf("rollback after forward switch restored %q, want live-model", got)
		}
	})

	t.Run("legacy Previous-only storage and unknown rollback id", func(t *testing.T) {
		s, _, st := modelServiceL3(t)
		ctx := context.Background()
		putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw", Model: "after"}})
		if err := st.PutSetting(ctx, ModelProfileStateKey, ModelProfileState{
			Active: "economy",
			Previous: &ModelProfileImage{
				Profile:   "performance",
				At:        time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC),
				Launchers: map[string]LauncherModels{"gw": {Model: ProfileValue("before")}},
			},
		}); err != nil {
			t.Fatal(err)
		}
		v := profilesOf(t, s)
		if v.Rollback == nil || v.Rollback.ID != LegacyRollbackID || len(v.Rollbacks) != 1 || v.Rollbacks[0].To != "performance" {
			t.Fatalf("legacy Previous view: %+v", v)
		}
		before, puts := profileStoreSnapshot(st)
		if r := request(s, http.MethodPost, "/api/v1/model-profiles/rollback", `{"id":"missing"}`); r.Code != http.StatusConflict {
			t.Fatalf("unknown rollback id: %d %s", r.Code, r.Body.String())
		}
		requireProfileStoreUnchanged(t, st, before, puts)
		if r := request(s, http.MethodPost, "/api/v1/model-profiles/rollback", `{"id":"previous"}`); r.Code != http.StatusOK {
			t.Fatalf("legacy rollback id: %d %s", r.Code, r.Body.String())
		}
		if got := s.StoredLaunchers(ctx)[0].Model; got != "before" {
			t.Fatalf("legacy rollback model = %q, want before", got)
		}
	})
}

func TestModelProfileRollbackHistoryBounded(t *testing.T) {
	s, _, st := modelServiceL3(t)
	ctx := context.Background()
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw", Model: "m-0"}})
	profiles := make([]ModelProfile, 0, MaxProfileRollbacks+4)
	for i := 1; i <= MaxProfileRollbacks+4; i++ {
		profiles = append(profiles, ModelProfile{
			ID:        fmt.Sprintf("p%d", i),
			Name:      fmt.Sprintf("Profile %d", i),
			Launchers: map[string]LauncherModels{"gw": {Model: ProfileValue(fmt.Sprintf("m-%d", i))}},
		})
	}
	storeProfiles(t, st, profiles...)
	var droppedID string
	for i := 1; i <= MaxProfileRollbacks+4; i++ {
		if _, err := s.ApplyModelProfile(ctx, fmt.Sprintf("p%d", i), ProfileActor{Kind: "hub"}); err != nil {
			t.Fatalf("switch %d: %v", i, err)
		}
		if i == 1 {
			droppedID = profilesOf(t, s).Rollbacks[0].ID
		}
	}
	state, err := s.ReadModelProfileState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Rollbacks) != MaxProfileRollbacks {
		t.Fatalf("stored rollbacks = %d, want %d", len(state.Rollbacks), MaxProfileRollbacks)
	}
	if state.Previous == nil || state.Previous.ID != state.Rollbacks[MaxProfileRollbacks-1].ID {
		t.Fatalf("Previous out of sync with top rollback: prev=%+v top=%+v", state.Previous, state.Rollbacks[MaxProfileRollbacks-1])
	}
	v := profilesOf(t, s)
	if len(v.Rollbacks) != MaxProfileRollbacks || v.Rollback == nil || v.Rollback.ID != v.Rollbacks[0].ID {
		t.Fatalf("view rollbacks = %d, want %d", len(v.Rollbacks), MaxProfileRollbacks)
	}
	// Evicted rollback ID is rejected cleanly with 409.
	if r := request(s, http.MethodPost, "/api/v1/model-profiles/rollback", fmt.Sprintf(`{"id":%q}`, droppedID)); r.Code != http.StatusConflict {
		t.Fatalf("evicted rollback id %q: %d %s", droppedID, r.Code, r.Body.String())
	}
	// Unwinding all maxProfileRollbacks steps reaches m-4 (the state before switch 5).
	for step := MaxProfileRollbacks + 3; step >= 4; step-- {
		if _, err := s.RollbackModelProfile(ctx, ProfileActor{Kind: "hub"}); err != nil {
			t.Fatalf("rollback to m-%d: %v", step, err)
		}
		if got := s.StoredLaunchers(ctx)[0].Model; got != fmt.Sprintf("m-%d", step) {
			t.Fatalf("after rollback got %q, want m-%d", got, step)
		}
	}
}

func TestPresetHostProfileRoundTrip(t *testing.T) {
	s, _, _ := modelServiceL3(t)
	for _, tc := range []struct {
		name, fields, want string
		status             int
	}{
		{name: "set", fields: `,"host":" herdr "`, want: "herdr", status: http.StatusOK},
		{name: "omit", want: "herdr", status: http.StatusOK},
		{name: "invalid", fields: `,"host":"tmux"`, want: "herdr", status: http.StatusBadRequest},
		{name: "clear", fields: `,"host":""`, status: http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := fmt.Sprintf(`{"revision":%d,"name":"Host preset","tiers":{"agy-work":{"launcher":"agy"%s}}}`, profilesOf(t, s).Revision, tc.fields)
			res := request(s, http.MethodPut, "/api/v1/model-profiles/host-preset", body)
			if res.Code != tc.status {
				t.Fatalf("PUT = %d %s, want %d", res.Code, res.Body, tc.status)
			}
			ps, _ := storedTiersL3(t, s)
			tier, ok := tierOfL3(ps, "host-preset", "agy-work")
			if !ok || tier.StartHost() != tc.want {
				t.Fatalf("stored tier = %+v, want host %q", tier, tc.want)
			}
		})
	}
}

func TestModelProfileLegacyModelOnlyBindingMigration(t *testing.T) {
	t.Run("model-only roots normalize and background children follow their prospective connection", func(t *testing.T) {
		s, _, st := modelServiceL3(t)
		ctx := context.Background()
		key, err := s.SealKey("test-key")
		if err != nil {
			t.Fatal(err)
		}
		putLaunchers(t, s,
			StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw", API: "messages", Model: "gw-default", BaseURL: "https://gw.example.invalid"}, KeySealed: key},
			StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Kind: "api", Name: "api-default", API: "messages", Model: "api-model", BaseURL: "https://api.example.invalid"}, KeySealed: key},
			StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Kind: "api", Name: "triage-gw", API: "messages", Model: "triage-model", BaseURL: "https://triage.example.invalid"}, KeySealed: key},
		)
		setSettings(t, s, func(p *rootSettings) { p.Launcher = "gw" })

		// Live assistant already has the explicit provider+model; live inbox.triage points to api-default.
		if err := st.PutSetting(ctx, ModelRecordKey("assistant"), ModelRecord{Revision: 1, Binding: assistantwire.ModelBinding{Provider: "launcher.gw", Model: "chat-model"}}); err != nil {
			t.Fatal(err)
		}
		if err := st.PutSetting(ctx, ModelRecordKey("inbox.triage"), ModelRecord{Revision: 1, Binding: assistantwire.ModelBinding{Provider: "launcher.api-default", Model: "old-triage"}}); err != nil {
			t.Fatal(err)
		}

		// Stored legacy profile carries model-only bindings (no provider), an empty "follow default" binding, and an effort-only binding.
		storeProfiles(t, st,
			ModelProfile{
				ID: "legacy", Name: "Legacy",
				Purposes: map[string]assistantwire.ModelBinding{
					"assistant":      {Model: "chat-model"},                             // resolves to launcher.gw (matches live!)
					"agent.new":      {Model: "agent-model"},                            // resolves to launcher.claude
					"kb":             {Model: "kb-model"},                               // resolves to launcher.api-default
					"inbox.triage":   {Provider: "launcher.triage-gw", Model: "fast-m"}, // explicit provider in profile
					"agent.delegate": {Model: "delegate-model"},                         // must follow profile's inbox.triage (launcher.triage-gw), not live!
					"translate":      {Model: "translate-model"},                        // must follow profile's inbox.triage (launcher.triage-gw)
				},
			},
			ModelProfile{
				ID: "preserve", Name: "Preserve",
				Purposes: map[string]assistantwire.ModelBinding{
					"assistant":    {},               // empty = follow default, must stay empty
					"inbox.triage": {Effort: "high"}, // effort-only, must stay inherited
				},
			},
		)

		// 1. Read/display normalizes legacy model-only bindings without writing to storage or reporting phantom drift.
		before, puts := profileStoreSnapshot(st)
		v := profilesOf(t, s)
		requireProfileStoreUnchanged(t, st, before, puts)

		legacyView := v.Profiles[0]
		wantPurposes := map[string]assistantwire.ModelBinding{
			"assistant":      {Provider: "launcher.gw", Model: "chat-model"},
			"agent.new":      {Provider: "launcher.claude", Model: "agent-model"},
			"kb":             {Provider: "launcher.api-default", Model: "kb-model"},
			"inbox.triage":   {Provider: "launcher.triage-gw", Model: "fast-m"},
			"agent.delegate": {Model: "delegate-model"},
			"translate":      {Model: "translate-model"},
		}
		if !reflect.DeepEqual(legacyView.Purposes, wantPurposes) {
			t.Fatalf("normalized display purposes = %+v, want %+v", legacyView.Purposes, wantPurposes)
		}
		// assistant matches live {Provider: "launcher.gw", Model: "chat-model"}, so no phantom drift on assistant.
		if slices.Contains(legacyView.Changes, "assistant") {
			t.Fatalf("phantom drift reported on matching legacy assistant binding: %v", legacyView.Changes)
		}
		// Empty and effort-only bindings are preserved untouched.
		preserveView := v.Profiles[1]
		if preserveView.Purposes["assistant"] != (assistantwire.ModelBinding{}) || preserveView.Purposes["inbox.triage"] != (assistantwire.ModelBinding{Effort: "high"}) {
			t.Fatalf("non-model-only bindings mutated: %+v", preserveView.Purposes)
		}

		// 2. Apply preserves the sparse child writes and keeps the explicit assistant binding.
		if _, err := s.ApplyModelProfile(ctx, "legacy", ProfileActor{Kind: "hub"}); err != nil {
			t.Fatalf("apply legacy: %v", err)
		}
		for id, want := range wantPurposes {
			if got, err := s.ModelRecord(ctx, id); err != nil || got.Binding != want {
				t.Fatalf("applied %s = %+v, want %+v (%v)", id, got, want, err)
			}
		}

		// 3. PUT normalizes the legacy root while retaining a sparse dependent binding.
		putBody := fmt.Sprintf(`{"revision":%d,"name":"Migrated","purposes":{"assistant":{"model":"saved-chat"},"agent.delegate":{"model":"saved-del"}}}`, profilesOf(t, s).Revision)
		if r := request(s, http.MethodPut, "/api/v1/model-profiles/migrated", putBody); r.Code != http.StatusOK {
			t.Fatalf("PUT migrated: %d %s", r.Code, r.Body.String())
		}
		storedProfiles, _, err := s.ReadModelProfiles(ctx)
		if err != nil {
			t.Fatal(err)
		}
		mi := slices.IndexFunc(storedProfiles.Profiles, func(p ModelProfile) bool { return p.ID == "migrated" })
		if mi < 0 || storedProfiles.Profiles[mi].Purposes["assistant"] != (assistantwire.ModelBinding{Provider: "launcher.gw", Model: "saved-chat"}) ||
			storedProfiles.Profiles[mi].Purposes["agent.delegate"] != (assistantwire.ModelBinding{Model: "saved-del"}) {
			t.Fatalf("persisted migrated profile = %+v", storedProfiles.Profiles[mi])
		}

		// 4. capture: true migrates live legacy model-only records into explicit providers.
		if err := st.PutSetting(ctx, ModelRecordKey("kb"), ModelRecord{Revision: 5, Binding: assistantwire.ModelBinding{Model: "live-legacy-kb"}}); err != nil {
			t.Fatal(err)
		}
		captureBody := fmt.Sprintf(`{"revision":%d,"name":"Migrated","capture":true}`, profilesOf(t, s).Revision)
		if r := request(s, http.MethodPut, "/api/v1/model-profiles/migrated", captureBody); r.Code != http.StatusOK {
			t.Fatalf("capture migrated: %d %s", r.Code, r.Body.String())
		}
		storedProfiles, _, err = s.ReadModelProfiles(ctx)
		if err != nil {
			t.Fatal(err)
		}
		mi = slices.IndexFunc(storedProfiles.Profiles, func(p ModelProfile) bool { return p.ID == "migrated" })
		if storedProfiles.Profiles[mi].Purposes["kb"] != (assistantwire.ModelBinding{Provider: "launcher.api-default", Model: "live-legacy-kb"}) {
			t.Fatalf("captured legacy live kb = %+v", storedProfiles.Profiles[mi].Purposes["kb"])
		}
	})

	t.Run("unconfigured API baseline preserves model without inventing ghost legacy provider", func(t *testing.T) {
		s, _, st := modelServiceL3(t)
		storeProfiles(t, st, ModelProfile{
			ID: "no-api", Name: "No API",
			Purposes: map[string]assistantwire.ModelBinding{"kb": {Model: "custom-kb-model"}},
		})
		v := profilesOf(t, s)
		if got := v.Profiles[0].Purposes["kb"]; got != (assistantwire.ModelBinding{Model: "custom-kb-model"}) {
			t.Fatalf("unconfigured API binding = %+v, want Provider empty and Model preserved", got)
		}
	})
}

func TestModelProfileOrchestratorBuiltInClaudeAndMultiAgy(t *testing.T) {
	s, _, _ := modelServiceL3(t)
	putLaunchers(t, s,
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Kind: "launcher", Name: "agy-work", Agent: "agy", BaseURL: "https://agy.example.invalid"}},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Kind: "api", Name: "api-provider", API: "messages", Model: "api-default", BaseURL: "https://api.example.invalid"}},
	)

	// Unmanaged built-in claude purpose rejects orchestrator with 400.
	badPurpose := request(s, http.MethodPut, "/api/v1/model-profiles/bad-purpose",
		`{"revision":0,"name":"Bad Purpose","purposes":{"agent.new":{"provider":"launcher.claude","model":"gemini-pro-orchestrator-neon","orchestrator":{"planner":"gemini-4-neon-xhigh"}}}}`)
	if badPurpose.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on launcher.claude purpose orchestrator, got %d %s", badPurpose.Code, badPurpose.Body.String())
	}

	// API provider rejects orchestrator with 400 (never 500).
	badAPI := request(s, http.MethodPut, "/api/v1/model-profiles/bad-api",
		`{"revision":0,"name":"Bad API","purposes":{"kb":{"provider":"launcher.api-provider","model":"gemini-pro-orchestrator-neon","orchestrator":{"planner":"gemini-4-neon-xhigh"}}}}`)
	if badAPI.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on API provider purpose orchestrator, got %d %s", badAPI.Code, badAPI.Body.String())
	}

	// Recursive orchestrator role rejects with 400 (never 500).
	badRecursive := request(s, http.MethodPut, "/api/v1/model-profiles/bad-rec",
		`{"revision":0,"name":"Bad Rec","purposes":{"agent.new":{"provider":"launcher.agy-work","model":"gemini-pro-orchestrator-neon","orchestrator":{"planner":"gemini-pro-orchestrator-neon"}}}}`)
	if badRecursive.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on recursive orchestrator planner, got %d %s", badRecursive.Code, badRecursive.Body.String())
	}

	// Unmanaged built-in claude tier rejects orchestrator with 400.
	badTier := request(s, http.MethodPut, "/api/v1/model-profiles/bad-tier",
		`{"revision":0,"name":"Bad Tier","tiers":{"dev":{"launcher":"claude","model":"gemini-pro-orchestrator-neon","description":"Dev","orchestrator":{"planner":"gemini-4-neon-xhigh"}}}}`)
	if badTier.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on claude tier orchestrator, got %d %s", badTier.Code, badTier.Body.String())
	}

	// Custom-named managed agy wrapper passes for both purpose and tier.
	okProfile := request(s, http.MethodPut, "/api/v1/model-profiles/good-orch",
		`{"revision":0,"name":"Good Orch","purposes":{"agent.new":{"provider":"launcher.agy-work","model":"gemini-pro-orchestrator-neon","orchestrator":{"planner":"gemini-4-neon-xhigh"}}},"tiers":{"orch":{"launcher":"agy-work","model":"gemini-pro-orchestrator-neon","description":"Orch","orchestrator":{"executor":"gemini-4-hydrogen-medium"}}}}`)
	if okProfile.Code != http.StatusOK {
		t.Fatalf("expected 200 on custom agy-work profile, got %d %s", okProfile.Code, okProfile.Body.String())
	}
}

func TestStoredSeededProfileStaysActive(t *testing.T) {
	s, _, store := modelServiceL3(t)
	ctx := context.Background()
	putTierProfilesL3(t, s, "performance", nil, map[string]ModelTier{"strong": {Launcher: "claude", Model: "test-model"}})
	at := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	by := ProfileActor{Kind: "system"}
	state := ModelProfileState{Active: "performance", At: at, By: by,
		Previous: &ModelProfileImage{Profile: "economy", At: at},
		Events:   []ModelProfileEvent{{Action: "seed", To: "performance", At: at, By: by}}}
	if err := store.PutSetting(ctx, ModelProfileStateKey, state); err != nil {
		t.Fatal(err)
	}
	before, puts := profileStoreSnapshot(store)
	v := profilesOf(t, s)
	if v.Revision != 1 || len(v.Profiles) != 2 || v.Active != "performance" || v.At == nil || !v.At.Equal(at) ||
		v.By == nil || *v.By != by || len(v.Events) != 1 || v.Events[0].Action != "seed" ||
		v.Rollback == nil || v.Rollback.To != "economy" {
		t.Fatalf("stored profiles and state: %+v", v)
	}
	tier, err := s.PickTierCandidate(ctx, "strong", TierFacts{})
	if err != nil || tier.Name != "core" || tier.Tier.Model != "test-model" {
		t.Fatalf("legacy tier alias: %+v %v", tier, err)
	}
	requireProfileStoreUnchanged(t, store, before, puts)
}
