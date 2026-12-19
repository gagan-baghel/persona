package models

import (
	"net/http"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

func TestTriageInheritanceUpgradePreservesSavedCalls(t *testing.T) {
	global := ai.Config{API: "responses", BaseURL: "https://global.example.invalid", APIKeyFile: "global-key", Model: "global-model", ReasoningEffort: "low"}
	for _, tc := range []struct {
		name              string
		global            ai.Config
		triage            *ai.Config
		kb, before, after assistantwire.ModelBinding
		provider, model   string
		effort            string
	}{
		{name: "fresh", provider: "legacy.kb", effort: "off"},
		{
			name: "only global AI", global: global, kb: assistantwire.ModelBinding{Model: "background-model"},
			provider: "legacy.kb", model: "background-model", effort: "low",
		},
		{
			name: "explicit legacy triage", global: global, triage: &ai.Config{Model: "old-screening", ReasoningEffort: "medium"},
			kb:       assistantwire.ModelBinding{Provider: "legacy.ai", Model: "background-model"},
			after:    assistantwire.ModelBinding{Provider: "legacy.triage", Effort: "medium"},
			provider: "legacy.triage", model: "old-screening", effort: "medium",
		},
		{
			name: "full binding", global: global,
			before:   assistantwire.ModelBinding{Provider: "legacy.ai", Model: "selected", Effort: "medium"},
			after:    assistantwire.ModelBinding{Provider: "legacy.ai", Model: "selected", Effort: "medium"},
			provider: "legacy.ai", model: "selected", effort: "medium",
		},
		{
			name: "model-only on a different connection", global: global,
			kb:       assistantwire.ModelBinding{Provider: "launcher.new-background"},
			before:   assistantwire.ModelBinding{Model: "old-model"},
			after:    assistantwire.ModelBinding{Provider: "legacy.triage", Model: "old-model", Effort: "low"},
			provider: "legacy.triage", model: "old-model", effort: "low",
		},
		{
			name: "effort-only on the same connection", global: global,
			kb:       assistantwire.ModelBinding{Model: "background-model"},
			before:   assistantwire.ModelBinding{Effort: "high"},
			after:    assistantwire.ModelBinding{Model: "global-model", Effort: "high"},
			provider: "legacy.kb", model: "global-model", effort: "high",
		},
		{
			name: "explicit connection also used by KB", global: global,
			kb:       assistantwire.ModelBinding{Provider: "legacy.ai", Model: "background-model", Effort: "high"},
			before:   assistantwire.ModelBinding{Provider: "legacy.ai"},
			after:    assistantwire.ModelBinding{Provider: "legacy.ai"},
			provider: "legacy.ai", model: "global-model", effort: "off",
		},
		{
			name: "native CLI default also used by KB", global: global,
			kb:       assistantwire.ModelBinding{Provider: "launcher.claude", Model: "explicit-cli-model", Effort: "high"},
			before:   assistantwire.ModelBinding{Provider: "launcher.claude"},
			after:    assistantwire.ModelBinding{Provider: "launcher.claude"},
			provider: "launcher.claude", effort: "off",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, host, st := modelService(t)
			ctx := t.Context()
			host.hello.Models = assistantwire.HubModels{AI: tc.global, TriageAI: tc.triage}
			if tc.kb != (assistantwire.ModelBinding{}) {
				setModel(t, s, "kb", tc.kb)
			}
			var revision int64
			if tc.before != (assistantwire.ModelBinding{}) {
				setModel(t, s, "inbox.triage", tc.before)
				revision++
			}
			if tc.before != tc.after {
				revision++
			}
			if err := s.MigrateTriageInheritance(ctx); err != nil {
				t.Fatal(err)
			}
			var migrated bool
			if ok, err := st.Setting(ctx, triageInheritanceUpgradeKey, &migrated); err != nil || !ok || !migrated {
				t.Fatalf("migration marker = %v, %v, %v", ok, migrated, err)
			}
			record, err := s.ModelRecord(ctx, "inbox.triage")
			if err != nil || record.Binding != tc.after || record.Revision != revision {
				t.Fatalf("screening record = %+v, %v, want %+v at revision %d", record, err, tc.after, revision)
			}
			b, err := s.ResolveModel(ctx, "inbox.triage")
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := s.ApiConfig(ctx, b)
			if err != nil || b.Provider != tc.provider || cfg.Model != tc.model || cfg.ReasoningEffort != tc.effort {
				t.Fatalf("screening call = %q, %q, %q, %v, want %q, %q, %q",
					b.Provider, cfg.Model, cfg.ReasoningEffort, err, tc.provider, tc.model, tc.effort)
			}
			before, puts := profileStoreSnapshot(st)
			restarted := newServiceOn(t, host, st)
			if err := restarted.MigrateTriageInheritance(ctx); err != nil {
				t.Fatal(err)
			}
			requireProfileStoreUnchanged(t, st, before, puts)
		})
	}
}

