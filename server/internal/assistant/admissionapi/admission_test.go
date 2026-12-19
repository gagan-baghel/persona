package admissionapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/admissionline"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

type fakeHost struct {
	cfg      assistantwire.AdmissionSettings
	rev      int64
	conflict bool
	saveErr  error
	loc      *time.Location
	now      time.Time
	machines []machine
	saved    int
}

type machine struct {
	id, name, os, tz string
	hub              bool
}

func (h *fakeHost) AdmissionView(context.Context) (assistantwire.AdmissionView, error) {
	cfg := h.cfg
	cfg.Revision = h.rev
	out := assistantwire.AdmissionView{
		Revision: h.rev,
		Settings: cfg,
		Defaults: assistantwire.AdmissionDefaults{
			MinMemoryBytes: admissionline.DefaultMinMemoryBytes, MaxClaudeProcs: admissionline.DefaultMaxClaudeProcs,
			LoadPerCore: admissionline.DefaultLoadPerCore, MaxSwapPercent: admissionline.DefaultMaxSwapPercent,
		},
		Machines: []assistantwire.AdmissionMachineView{},
	}
	for _, m := range h.machines {
		eff := admissionline.EffectiveLimits(cfg, m.id, m.os, m.hub, m.tz, h.now, h.loc)
		lim := eff.Limits()
		out.Machines = append(out.Machines, assistantwire.AdmissionMachineView{
			ID: assistantwire.AdmissionMachineID(m.id), Name: m.name, OS: m.os, IsHub: m.hub,
			Effective: assistantwire.AdmissionEffective{
				MinMemoryBytes: lim.MinMemory(), MaxClaudeProcs: lim.MaxProcs(), LoadPerCore: lim.LoadPerCore(),
				MaxSwapPercent: lim.MaxSwap(), MinFreeDiskBytes: lim.MinFreeDisk(),
			},
			ActiveWindow: eff.Window(), Timezone: eff.Timezone(), TimezoneSource: eff.TimezoneSource(),
		})
	}
	return out, nil
}

func (h *fakeHost) SaveAdmission(_ context.Context, expected int64, raw json.RawMessage) (assistantwire.AdmissionView, error) {
	if h.saveErr != nil {
		return assistantwire.AdmissionView{}, h.saveErr
	}
	var in assistantwire.AdmissionSettings
	if err := json.Unmarshal(raw, &in); err != nil {
		return assistantwire.AdmissionView{}, fmt.Errorf("%w: %v", ErrValidation, err)
	}
	if err := admissionline.ValidateSettings(in); err != nil {
		return assistantwire.AdmissionView{}, fmt.Errorf("%w: %v", ErrValidation, err)
	}
	if h.conflict || expected != h.rev {
		return assistantwire.AdmissionView{}, ErrConflict
	}
	in.Revision = expected + 1
	h.cfg, h.rev, h.saved = in, expected+1, h.saved+1
	return h.AdmissionView(context.Background())
}

func newMux(h *fakeHost) *http.ServeMux {
	mux := http.NewServeMux()
	RegisterRoutes(func(pattern string, fn http.HandlerFunc) { mux.HandleFunc(pattern, fn) }, h)
	return mux
}

func do(t *testing.T, mux *http.ServeMux, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	return rec
}

