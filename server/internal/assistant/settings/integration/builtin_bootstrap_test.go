//go:build !persona_core_only && !persona_without_weekly_review && !persona_without_cache_monitor && !persona_without_second_opinion && !persona_without_web_publishing && !persona_without_briefing && !persona_without_knowledge_ui && !persona_without_knowledge_history

package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/reviews"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr/storage"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

// Load just the requested programs so a test can stop between real bootstrap
// transactions without depending on the registry's iteration order.
func loadBuiltins(t *testing.T, store *db.DB, ids ...string) *extension.Registry {
	t.Helper()
	reg := extension.NewRegistry(t.TempDir(), store, nil, 0)
	reg.Bootstraps = settings.BuiltinBootstraps(reviews.WeeklyBootstrap(time.UTC))
	var called []string
	for id, bootstrap := range reg.Bootstraps {
		reg.Bootstraps[id] = func(ctx context.Context, store extension.Store, row extension.Record, check func() error) error {
			called = append(called, id)
			return bootstrap(ctx, store, row, check)
		}
	}
	for _, desc := range builtinext.StandardExtensions(moduleswitch.Set{}) {
		if !slices.Contains(ids, desc.Subcommand) {
			continue
		}
		manifest, err := extension.Parse(desc.Manifest)
		if err != nil {
			t.Fatal(err)
		}
		if err := reg.AddStandardBuiltin(manifest, desc.EnabledByDefault, nil); err != nil {
			t.Fatal(err)
		}
		reg.AllowBuiltinHandoff(manifest.ID)
	}
	if err := reg.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(called, slices.Sorted(slices.Values(ids))) {
		t.Fatalf("bootstrap order %v for %v", called, ids)
	}
	for _, id := range ids {
		p := reg.SnapshotExact(id)
		if p == nil || p.Problem != "" || !p.Record.TrustedBuiltin() {
			t.Fatalf("%s failed to install: %+v", id, p)
		}
	}
	return reg
}

func TestWeeklyBuiltinPermutations(t *testing.T) {
	ids := settings.BuiltinModuleAliases()
	count := 0
	var permute func(int)
	permute = func(i int) {
		if i < len(ids) {
			for j := i; j < len(ids); j++ {
				ids[i], ids[j] = ids[j], ids[i]
				permute(i + 1)
				ids[i], ids[j] = ids[j], ids[i]
			}
			return
		}
		count++
		t.Run(strings.Join(ids, "_"), func(t *testing.T) {
			store := moduleSettingsStore(t)
			for _, id := range ids {
				loadBuiltins(t, store, id)
			}
			rows, err := store.Extensions(t.Context())
			if err != nil || len(rows) != len(ids) {
				t.Fatalf("installed %d programs: %v", len(rows), err)
			}
			for _, row := range rows {
				want := row.ID != reviews.WeeklyID && row.ID != "cache-monitor"
				if row.Enabled != want {
					t.Errorf("%s enabled=%t, want %t", row.ID, row.Enabled, want)
				}
			}
		})
	}
	permute(0)
	if count != 720 {
		t.Fatalf("ran %d permutations", count)
	}
}