func TestTriageInheritanceUpgradeCommitsProfilesRollbacksAndMarkerTogether(t *testing.T) {
	freshDatabases(t)
	ctx := t.Context()
	url := newMigratedDatabase(t, db.ManagerSet)
	d, err := db.Open(ctx, url, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	host := newFakeHub().withMachine()
	host.ownModels = true
	host.hello.Models.AI = ai.Config{API: "responses", BaseURL: "https://global.example.invalid", APIKeyFile: "global-key", Model: "old-model", ReasoningEffort: "low"}
	s := newServiceOn(t, host, d)
	sparse := assistantwire.ModelBinding{Model: "user-model"}
	putLaunchers(t, s, apiProviderL1(t, s, "background", "messages"))
	background := assistantwire.ModelBinding{Provider: "launcher.background", Model: "background-model"}
	selected := assistantwire.ModelBinding{Provider: "legacy.triage", Model: sparse.Model, Effort: "low"}
	profiles := ModelProfiles{Revision: 7, Profiles: []ModelProfile{
		{ID: "preserved", Name: "Preserved", Purposes: map[string]assistantwire.ModelBinding{"inbox.triage": sparse}},
		{ID: "equivalent", Name: "Equivalent", Purposes: map[string]assistantwire.ModelBinding{"kb": {}, "inbox.triage": sparse}},
		{ID: "omitted", Name: "Omitted", Purposes: map[string]assistantwire.ModelBinding{"kb": background}},
		{ID: "empty", Name: "Empty", Purposes: map[string]assistantwire.ModelBinding{"inbox.triage": {}}},
	}}
	var state ModelProfileState
	state.SetRollbacks([]ModelProfileImage{
		{Purposes: map[string]assistantwire.ModelBinding{"inbox.triage": sparse}},
		{Purposes: map[string]assistantwire.ModelBinding{"kb": background}},
	})
	if err := d.PutSettings(ctx, map[string]any{
		ModelRecordKey("kb"):           ModelRecord{Revision: 5, Binding: background},
		ModelRecordKey("inbox.triage"): ModelRecord{Revision: 4, Binding: sparse},
		ModelProfilesKey:               profiles,
		ModelProfileStateKey:           state,
	}); err != nil {
		t.Fatal(err)
	}
	snapshot := func() map[string][]byte {
		t.Helper()
		rows, err := d.SettingsPrefix(ctx, "")
		if err != nil {
			t.Fatal(err)
		}
		out := map[string][]byte{}
		for key, row := range rows {
			out[key] = row
		}
		return out
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	// Fail the last write after Postgres has executed the marker, purpose and profile statements.
	if _, err := conn.Exec(ctx, `ALTER TABLE settings ADD CONSTRAINT reject_migrated_history
		CHECK (key <> 'model_profiles.state' OR value::text NOT LIKE '%legacy.triage%')`); err != nil {
		t.Fatal(err)
	}
	before := snapshot()
	if err := s.MigrateTriageInheritance(ctx); err == nil {
		t.Fatal("migration committed despite the rejected history write")
	}
	if afterFailure := snapshot(); !reflect.DeepEqual(before, afterFailure) {
		t.Fatal("a failed migration committed some of its settings")
	}
	if _, err := conn.Exec(ctx, `ALTER TABLE settings DROP CONSTRAINT reject_migrated_history`); err != nil {
		t.Fatal(err)
	}
	if err := s.MigrateTriageInheritance(ctx); err != nil {
		t.Fatal(err)
	}
	r, err := s.ModelRecord(ctx, "inbox.triage")
	if err != nil || r.Revision != 5 || r.Binding != selected {
		t.Fatalf("migrated record = %+v, %v", r, err)
	}
	got, _, err := s.ReadModelProfiles(ctx)
	profiles.Revision++
	profiles.Profiles[0].Purposes["inbox.triage"] = selected
	if err != nil || !reflect.DeepEqual(got, profiles) {
		t.Fatalf("migrated profiles = %+v, %v", got, err)
	}
	migrated, err := s.ReadModelProfileState(ctx)
	state.Rollbacks[0].Purposes["inbox.triage"] = selected
	if err != nil || !reflect.DeepEqual(migrated, state) {
		t.Fatalf("migrated rollback images = %+v, %v", migrated, err)
	}
	if res := modelRequest(s, http.MethodPatch, "inbox.triage", `{"revision":5,"provider":null,"model":null,"effort":null}`); res.Code != http.StatusOK {
		t.Fatalf("clear migrated override: %s", res.Body)
	}
	beforeRestart := snapshot()
	restarted := newServiceOn(t, host, d)
	if err := restarted.MigrateTriageInheritance(ctx); err != nil {
		t.Fatal(err)
	}
	if afterRestart := snapshot(); !reflect.DeepEqual(beforeRestart, afterRestart) {
		t.Fatal("restart changed settings after the migration had completed")
	}
	if b, err := restarted.ResolveModel(ctx, "inbox.triage"); err != nil || b.Provider != background.Provider || b.Model != background.Model {
		t.Fatalf("cleared triage did not follow KB after restart: %+v, %v", b, err)
	}
}
