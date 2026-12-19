package hub

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/managerconf"
)

// switchStore is settingsStore (settings_store_test.go: the settings table in memory) with a switch to make a write
// fail, which is how the audit-required rule is tested.
type switchStore struct {
	*settingsStore
	fail error
}

func newSwitchStore() *switchStore {
	return &switchStore{settingsStore: &settingsStore{vals: map[string][]byte{}}}
}

func (s *switchStore) PutSetting(ctx context.Context, key string, v any) error {
	if s.fail != nil {
		return s.fail
	}
	return s.settingsStore.PutSetting(ctx, key, v)
}

func (s *switchStore) keys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.vals))
	for k := range s.vals {
		out = append(out, k)
	}
	return out
}

// fleetAutonomyMux is the switch's route for a test hub (a Hub holds no mux of its own for a unit test).
var fleetAutonomyMux struct {
	mu sync.Mutex
	m  *http.ServeMux
}

// fleetAutonomyHub is a test hub whose manager.json is a file the test owns, with the switch's route on it.
func fleetAutonomyHub(t *testing.T) (*Hub, *switchStore, string) {
	t.Helper()
	h := newTestHub(t)
	h.cfg.Assistant = AssistantProfile{Mode: AssistantModeChild} // the hub starts the built-in manager (its file is local)
	st := newSwitchStore()
	h.store = st
	file := filepath.Join(h.cfg.dir, "managers", "assistant", "manager.json")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	// Another key nobody knows, and a section of the manager's: both must survive the switch's write.
	if err := os.WriteFile(file, []byte(`{"id":"assistant","token":"bus","assistant":{"owner":"A","machine":"box"},"kb":{"text_days":30}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	h.fleetAutonomyRoutes(mux)
	fleetAutonomyMux.mu.Lock()
	fleetAutonomyMux.m = mux
	fleetAutonomyMux.mu.Unlock()
	return h, st, file
}

// serveSetting runs the switch's route as a request of p's role carries it, and returns the recorder.
func serveSetting(t *testing.T, h *Hub, p principal, method, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, "/api/v1/settings/fleet-autonomy", nil)
	} else {
		r = httptest.NewRequest(method, "/api/v1/settings/fleet-autonomy", strings.NewReader(body))
	}
	r = r.WithContext(context.WithValue(r.Context(), principalKey{}, p))
	w := httptest.NewRecorder()
	fleetAutonomyMux.mu.Lock()
	mux := fleetAutonomyMux.m
	fleetAutonomyMux.mu.Unlock()
	mux.ServeHTTP(w, r)
	return w
}

var ownerDevice = principal{ID: "dev_1", Name: "Phone", Role: roleFull, Kind: "web", registeredDevice: true}

// TestFleetAutonomyOwnerOnlyRoute is the switch's whole guard: only the owner's own signed-in device reads or writes
// it; the hub token, a pairing code, an extension, a scoped, a read-only and an answer-only credential are refused,
// and a refused request changes nothing.
func TestFleetAutonomyOwnerOnlyRoute(t *testing.T) {
	h, st, file := fleetAutonomyHub(t)
	before, _ := os.ReadFile(file)
	for _, tc := range []struct {
		name string
		p    principal
	}{
		{"the hub token", principal{Role: roleFull}},
		{"a pairing code", principal{ID: "pair_1", Role: roleFull, PairHash: "h", registeredDevice: true}},
		{"an extension", principal{ID: "ext_1", Role: roleExtension, Extension: "ext"}},
		{"a scoped device", principal{ID: "dev_2", Role: roleScoped, registeredDevice: true}},
		{"a read-only credential", principal{ID: "dev_3", Role: roleReadOnly, registeredDevice: true}},
		{"an answer-only credential", principal{ID: "dev_4", Role: roleAnswer, registeredDevice: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if w := serveSetting(t, h, tc.p, http.MethodGet, ""); w.Code != http.StatusForbidden {
				t.Fatalf("GET by %s = %d, want 403: %s", tc.name, w.Code, w.Body)
			}
			if w := serveSetting(t, h, tc.p, http.MethodPut, `{"enabled":true}`); w.Code != http.StatusForbidden {
				t.Fatalf("PUT by %s = %d, want 403: %s", tc.name, w.Code, w.Body)
			}
		})
	}
	after, _ := os.ReadFile(file)
	if string(before) != string(after) {
		t.Fatalf("a refused request changed the file:\n%s\n%s", before, after)
	}
	if keys := st.keys(); len(keys) != 0 {
		t.Fatalf("a refused request recorded an audit entry: %v", keys)
	}
}

// TestFleetAutonomySwitchReadsAndWritesTheManagerFile: the owner's device sets it, the file keeps every other key,
// the audit records before/after and who switched it, and GET reads both back.
func TestFleetAutonomySwitchReadsAndWritesTheManagerFile(t *testing.T) {
	h, st, file := fleetAutonomyHub(t)
	w := serveSetting(t, h, ownerDevice, http.MethodGet, "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET = %d: %s", w.Code, w.Body)
	}
	var state fleetAutonomyState
	if err := json.Unmarshal(w.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if state.Enabled || state.Configured {
		t.Fatalf("a file without the key reads as off and not configured: %+v", state)
	}
	if state.LastChange != nil {
		t.Fatalf("nothing recorded yet, got %+v", state.LastChange)
	}

	w = serveSetting(t, h, ownerDevice, http.MethodPut, `{"enabled":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT = %d: %s", w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if !state.Enabled || !state.Configured || state.LastChange == nil || state.LastChange.Before || !state.LastChange.Enabled {
		t.Fatalf("PUT answer %+v", state)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	o, err := managerconf.ParseObject(raw)
	if err != nil {
		t.Fatal(err)
	}
	if id, _ := o.Get("id"); string(id) != `"assistant"` {
		t.Fatalf("the identity key was lost: %s", raw)
	}
	if _, ok := o.Get("kb"); !ok {
		t.Fatalf("the manager's own section was lost: %s", raw)
	}
	a, err := o.Object("assistant")
	if err != nil {
		t.Fatal(err)
	}
	if owner, _ := a.Get("owner"); string(owner) != `"A"` {
		t.Fatalf("an assistant key was lost: %s", raw)
	}
	if v, ok := a.Get(fleetAutonomyField); !ok || string(v) != "true" {
		t.Fatalf("the switch is not in the file: %s", raw)
	}
	if keys := st.keys(); len(keys) != 2 {
		t.Fatalf("one change should leave its own record and the last one, got %v", keys)
	}
	var last fleetAutonomyChange
	ok, err := st.Setting(t.Context(), fleetAutonomyLastKey, &last)
	if err != nil || !ok {
		t.Fatalf("last change: %v %v", ok, err)
	}
	if !last.Enabled || last.Before || last.Actor != "device:dev_1" || last.Result != "saved" {
		t.Fatalf("audit record %+v", last)
	}

	// Back off, and the record says from what to what.
	w = serveSetting(t, h, ownerDevice, http.MethodPut, `{"enabled":false}`)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT false = %d: %s", w.Code, w.Body)
	}
	if _, err := st.Setting(t.Context(), fleetAutonomyLastKey, &last); err != nil {
		t.Fatal(err)
	}
	if last.Enabled || !last.Before {
		t.Fatalf("audit record for the fall-back %+v", last)
	}
	if on, configured, err := readFleetAutonomy(file); err != nil || on || !configured {
		t.Fatalf("file after falling back: %v %v %v", on, configured, err)
	}
}

// TestFleetAutonomyRefusesWhatItCannotRecord: a change whose audit record cannot be written is not kept — the file
// goes back to what it was, so no switch is ever unrecorded.
func TestFleetAutonomyRefusesWhatItCannotRecord(t *testing.T) {
	h, st, file := fleetAutonomyHub(t)
	st.fail = errors.New("the audit table is down")
	w := serveSetting(t, h, ownerDevice, http.MethodPut, `{"enabled":true}`)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("PUT without an audit = %d, want 503: %s", w.Code, w.Body)
	}
	if on, _, err := readFleetAutonomy(file); err != nil || on {
		t.Fatalf("the file kept an unrecorded switch: %v %v", on, err)
	}
}

// TestFleetAutonomyRefusesAMalformedBody: enabled is required and is a boolean.
func TestFleetAutonomyRefusesAMalformedBody(t *testing.T) {
	h, _, file := fleetAutonomyHub(t)
	for _, body := range []string{``, `{}`, `{"enabled":"yes"}`, `{"enabled":null}`} {
		if w := serveSetting(t, h, ownerDevice, http.MethodPut, body); w.Code != http.StatusBadRequest {
			t.Fatalf("PUT %q = %d, want 400: %s", body, w.Code, w.Body)
		}
	}
	if on, configured, err := readFleetAutonomy(file); err != nil || on || configured {
		t.Fatalf("a malformed body changed the file: %v %v %v", on, configured, err)
	}
}

// TestFleetAutonomyIsNoPersonaSetting and the tool's own refusal: the switch is not in the settings catalog an Agent
// reads, and persona_settings answers "no setting" for it — so no tool, from any conversation, can switch it.
func TestFleetAutonomyIsNoPersonaSetting(t *testing.T) {
	h := newTestHub(t)
	for _, s := range h.selfSettings() {
		if s.key == fleetAutonomySwitch {
			t.Fatalf("%s is in the persona_settings catalog", fleetAutonomySwitch)
		}
	}
	if _, err := h.toolPersonaSettings(t.Context(), "manager", &Machine{cfg: MachineConfig{ID: "box"}}, "chat-1",
		json.RawMessage(`{"action":"set","key":"`+fleetAutonomySwitch+`","value":true}`), nil); err == nil {
		t.Fatal("persona_settings took the switch")
	}
}
