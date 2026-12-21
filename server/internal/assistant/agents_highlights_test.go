//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/agentprefs"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/clock/clocktest"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestAgentsHighlightsSettingsLifecycle(t *testing.T) {
	st := &memStore{}
	f := newFakeHub().withMachine()
	s := newServiceOn(t, f, st)
	s.id = "example-manager"

	// Default is off.
	w, view := permissionSettingsRequest(t, s, http.MethodGet, "/api/v1/assistant", s.id, "full", "")
	if w.Code != http.StatusOK || view.AgentsHighlights {
		t.Fatalf("default agents_highlights: code=%d on=%t body=%s", w.Code, view.AgentsHighlights, w.Body.String())
	}

	// Cross-manager, missing manager, and read-only writes are refused.
	for _, tc := range []struct {
		manager, role string
		want          int
	}{
		{"other-manager", "full", http.StatusForbidden},
		{"", "full", http.StatusBadRequest},
		{s.id, "read", http.StatusForbidden},
	} {
		w, _ := permissionSettingsRequest(t, s, http.MethodPut, "/api/v1/assistant", tc.manager, tc.role, `{"agents_highlights":true,"expected_agents_highlights":false}`)
		if w.Code != tc.want {
			t.Fatalf("PUT (%q, %q): got %d, want %d: %s", tc.manager, tc.role, w.Code, tc.want, w.Body.String())
		}
	}

	// Stale expected_agents_highlights returns 409 configuration_conflict without mutating stored preference.
	w, _ = permissionSettingsRequest(t, s, http.MethodPut, "/api/v1/assistant", s.id, "full", `{"agents_highlights":true,"expected_agents_highlights":true}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("stale expected_agents_highlights: got %d, want 409: %s", w.Code, w.Body.String())
	}
	var conflict struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &conflict); err != nil || conflict.Code != "configuration_conflict" {
		t.Fatalf("unexpected conflict body: %s", w.Body.String())
	}

	// Seed engagement before toggling to prove rollback is lossless.
	tOpen := time.Date(2026, 11, 30, 11, 0, 0, 0, time.UTC)
	s.recordSessionOpenedAt(t.Context(), "m1", "s-keep", tOpen)

	// Enable with matching expected_agents_highlights=false -> persists and broadcasts assistant_settings.
	f.mu.Lock()
	beforeEvents := len(f.events)
	f.mu.Unlock()
	w, view = permissionSettingsRequest(t, s, http.MethodPut, "/api/v1/assistant", s.id, "full", `{"agents_highlights":true,"expected_agents_highlights":false}`)
	if w.Code != http.StatusOK || !view.AgentsHighlights {
		t.Fatalf("enable agents_highlights: code=%d on=%t body=%s", w.Code, view.AgentsHighlights, w.Body.String())
	}
	f.mu.Lock()
	emitted := append([]string(nil), f.events[beforeEvents:]...)
	f.mu.Unlock()
	foundSettingsEvent := false
	for _, ev := range emitted {
		if ev == string(assistantwire.SettingsChangedEventType) {
			foundSettingsEvent = true
			break
		}
	}
	if !foundSettingsEvent {
		t.Fatalf("expected %s broadcast after enabling agents_highlights, events=%+v", assistantwire.SettingsChangedEventType, emitted)
	}

	// Reload on a fresh Service verifies persistence.
	reloaded := newServiceOn(t, f, st)
	reloaded.id = s.id
	w, view = permissionSettingsRequest(t, reloaded, http.MethodGet, "/api/v1/assistant", s.id, "full", "")
	if w.Code != http.StatusOK || !view.AgentsHighlights {
		t.Fatalf("lost agents_highlights=true on reload: code=%d on=%t", w.Code, view.AgentsHighlights)
	}

	// Disable again -> persists off and preserves engagement data losslessly.
	w, view = permissionSettingsRequest(t, s, http.MethodPut, "/api/v1/assistant", s.id, "full", `{"agents_highlights":false,"expected_agents_highlights":true}`)
	if w.Code != http.StatusOK || view.AgentsHighlights {
		t.Fatalf("disable agents_highlights: code=%d on=%t body=%s", w.Code, view.AgentsHighlights, w.Body.String())
	}
	snap := s.engagementSnapshot(t.Context())
	if !snap[[2]string{"m1", "s-keep"}].LastOpenedAt.Equal(tOpen) {
		t.Fatalf("toggling off lost engagement data: %+v", snap)
	}
}

func TestSessionEngagementIsolationAndEMA(t *testing.T) {
	st := &memStore{}
	f := newFakeHub().withMachine()
	s := newServiceOn(t, f, st)

	// 1. EMA dampening: first open adds 1.0; second open within 5 minutes does not double-count; open after 5 minutes adds again.
	t0 := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	s.recordSessionOpenedAt(t.Context(), "m1", "s1", t0)
	s.recordSessionOpenedAt(t.Context(), "m1", "s1", t0.Add(2*time.Minute))
	snap := s.engagementSnapshot(t.Context())
	if got := snap[[2]string{"m1", "s1"}].OpenEMA; math.Abs(got-1.0) > 1e-6 {
		t.Fatalf("open within 5m should not inflate open_ema: got %.4f, want 1.0", got)
	}
	if !snap[[2]string{"m1", "s1"}].LastOpenedAt.Equal(t0.Add(2 * time.Minute)) {
		t.Fatalf("last_opened_at should advance to latest open: %v", snap[[2]string{"m1", "s1"}].LastOpenedAt)
	}

	tLater := t0.Add(10 * time.Minute)
	s.recordSessionOpenedAt(t.Context(), "m1", "s1", tLater)
	snap = s.engagementSnapshot(t.Context())
	if got := snap[[2]string{"m1", "s1"}].OpenEMA; got <= 1.9 || got >= 2.01 {
		t.Fatalf("open after 5m should increment decayed open_ema (~2.0): got %.4f", got)
	}

	// 2. EventClients.Viewing triggers recordSessionOpened only when a session newly enters Viewing.
	raw1, _ := json.Marshal(assistantwire.Clients{
		Viewing: []assistantwire.SessionRef{{MachineID: "m1", SessionID: "s-viewed"}},
	})
	s.FleetEvent(t.Context(), assistantwire.EventClients, raw1)
	snap = s.engagementSnapshot(t.Context())
	if snap[[2]string{"m1", "s-viewed"}].LastOpenedAt.IsZero() {
		t.Fatal("EventClients.Viewing did not record last_opened_at")
	}

	// 3. markSeen / bulk read MUST NEVER touch last_opened_at, last_user_msg_at, or open_ema.
	s.markSeen(t.Context(), "m1", "s-bulk-read")
	snap = s.engagementSnapshot(t.Context())
	bulk := snap[[2]string{"m1", "s-bulk-read"}]
	if bulk.SeenAt.IsZero() {
		t.Fatal("markSeen did not record seen_at")
	}
	if !bulk.LastOpenedAt.IsZero() || !bulk.LastUserMsgAt.IsZero() || bulk.OpenEMA != 0 {
		t.Fatalf("markSeen polluted engagement columns: %+v", bulk)
	}

	// 4. User message updates last_user_msg_at and last_opened_at.
	tMsg := t0.Add(20 * time.Minute)
	s.recordSessionUserMessageAt(t.Context(), "m1", "s-spoke", tMsg)
	snap = s.engagementSnapshot(t.Context())
	spoke := snap[[2]string{"m1", "s-spoke"}]
	if !spoke.LastUserMsgAt.Equal(tMsg) || !spoke.LastOpenedAt.Equal(tMsg) {
		t.Fatalf("recordSessionUserMessageAt mismatch: %+v", spoke)
	}
}

func TestAgentsHighlightsHTTPEndpoint(t *testing.T) {
	st := &memStore{}
	f := newFakeHub().withMachine()
	d := newFleetDevs()
	d.add("box", "Box")
	s := withSettings(t, f, New(Options{Hub: f, Devices: d, Store: func() Store { return st }, Logf: testLogf(t)}))
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

	// Configure show_botmux=false to verify BotMux filtering follows display-settings.
	if err := st.PutSetting(t.Context(), agentprefs.AgentsShowBotmuxKeyForTest, false); err != nil {
		t.Fatal(err)
	}

	// Seed pins and mutes through EventPins / EventMutes.
	pinsRaw, _ := json.Marshal(assistantwire.FleetPins{
		Pins: &assistantwire.Pins{Sessions: []string{"box/s-pin"}, Spaces: []string{}},
	})
	s.FleetEvent(t.Context(), assistantwire.EventPins, pinsRaw)
	mutesRaw, _ := json.Marshal(assistantwire.FleetMutes{
		Mutes: &assistantwire.Mutes{Sessions: []string{"box/s-muted"}, Spaces: []string{}},
	})
	s.FleetEvent(t.Context(), assistantwire.EventMutes, mutesRaw)

	// Seed sessions on machine "box". s-task-work and s-task work for a task the assistant handed out and follows up,
	// s-task-done for one done this week: Persona's own work. s-own-todo is on a to-do the owner made, s-own on none.
	d.setSessions("box", []proto.Session{
		{MachineID: "box", SessionID: "s-needs", Title: "Approval Needed", Cwd: "/workspace/app", Status: proto.StatusBlocked, State: proto.StateNeedsYou, PendingInteractions: 1, UpdatedAt: now.Add(-2 * time.Minute)},
		{MachineID: "box", SessionID: "s-pin", Title: "Pinned Design", Cwd: "/workspace/docs", Status: proto.StatusIdle, State: proto.StateIdle, UpdatedAt: now.Add(-6 * time.Hour)},
		{MachineID: "box", SessionID: "s-quiet", Title: "Viewed Yesterday", Cwd: "/workspace/notes", Status: proto.StatusIdle, State: proto.StateIdle, UpdatedAt: now.Add(-30 * time.Hour)},
		{MachineID: "box", SessionID: "s-muted", Title: "Muted Worker", Cwd: "/workspace/bg", Status: proto.StatusWorking, State: proto.StateWorking, UpdatedAt: now.Add(-1 * time.Minute)},
		{MachineID: "box", SessionID: "s-botmux", Title: "Hidden BotMux", Host: "botmux", PaneID: "botmux:topic1", Status: proto.StatusWorking, State: proto.StateWorking, UpdatedAt: now.Add(-1 * time.Minute)},
		{MachineID: "box", SessionID: "s-asst", Title: "Main Chat", Cwd: "/home/u/.persona/assistant", Assistant: true, Status: proto.StatusBlocked, State: proto.StateNeedsYou, UpdatedAt: now.Add(-1 * time.Minute)},
		{MachineID: "box", SessionID: "s-task-work", Title: "Task Worker", Cwd: "/workspace/task", Status: proto.StatusWorking, State: proto.StateWorking, UpdatedAt: now.Add(-1 * time.Minute)},
		{MachineID: "box", SessionID: "s-task", Title: "Task Reviewer", Cwd: "/workspace/task", Status: proto.StatusIdle, State: proto.StateIdle, UpdatedAt: now.Add(-59 * time.Hour)},
		{MachineID: "box", SessionID: "s-task-done", Title: "Done Task", Cwd: "/workspace/task", Status: proto.StatusIdle, State: proto.StateIdle, UpdatedAt: now.Add(-59 * time.Hour)},
		{MachineID: "box", SessionID: "s-own-todo", Title: "My To-do", Cwd: "/workspace/mine", Status: proto.StatusIdle, State: proto.StateIdle, UpdatedAt: now.Add(-59 * time.Hour)},
		{MachineID: "box", SessionID: "s-own", Title: "My Session", Cwd: "/workspace/mine", Status: proto.StatusIdle, State: proto.StateIdle, UpdatedAt: now.Add(-59 * time.Hour)},
	})
	agents := func(ids ...string) (out []TodoAgent) {
		for _, id := range ids {
			out = append(out, TodoAgent{MachineID: "box", SessionID: id})
		}
		return out
	}
	done := time.Now().Add(-24 * time.Hour) // todoReport keeps a done task's agents supervised for quietKeep
	putTodo(s, Todo{ID: "td-task", Title: "Task", Origin: "conv-1", Supervision: &Supervision{Supervisor: "conv-1"}, Agents: agents("s-task-work", "s-task")})
	putTodo(s, Todo{ID: "td-done", Title: "Done", Origin: "conv-1", Supervision: &Supervision{Supervisor: "conv-1"}, DoneAt: &done, Agents: agents("s-task-done")})
	putTodo(s, Todo{ID: "td-own", Title: "Mine", Supervision: &Supervision{Supervisor: "conv-1"}, Agents: agents("s-own-todo")})

	s.recordSessionOpenedAt(t.Context(), "box", "s-pin", now.Add(-12*time.Hour))
	s.recordSessionOpenedAt(t.Context(), "box", "s-quiet", now.Add(-24*time.Hour))
	for _, id := range []string{"s-task", "s-task-done", "s-own-todo", "s-own"} {
		s.recordSessionUserMessageAt(t.Context(), "box", id, now.Add(-60*time.Hour)) // the owner wrote to each 2.5 days ago
	}

	// Deterministic projection check via agentsHighlightsAt. The owner's own sessions they wrote to stay in Focused
	// ahead of Persona's work; the supervised ones they wrote to fall below the floor like any other quiet session.
	proj := s.agentsHighlightsAt(context.Background(), now, clocktest.Fixed(now).Now())
	var lanes []string
	for _, g := range proj.Groups {
		lane := fmt.Sprintf("%s folded=%v:", g.Kind, g.DefaultFolded)
		for _, it := range g.Items {
			lane += " " + string(it.SessionID)
		}
		lanes = append(lanes, lane)
	}
	want := "needs_you folded=false: s-needs|focused folded=false: s-pin s-own-todo s-own s-task-work|recent_quiet folded=true: s-quiet s-task s-task-done"
	if proj.Mode != assistantwire.HighlightsModeRules || strings.Join(lanes, "|") != want {
		t.Fatalf("unexpected groups: mode=%q\n got: %s\nwant: %s", proj.Mode, strings.Join(lanes, "|"), want)
	}
	if pin := proj.Groups[1].Items[0]; !pin.Pinned || pin.Summary == nil || pin.Summary.Title != "Pinned Design" {
		t.Fatalf("pinned focused item: %+v", pin)
	}

	// HTTP route smoke check.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/agents/highlights", nil)
	req.Header.Set(RoleHeader, "full")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/agents/highlights: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var got assistantwire.AgentsHighlights
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.Mode != assistantwire.HighlightsModeRules || got.GeneratedAt.IsZero() {
		t.Fatalf("unexpected HTTP response: %+v", got)
	}
}
