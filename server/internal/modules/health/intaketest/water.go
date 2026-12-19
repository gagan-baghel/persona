// Package intaketest runs the same Health intake checks against the module's
// in-memory store and the manager's PostgreSQL store.
//
//persona:layer testkit
package intaketest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Store is the part of Health storage the import checks inspect.
type Store interface {
	Setting(context.Context, string, any) (bool, error)
	PutSetting(context.Context, string, any) error
	HealthIntakeChanges(context.Context, int64, int) ([]assistantwire.HealthIntakeRow, error)
	HealthIntakeUndo(context.Context, string) (*assistantwire.HealthIntakeRow, bool, error)
}

func request(s http.Handler, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set(assistantwire.RoleHeader, "full")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

// Water stands in for the legacy extension and can record the final drink at exactly the switch boundary.
type Water struct {
	Extension  *assistantwire.WaterExtension
	BeforeStop func()
	failStop   bool
	ReadError  error
}

func (h *Water) WaterExtension(context.Context, bool) (*assistantwire.WaterExtension, error) {
	if h.Extension == nil || h.ReadError != nil {
		return nil, h.ReadError
	}
	v := *h.Extension
	return &v, nil
}

func (h *Water) DisableWaterExtension(w http.ResponseWriter, _ *http.Request, _ string) bool {
	if h.failStop {
		http.Error(w, `{"error":"synthetic switch failure"}`, 409)
		return false
	}
	if h.BeforeStop != nil {
		h.BeforeStop()
	}
	h.Extension.Enabled = false
	return true
}

func importFixture(t *testing.T, dir, name string) json.RawMessage {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// NewWater loads the legacy water fixture from the Health test data directory.
func NewWater(t *testing.T, dir string) *Water {
	t.Helper()
	return &Water{Extension: &assistantwire.WaterExtension{StorageKey: "water", Version: "0.4.0", Enabled: true,
		Config: json.RawMessage(`{"goal_ml":2400,"interval_minutes":90}`), State: importFixture(t, dir, "water-import.json")}}
}

const (
	healthIntakeKey  = "health.intake"
	waterReminderKey = "health.intake.water_reminder"
	waterImportKey   = "health.intake.water_import"
)

type waterSettings struct {
	Water struct {
		Goal     int    `json:"goal_ml"`
		Cup      int    `json:"cup_ml"`
		Remind   bool   `json:"remind"`
		Start    string `json:"start"`
		End      string `json:"end"`
		Interval int    `json:"interval_minutes"`
		Weekends bool   `json:"weekends"`
		Stop     bool   `json:"stop_when_done"`
	} `json:"water"`
	Protein struct {
		Goal int `json:"goal_g"`
	} `json:"protein"`
}

type waterImportResult struct {
	Imported          int
	ExtensionDisabled bool `json:"extension_disabled"`
	Settings          waterSettings
}

func importSetting(t *testing.T, d Store, key string) string {
	t.Helper()
	var raw json.RawMessage
	if _, err := d.Setting(t.Context(), key, &raw); err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func doWaterImport(t *testing.T, s http.Handler, status int) waterImportResult {
	t.Helper()
	w := request(s, "POST", "/api/v1/assistant/health/intake/import", "")
	if w.Code != status {
		t.Fatalf("import = %d %s, want %d", w.Code, w.Body, status)
	}
	var out waterImportResult
	if status == 200 {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// CheckWaterImport gives each scenario its own extension, service and store.
func CheckWaterImport(t *testing.T, dir string, setup func(*testing.T, *Water) (http.Handler, Store)) {
	importHarness := func(t *testing.T) (http.Handler, *Water, Store) {
		t.Helper()
		h := NewWater(t, dir)
		s, st := setup(t, h)
		return s, h, st
	}
	t.Run("repeated_ids_history_retry_and_undo", func(t *testing.T) {
		s, h, st := importHarness(t)
		first := doWaterImport(t, s, 200)
		if first.Imported != 3 || !first.ExtensionDisabled || h.Extension.Enabled || first.Settings.Water.Goal != 2400 || first.Settings.Water.Interval != 90 || !first.Settings.Water.Remind || first.Settings.Protein.Goal != 60 {
			t.Fatalf("result: %+v", first)
		}
		rows, err := st.HealthIntakeChanges(t.Context(), 0, 100)
		if err != nil || len(rows) != 3 || rows[0].ID == rows[1].ID {
			t.Fatalf("all history: %+v %v", rows, err)
		}
		if rows[1].At.Sub(rows[0].At) < 400*24*time.Hour {
			t.Fatal("fixture does not span 400 days")
		}
		var receipt struct {
			At      time.Time
			Records int
			Version string
		}
		if ok, err := st.Setting(t.Context(), waterImportKey, &receipt); err != nil || !ok || receipt.Records != 3 || receipt.Version != "0.4.0" || receipt.At.IsZero() {
			t.Fatalf("receipt: %+v %v", receipt, err)
		}
		var reminder struct{ Last, Snooze time.Time }
		if ok, err := st.Setting(t.Context(), waterReminderKey, &reminder); err != nil || !ok || reminder.Last.Format(time.RFC3339) != "2025-03-27T11:00:00Z" || reminder.Snooze.Format(time.RFC3339) != "2025-03-27T11:30:00Z" {
			t.Fatalf("timing: %+v %v", reminder, err)
		}
		second := doWaterImport(t, s, 200)
		if second.Imported != 0 || second.Settings != first.Settings {
			t.Fatalf("retry: %+v", second)
		}
		if _, _, err := st.HealthIntakeUndo(t.Context(), rows[0].ID); err != nil {
			t.Fatal(err)
		}
		h.Extension.Enabled = true
		if got := doWaterImport(t, s, 200); got.Imported != 0 {
			t.Fatal(got)
		}
		all, err := st.HealthIntakeChanges(t.Context(), 0, 100)
		if err != nil || len(all) != 3 {
			t.Fatalf("changes: %+v %v", all, err)
		}
		deleted := 0
		for _, row := range all {
			if row.DeletedAt != nil {
				deleted++
			}
		}
		if deleted != 1 {
			t.Fatal("undone record revived")
		}
	})
	t.Run("corrupt_file_writes_nothing", func(t *testing.T) {
		s, h, st := importHarness(t)
		h.Extension.State = importFixture(t, dir, "water-import-corrupt.json")
		doWaterImport(t, s, 400)
		rows, err := st.HealthIntakeChanges(t.Context(), 0, 100)
		if err != nil || len(rows) != 0 || !h.Extension.Enabled {
			t.Fatalf("corrupt import mutated state: %+v %v", rows, err)
		}
		for _, key := range []string{healthIntakeKey, waterReminderKey, waterImportKey} {
			if importSetting(t, st, key) != "" {
				t.Fatalf("wrote %s", key)
			}
		}
	})
	t.Run("switch_failure_preserves_settings_and_timing", func(t *testing.T) {
		s, h, st := importHarness(t)
		c := json.RawMessage(`{"water":{"remind":true,"interval_minutes":45}}`)
		r := map[string]any{"last": time.Now().Add(-time.Hour).UTC(), "snooze": time.Now().Add(time.Hour).UTC(), "reason": "held"}
		if err := st.PutSetting(t.Context(), healthIntakeKey, c); err != nil {
			t.Fatal(err)
		}
		if err := st.PutSetting(t.Context(), waterReminderKey, r); err != nil {
			t.Fatal(err)
		}
		beforeC, beforeR := importSetting(t, st, healthIntakeKey), importSetting(t, st, waterReminderKey)
		h.failStop = true
		doWaterImport(t, s, 409)
		if !h.Extension.Enabled || importSetting(t, st, healthIntakeKey) != beforeC || importSetting(t, st, waterReminderKey) != beforeR || importSetting(t, st, waterImportKey) != "" {
			t.Fatal("failed switch changed settings/reminders/receipt")
		}
		rows, err := st.HealthIntakeChanges(t.Context(), 0, 100)
		if err != nil || len(rows) != 3 {
			t.Fatalf("first transaction: %+v %v", rows, err)
		}
		h.failStop = false
		if out := doWaterImport(t, s, 200); out.Imported != 0 {
			t.Fatal("retry duplicated records")
		}
	})
	for _, mode := range []string{"extension_off", "reminder_off", "untouched"} {
		t.Run(mode, func(t *testing.T) {
			s, h, _ := importHarness(t)
			if mode == "extension_off" {
				h.Extension.Enabled = false
			}
			if mode == "reminder_off" {
				h.Extension.Config = json.RawMessage(`{"remind":false}`)
			}
			if mode == "untouched" {
				h.Extension.Config = nil
			}
			out := doWaterImport(t, s, 200)
			if out.Settings.Water.Remind != (mode == "untouched") {
				t.Fatalf("reminder migrated incorrectly: %+v", out)
			}
		})
	}
	t.Run("final_drink_is_imported_after_stop", func(t *testing.T) {
		s, h, st := importHarness(t)
		// Append using JSON rather than changing any real extension data.
		h.BeforeStop = func() {
			var v map[string]any
			if err := json.Unmarshal(h.Extension.State, &v); err != nil {
				t.Fatal(err)
			}
			v["records"] = append(v["records"].([]any), map[string]any{"id": "d3", "at": "2025-03-27T12:00:00Z", "ml": 175})
			b, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			h.Extension.State = b
		}
		if out := doWaterImport(t, s, 200); out.Imported != 4 {
			t.Fatalf("late drink missing: %+v", out)
		}
		rows, err := st.HealthIntakeChanges(t.Context(), 0, 100)
		if err != nil || len(rows) != 4 {
			t.Fatalf("rows: %+v %v", rows, err)
		}
	})

	t.Run("preserves_saved_protein_goal", func(t *testing.T) {
		s, h, st := importHarness(t)
		var settings waterSettings
		water := &settings.Water
		water.Goal, water.Cup, water.Interval = 2000, 250, 60
		water.Start, water.End, water.Weekends, water.Stop = "09:00", "21:00", true, true
		for _, goal := range []int{135, 150} {
			settings.Protein.Goal = goal
			if err := st.PutSetting(t.Context(), healthIntakeKey, settings); err != nil {
				t.Fatal(err)
			}
			h.Extension.Enabled = true
			got := doWaterImport(t, s, 200)
			if got.Settings.Water.Goal != 2400 || got.Settings.Protein.Goal != goal {
				t.Fatalf("import clobbered protein goal: %+v", got)
			}
			settings = waterSettings{}
			if ok, err := st.Setting(t.Context(), healthIntakeKey, &settings); err != nil || !ok || settings.Protein.Goal != goal || settings.Water.Goal != 2400 {
				t.Fatalf("stored settings: %+v %v", settings, err)
			}
		}
	})
}
