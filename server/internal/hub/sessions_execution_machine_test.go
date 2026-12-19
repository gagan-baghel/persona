package hub

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

func TestSessionsAPIExposesExecutionMachineID(t *testing.T) {
	h := newTestHub(t)
	origin := newMachine(h, MachineConfig{ID: "origin-mac", Name: "Origin Mac"})
	target := newMachine(h, MachineConfig{ID: "target-box", Name: "Target Box"})
	h.machines = []*Machine{origin, target}
	h.byID["origin-mac"] = origin
	h.byID["target-box"] = target

	switched := proto.Session{
		MachineID: "origin-mac",
		SessionID: "chat-switched",
		Title:     "Switched chat",
		Assistant: true,
		Status:    proto.StatusIdle,
		State:     proto.StateIdle,
		UpdatedAt: time.Unix(2000, 0).UTC(),
	}
	switched.SetExecutionMachineID(wireids.MachineID("target-box"))

	local := proto.Session{
		MachineID: "origin-mac",
		SessionID: "chat-local",
		Title:     "Local chat",
		Assistant: true,
		Status:    proto.StatusIdle,
		State:     proto.StateIdle,
		UpdatedAt: time.Unix(1900, 0).UTC(),
	}
	origin.sessions = []proto.Session{switched, local}

	// 1. Legacy GET /api/v1/sessions
	w := httptest.NewRecorder()
	h.listSessions(w, httptest.NewRequest(http.MethodGet, "/api/v1/sessions", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/sessions status=%d body=%s", w.Code, w.Body.String())
	}
	var legacy struct {
		Sessions []json.RawMessage `json:"sessions"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &legacy); err != nil {
		t.Fatal(err)
	}
	assertExecutionMachines(t, "legacy", legacy.Sessions)

	// 2. Paged summary GET /api/v1/sessions?summary=1&limit=50
	w = httptest.NewRecorder()
	h.listSessions(w, httptest.NewRequest(http.MethodGet, "/api/v1/sessions?summary=1&limit=50", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/sessions?summary=1 status=%d body=%s", w.Code, w.Body.String())
	}
	var paged struct {
		Sessions []json.RawMessage `json:"sessions"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &paged); err != nil {
		t.Fatal(err)
	}
	assertExecutionMachines(t, "summary", paged.Sessions)

	// 3. Exact lookup by logical machine_id + session_id
	w = httptest.NewRecorder()
	h.listSessions(w, httptest.NewRequest(http.MethodGet, "/api/v1/sessions?machine_id=origin-mac&session_id=chat-switched", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("exact lookup status=%d body=%s", w.Code, w.Body.String())
	}
	var exact struct {
		Sessions []proto.Session `json:"sessions"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &exact); err != nil {
		t.Fatal(err)
	}
	if len(exact.Sessions) != 1 || exact.Sessions[0].MachineID != "origin-mac" || exact.Sessions[0].ExecutionMachineID() != wireids.MachineID("target-box") {
		t.Fatalf("exact lookup = %+v, want origin-mac with execution_machine_id=target-box", exact.Sessions)
	}
}

func assertExecutionMachines(t *testing.T, label string, rows []json.RawMessage) {
	t.Helper()
	var sawSwitched, sawLocal bool
	for _, raw := range rows {
		var row proto.Session
		if err := json.Unmarshal(raw, &row); err != nil {
			t.Fatalf("%s unmarshal: %v", label, err)
		}
		switch row.SessionID {
		case "chat-switched":
			sawSwitched = true
			if row.MachineID != "origin-mac" {
				t.Errorf("%s chat-switched machine_id = %q, want origin-mac", label, row.MachineID)
			}
			if row.ExecutionMachineID() != wireids.MachineID("target-box") {
				t.Errorf("%s chat-switched execution_machine_id = %q, want target-box (raw=%s)", label, row.ExecutionMachineID(), raw)
			}
		case "chat-local":
			sawLocal = true
			if strings.Contains(string(raw), "execution_machine_id") {
				t.Errorf("%s chat-local should omit execution_machine_id: %s", label, raw)
			}
		}
	}
	if !sawSwitched || !sawLocal {
		t.Fatalf("%s missing rows: sawSwitched=%v sawLocal=%v", label, sawSwitched, sawLocal)
	}
}
