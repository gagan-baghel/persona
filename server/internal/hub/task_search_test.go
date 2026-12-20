package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

// The Task list's search (#24893) and rounds (#34745): a roster entry advertises each manager's own support and the hello lists a feature only while every connected manager serves it; a merged read passes `q` through.
func TestCoreTaskSearchNeedsEveryManager(t *testing.T) {
	h := newTestHub(t)
	h.bus.idents = newMemManagerStore()
	h.store = newMemStore()
	mux := h.routes()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Cleanup(func() {
		for _, c := range h.stopBus() {
			_ = c.ws.CloseNow()
		}
	})
	const personal, team = assistantwire.AssistantID, "m-5e4c3b"
	personalToken := busToken(t, h, personal, "Personal")
	teamToken := busToken(t, h, team, "Team")
	var mu sync.Mutex
	asked := map[string]string{} // manager → the `q` its list was read with
	answer := func(id string) rpc.Handler {
		return func(_ context.Context, method string, params json.RawMessage) (any, error) {
			if method != assistantwire.MethodHTTP {
				return nil, nil
			}
			var req assistantwire.HTTPRequest
			if err := json.Unmarshal(params, &req); err != nil {
				return nil, err
			}
			query, err := url.ParseQuery(req.Query)
			if err != nil {
				return nil, err
			}
			mu.Lock()
			asked[id] = query.Get("q")
			mu.Unlock()
			body, err := json.Marshal(assistantwire.TaskList{Tasks: []assistantwire.TaskSummary{}})
			return assistantwire.HTTPResponse{Status: http.StatusOK, Body: body}, err
		}
	}
	connect := func(id, token, epoch string, search, rounds bool) {
		t.Helper()
		r := dialRawBusWith(t, srv, token, answer(id))
		caps := []string{assistantwire.CapabilityConfigOwn, assistantwire.CapabilityTaskContracts, assistantwire.CapabilityTaskReadRoutes, assistantwire.CapabilityTaskWriteRoutes}
		if search {
			caps = append(caps, assistantwire.CapabilityTaskSearch)
		}
		if rounds {
			caps = append(caps, assistantwire.CapabilityTaskRounds, assistantwire.CapabilityTaskWriteAckV2)
		}
		if err := r.call(assistantwire.MethodHello, map[string]any{"id": id, "capabilities": caps}, nil); err != nil {
			t.Fatal(err)
		}
		if err := r.call(assistantwire.MethodSnapshot, assistantwire.Snapshot{Epoch: epoch, Seq: 1, TasksKernel: true}, nil); err != nil {
			t.Fatal(err)
		}
	}
	searching := func() map[string]bool {
		t.Helper()
		list, err := h.managerList(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, m := range list {
			out[m.ID] = m.TasksSearchV1
		}
		return out
	}
	// roundsRoster reads GET /api/v1/managers as raw maps so an omitempty'd false is distinct from an explicit one.
	roundsRoster := func() []map[string]any {
		t.Helper()
		var envelope struct {
			Managers []map[string]any `json:"managers"`
		}
		raw := taskHTTP(t, mux, http.MethodGet, "/api/v1/managers", h.cfg.Token, "", "", "", http.StatusOK)
		if err := json.Unmarshal([]byte(raw), &envelope); err != nil {
			t.Fatal(err)
		}
		return envelope.Managers
	}

	connect(personal, personalToken, "personal", true, true)
	connect(team, teamToken, "older", false, false)
	if got := searching(); !got[personal] || got[team] {
		t.Fatalf("roster search flags %v, want only %s", got, personal)
	}
	for _, m := range roundsRoster() {
		upgraded := m["id"] == personal
		for _, key := range []string{"tasks_rounds_v1", "tasks_write_ack_v2"} {
			_, present := m[key]
			if present != upgraded || (upgraded && m[key] != true) {
				t.Fatalf("roster %v: %s present=%v value=%v, want upgraded=%v", m, key, present, m[key], upgraded)
			}
		}
	}
	if slices.Contains(h.taskContractsFeatures(), assistantwire.CapabilityTaskSearch) ||
		slices.Contains(h.taskContractsFeatures(), assistantwire.CapabilityTaskRounds) ||
		slices.Contains(h.taskContractsFeatures(), assistantwire.CapabilityTaskWriteAckV2) {
		t.Fatal("a fleet feature was listed while a connected manager lacks it")
	}
	for _, manager := range []string{"", team} {
		out := taskHTTP(t, mux, http.MethodGet, "/api/v1/tasks?q=release", h.cfg.Token, manager, "", "", http.StatusConflict)
		if !strings.Contains(out, assistantwire.CodeTaskSearchUnavailable) {
			t.Fatalf("search with %q asking an older manager: %s", manager, out)
		}
	}
	taskHTTP(t, mux, http.MethodGet, "/api/v1/tasks?q=release", h.cfg.Token, personal, "", "", http.StatusOK)
	mu.Lock()
	if _, reached := asked[team]; reached || asked[personal] != "release" {
		t.Fatalf("a refused search reached a manager: %v", asked)
	}
	mu.Unlock()
	// Blank words are no search: the older manager is asked as before.
	taskHTTP(t, mux, http.MethodGet, "/api/v1/tasks?q=%20", h.cfg.Token, "", "", "", http.StatusOK)
	mu.Lock()
	if _, reached := asked[team]; !reached {
		t.Fatalf("a read without words skipped the older manager: %v", asked)
	}
	clear(asked)
	mu.Unlock()
	connect(team, teamToken, "newer", true, true)
	if got := searching(); !got[personal] || !got[team] {
		t.Fatalf("roster search flags %v, want both", got)
	}
	if !slices.Contains(h.taskContractsFeatures(), assistantwire.CapabilityTaskSearch) || !slices.Contains(h.taskContractsFeatures(), assistantwire.CapabilityTaskRounds) || !slices.Contains(h.taskContractsFeatures(), assistantwire.CapabilityTaskWriteAckV2) {
		t.Fatal("tasks_search_v1/tasks_rounds_v1/tasks_write_ack_v2 missing with every manager capable")
	}
	taskHTTP(t, mux, http.MethodGet, "/api/v1/tasks?filter=closed&q=Release+notes", h.cfg.Token, "", "", "", http.StatusOK)
	mu.Lock()
	defer mu.Unlock()
	if asked[personal] != "Release notes" || asked[team] != "Release notes" {
		t.Fatalf("the managers were asked %v, want each with q", asked)
	}
}
