package health

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/modules/health/intaketest"
)

type importWaterHub struct {
	*fakeHub
	*intaketest.Water
}

type importMemoryStore struct{ intakeTestStore }

func (m *importMemoryStore) HealthIntakeImport(ctx context.Context, rows []assistantwire.HealthIntakeRow) (int, error) {
	n := 0
	for _, r := range rows {
		_, added, err := m.HealthIntakeAdd(ctx, r)
		if err != nil {
			return 0, err
		}
		if added {
			n++
		}
	}
	return n, nil
}
func (m *importMemoryStore) HealthIntakeFinishWaterImport(ctx context.Context, settings, reminder, receipt any) error {
	for _, v := range []struct {
		key   string
		value any
	}{{healthIntakeKey, settings}, {waterReminderKey, reminder}, {waterImportKey, receipt}} {
		if err := m.PutSetting(ctx, v.key, v.value); err != nil {
			return err
		}
	}
	return nil
}

func waterService(t *testing.T, water *intaketest.Water) (*Service, *importMemoryStore) {
	t.Helper()
	store := &importMemoryStore{}
	h := &importWaterHub{newFakeHub(), water}
	return newService(Options{Hub: h, Store: func() Store { return store }, Logf: testLogf(t)}), store
}

func importHarness(t *testing.T) (*Service, *intaketest.Water, *importMemoryStore) {
	t.Helper()
	water := intaketest.NewWater(t, "testdata")
	s, st := waterService(t, water)
	return s, water, st
}

func doWaterImport(t *testing.T, s *Service, status int) waterImportResult {
	t.Helper()
	w := intakeHTTP(s, "POST", "/api/v1/assistant/health/intake/import", "", "full")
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
func importSetting(t *testing.T, s *Service, key string) string {
	t.Helper()
	var raw json.RawMessage
	_, err := s.store().Setting(context.Background(), key, &raw)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestHealthWaterImport(t *testing.T) {
	intaketest.CheckWaterImport(t, "testdata", func(t *testing.T, w *intaketest.Water) (http.Handler, intaketest.Store) {
		return waterService(t, w)
	})
}

func TestHealthWaterImportSettingsReadFailureWritesNothing(t *testing.T) {
	s, h, st := importHarness(t)
	st.failKey(healthIntakeKey, errors.New("synthetic settings failure"))
	doWaterImport(t, s, 503)
	rows, err := st.HealthIntakeChanges(context.Background(), 0, 100)
	if err != nil || len(rows) != 0 || !h.Extension.Enabled {
		t.Fatalf("settings read error mutated state: rows=%+v err=%v enabled=%v", rows, err, h.Extension.Enabled)
	}
	if got := importSetting(t, s, waterImportKey); got != "" {
		t.Fatalf("settings read error wrote receipt: %s", got)
	}
}

func TestHealthWaterImportValidation(t *testing.T) {
	for _, raw := range []string{`null`, `[]`, `{}`, `{"records":[{"id":"d1","at":"bad","ml":250}]}`, `{"records":[{"id":"d1","at":"2025-01-01T00:00:00Z","ml":0}]}`, `{"records":[{"id":"","at":"2025-01-01T00:00:00Z","ml":250}]}`, `{"pending":{"attempts":4}}`, `{"seen":{"n":"bad"}}`, `{"pending":{"notice":{"title":42}}}`} {
		v := &assistantwire.WaterExtension{StorageKey: "water", State: json.RawMessage(raw)}
		_, _, err := readLegacyWater(v)
		if (err == nil) != (raw == `{}`) {
			t.Errorf("validation %s: %v", raw, err)
		}
	}
	a := &assistantwire.WaterExtension{StorageKey: "water", State: json.RawMessage(`{"records":[{"id":"d1","at":"2025-01-01T00:00:00.123456789Z","ml":250}]}`)}
	b := *a
	b.State = json.RawMessage(`{"records":[{"id":"d1","at":"2025-01-01T09:00:00.123456789+09:00","ml":250}]}`)
	ar, _, _ := readLegacyWater(a)
	br, _, _ := readLegacyWater(&b)
	if ar[0].ID != br[0].ID {
		t.Fatal("same UTC instant got different ids")
	}
	b.StorageKey = "previous-water"
	br, _, _ = readLegacyWater(&b)
	if ar[0].ID == br[0].ID {
		t.Fatal("storage keys collided")
	}
}

func TestHealthWaterImportPendingAndCredentials(t *testing.T) {
	s, h, _ := importHarness(t)
	for _, tc := range []struct {
		installed, on, receipt bool
		pending                string
	}{{false, false, false, ""}, {true, true, false, "pending"}, {true, false, false, "pending"}, {true, false, true, ""}, {true, true, true, "pending"}} {
		t.Run(strings.Join([]string{stringBool(tc.installed), stringBool(tc.on), stringBool(tc.receipt)}, "_"), func(t *testing.T) {
			if tc.installed {
				h.Extension = &assistantwire.WaterExtension{Enabled: tc.on}
			} else {
				h.Extension = nil
			}
			if tc.receipt {
				if err := s.store().PutSetting(context.Background(), waterImportKey, waterImportReceipt{At: time.Now()}); err != nil {
					t.Fatal(err)
				}
			}
			w := intakeHTTP(s, "GET", "/api/v1/assistant/health/intake", "", "full")
			var v map[string]any
			json.Unmarshal(w.Body.Bytes(), &v)
			got, _ := v["water_extension"].(string)
			if w.Code != 200 || got != tc.pending {
				t.Fatalf("pending: %d %s", w.Code, w.Body)
			}
			if tc.pending == "" {
				if _, found := v["water_extension"]; found {
					t.Fatal("empty flag must be omitted")
				}
			}
		})
	}
	for _, role := range []string{"answer", "extension", "read"} {
		w := intakeHTTP(s, "POST", "/api/v1/assistant/health/intake/import", "", role)
		if w.Code != 403 {
			t.Fatalf("%s allowed: %d", role, w.Code)
		}
	}
	h.ReadError = errors.New("synthetic read error")
	if w := intakeHTTP(s, "GET", "/api/v1/assistant/health/intake", "", "full"); w.Code != 503 {
		t.Fatal("read error hidden")
	}
}
func stringBool(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}

// Invalid metadata and a corrupt second read cannot publish settings or a receipt.
func TestHealthWaterImportReadAndConfigFailures(t *testing.T) {
	for _, mode := range []string{"bad_config", "second_read", "changed_extension", "changed_config", "missing"} {
		t.Run(mode, func(t *testing.T) {
			s, h, _ := importHarness(t)
			want := 400
			switch mode {
			case "bad_config":
				h.Extension.Config = json.RawMessage(`{"goal_ml":1}`)
			case "second_read":
				h.BeforeStop = func() { h.Extension.State = json.RawMessage(`bad`) }
			case "changed_extension":
				h.BeforeStop = func() { h.Extension.StorageKey = "replacement" }
				want = 409
			case "changed_config":
				h.BeforeStop = func() { h.Extension.Config = json.RawMessage(`{"goal_ml":2500}`) }
				want = 409
			case "missing":
				h.Extension = nil
				want = 404
			}
			doWaterImport(t, s, want)
			if got := importSetting(t, s, waterImportKey); got != "" {
				t.Fatal("failure wrote receipt")
			}
			c, err := s.healthIntakeSettings(context.Background())
			if err != nil || !reflect.DeepEqual(c, defaultHealthIntakeSettings()) {
				t.Fatalf("settings changed: %+v %v", c, err)
			}
		})
	}
}

var _ waterExtensions = (*importWaterHub)(nil)