func TestWeeklyBuiltinRestart(t *testing.T) {
	ids := settings.BuiltinModuleAliases()
	slices.Sort(ids)
	const custom = `{"weekly_review":{"enabled":true,"weekday":2,"time":"14:30","call":"notify"}}`
	for _, tc := range []struct {
		name    string
		initial map[string]any
		want    bool
	}{
		{"fresh", nil, false},
		{"explicit on", map[string]any{"modules": db.ModuleSwitch{Enabled: []string{reviews.WeeklyID}}}, true},
		{"explicit off", map[string]any{"modules": db.ModuleSwitch{Disabled: []string{reviews.WeeklyID}}, "assistant": json.RawMessage(custom)}, false},
		{"old defaults", map[string]any{"extension_sandbox": json.RawMessage(`{"seeded":true}`)}, true},
		{"old schedule", map[string]any{"assistant": json.RawMessage(custom)}, true},
		{"old opt-in", map[string]any{"modules": db.ModuleSwitch{Enabled: []string{"cache-monitor"}}}, true},
		{"old opt-out", map[string]any{"modules": db.ModuleSwitch{Disabled: []string{"briefing"}}}, true},
	} {
		for cut := 0; cut <= len(ids); cut++ {
			t.Run(fmt.Sprintf("%s/after_%d", tc.name, cut), func(t *testing.T) {
				ctx := t.Context()
				first := moduleSettingsStore(t)
				for key, value := range tc.initial {
					if err := first.PutSetting(ctx, key, value); err != nil {
						t.Fatal(err)
					}
				}
				for _, id := range ids[:cut] {
					loadBuiltins(t, first, id)
				}
				first.Close()
				store, err := db.Open(ctx, os.Getenv(dbtest.Env), db.ManagerSet)
				if err != nil {
					t.Fatal(err)
				}
				defer store.Close()
				lease, err := store.TakeoverManagerWriterLease(ctx, "restart", time.Minute)
				if err != nil || lease == nil {
					t.Fatalf("restart lease: %v", err)
				}
				store.SetWriterLease(lease)
				weekly := loadBuiltins(t, store, ids...).SnapshotExact(reviews.WeeklyID).Record
				if weekly.Enabled != tc.want {
					t.Errorf("weekly enabled=%t, want %t", weekly.Enabled, tc.want)
				}
				if tc.initial["assistant"] != nil {
					var state storage.State
					if err := store.QueryRow(ctx, "SELECT state FROM extension_storage_spaces WHERE plugin=$1", reviews.WeeklyID).Scan(&state); err != nil {
						t.Fatal(err)
					}
					raw, err := state.ReadArchive(weekly.Granted.Storage, "settings", nil)
					var schedule assistantwire.WeeklyReviewSettings
					if err != nil || json.Unmarshal(raw, &schedule) != nil || !schedule.Enabled || schedule.Weekday != 2 || schedule.Time != "14:30" {
						t.Fatalf("lost custom schedule: %s, %v", raw, err)
					}
				}
			})
		}
	}
}

func TestWeeklyBuiltinRetry(t *testing.T) {
	for _, tc := range []struct {
		name     string
		oldBuild bool
		after    map[string]any
		want     bool
	}{
		{"interrupted before origin receipts", true, nil, false},
		{"host seeded sandbox after registry load", false, map[string]any{"extension_sandbox": json.RawMessage(`{"seeded":true}`)}, false},
		{"enabled after first bootstrap", false, map[string]any{"modules": db.ModuleSwitch{Enabled: []string{reviews.WeeklyID}, Disabled: []string{"briefing"}}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			store := moduleSettingsStore(t)
			loadBuiltins(t, store, "briefing")
			if tc.oldBuild {
				// The previous build committed the retirement and its receipt alone.
				var origin bool
				if ok, err := store.TakeSetting(ctx, db.BuiltinPriorManagerKey, &origin); err != nil || !ok {
					t.Fatalf("recreate previous build: %v, %v", ok, err)
				}
			}
			for key, value := range tc.after {
				if err := store.PutSetting(ctx, key, value); err != nil {
					t.Fatal(err)
				}
			}
			ids := settings.BuiltinModuleAliases()
			reg := loadBuiltins(t, store, ids...)
			if got := reg.SnapshotExact(reviews.WeeklyID).Record.Enabled; got != tc.want {
				t.Fatalf("weekly enabled=%t, want %t", got, tc.want)
			}
			if err := reg.SetEnabled(ctx, reviews.WeeklyID, !tc.want, "test"); err != nil {
				t.Fatal(err)
			}
			if loadBuiltins(t, store, ids...).SnapshotExact(reviews.WeeklyID).Record.Enabled == tc.want {
				t.Fatal("bootstrap overwrote a post-migration choice")
			}
		})
	}
}