func TestReadReportsEffectiveLimitsAndActiveWindow(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	procs := 3
	h := &fakeHost{
		rev: 4,
		cfg: assistantwire.AdmissionSettings{
			MaxClaudeProcs: intp(9),
			Windows: []assistantwire.AdmissionWindow{
				{Name: "night", Start: "22:00", End: "08:00", MaxClaudeProcs: &procs},
			},
		},
		loc: shanghai,
		now: time.Date(2026, 1, 5, 23, 30, 0, 0, shanghai), // Monday night, inside the window
		machines: []machine{
			{id: "laptop", name: "Laptop", os: "linux", tz: "Asia/Shanghai"},
			{id: "hub", name: "Hub", os: "darwin", hub: true},
		},
	}
	rec := do(t, newMux(h), "GET", "/api/v1/assistant/admission", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d: %s", rec.Code, rec.Body)
	}
	var out assistantwire.AdmissionView
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Revision != 4 || out.Settings.MaxClaudeProcs == nil || *out.Settings.MaxClaudeProcs != 9 {
		t.Fatalf("revision/settings = %d/%v", out.Revision, out.Settings.MaxClaudeProcs)
	}
	if out.Defaults.LoadPerCore != admissionline.DefaultLoadPerCore {
		t.Fatalf("defaults.load_per_core = %v", out.Defaults.LoadPerCore)
	}
	if len(out.Machines) != 2 {
		t.Fatalf("machines = %d", len(out.Machines))
	}
	laptop := out.Machines[0]
	if laptop.ActiveWindow != "night" || laptop.Effective.MaxClaudeProcs != 3 {
		t.Errorf("laptop window/effective = %q/%d, want night/3", laptop.ActiveWindow, laptop.Effective.MaxClaudeProcs)
	}
	if string(laptop.ID) != "laptop" {
		t.Fatalf("machine id = %q", laptop.ID)
	}
	if laptop.Timezone != "Asia/Shanghai" || laptop.TimezoneSource != admissionline.TimezoneNode {
		t.Errorf("laptop zone = %q (%s)", laptop.Timezone, laptop.TimezoneSource)
	}
	if out.Machines[1].ActiveWindow != "night" {
		t.Errorf("hub window = %q, want night (the fallback zone is Shanghai)", out.Machines[1].ActiveWindow)
	}
}

func TestWriteValidatesRejectsConflictsAndSaves(t *testing.T) {
	h := &fakeHost{rev: 2, loc: time.UTC, now: time.Now()}
	mux := newMux(h)

	// expected_revision is required.
	if rec := do(t, mux, "PUT", "/api/v1/assistant/admission", `{"settings":{}}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing expected_revision = %d", rec.Code)
	}
	// A malformed window is refused before the store.
	bad := `{"expected_revision":2,"settings":{"windows":[{"start":"9:00","end":"18:00"}]}}`
	if rec := do(t, mux, "PUT", "/api/v1/assistant/admission", bad); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad window = %d: %s", rec.Code, rec.Body)
	}
	// A stale revision is a conflict.
	h.conflict = true
	good := `{"expected_revision":2,"settings":{"max_claude_procs":4}}`
	if rec := do(t, mux, "PUT", "/api/v1/assistant/admission", good); rec.Code != http.StatusConflict {
		t.Fatalf("stale revision = %d: %s", rec.Code, rec.Body)
	}
	// A current revision saves and answers the new view.
	h.conflict = false
	rec := do(t, mux, "PUT", "/api/v1/assistant/admission", good)
	if rec.Code != http.StatusOK {
		t.Fatalf("write = %d: %s", rec.Code, rec.Body)
	}
	if h.rev != 3 || h.saved != 1 || h.cfg.MaxClaudeProcs == nil || *h.cfg.MaxClaudeProcs != 4 {
		t.Fatalf("stored rev=%d saved=%d cfg=%+v", h.rev, h.saved, h.cfg)
	}
	if !strings.Contains(rec.Body.String(), `"revision":3`) {
		t.Fatalf("the answer does not report the new revision: %s", rec.Body)
	}
	// A store failure is a service error, not a conflict.
	h.saveErr = errors.New("database busy")
	if rec := do(t, mux, "PUT", "/api/v1/assistant/admission", `{"expected_revision":3,"settings":{}}`); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("store failure = %d", rec.Code)
	}
}

func TestWriteRequiresFullRole(t *testing.T) {
	h := &fakeHost{rev: 1, loc: time.UTC, now: time.Now()}
	mux := newMux(h)
	req := httptest.NewRequest("PUT", "/api/v1/assistant/admission", strings.NewReader(`{"expected_revision":1,"settings":{}}`))
	req.Header.Set("X-Persona-Role", "read")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("read-only write = %d", rec.Code)
	}
}

func intp(v int) *int { return &v }
