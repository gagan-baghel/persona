package hub

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/sessionlist"
)

func TestHubAssistantSubagentExclusionAndAgentsListIsolation(t *testing.T) {
	dir := "/home/me/.persona/assistant"
	meetingDir := "/home/me/.persona/guest-meeting/550e8400-e29b-41d4-a716-446655440000"

	// 1. isAssistantOf rejects new- and old-companion built-in subagents while preserving legitimate assistant chats.
	parent := proto.Session{SessionID: "agy2-parent", Cwd: dir, StartedByPersona: true, Status: proto.StatusIdle}
	aside := proto.Session{SessionID: "aside-1", Cwd: dir, StartedByPersona: true, Origin: "aside", Status: proto.StatusIdle}
	aside.SetParentAgentID("agy2-parent")
	meeting := proto.Session{SessionID: "meeting-1", Cwd: meetingDir, Origin: "meeting", Status: proto.StatusIdle}

	newSub := proto.Session{SessionID: "agy2-sub-new", Cwd: dir, SourceKind: proto.SourceRuntime, IsSubagent: true, ParentSessionID: "agy2-parent"}
	newSub.SetAgentIntroduced(true)
	oldSub := proto.Session{SessionID: "agy2-sub-old", Cwd: dir, SourceKind: proto.SourceRuntime}
	oldSub.SetAgentIntroduced(true)
	blockedSub := proto.Session{SessionID: "agy2-sub-blocked", Cwd: dir, SourceKind: proto.SourceRuntime}
	blockedSub.SetAskingParentSessionID("agy2-parent")

	for _, s := range []proto.Session{parent, aside, meeting} {
		if !isAssistantOf(s, dir, "") {
			t.Errorf("isAssistantOf(%s) = false, want true", s.SessionID)
		}
	}
	for _, s := range []proto.Session{newSub, oldSub, blockedSub} {
		if isAssistantOf(s, dir, "") {
			t.Errorf("isAssistantOf(%s) = true, want false", s.SessionID)
		}
	}

	// 2. In the hub's runtime session index (GET /api/v1/sessions), both folded new-companion and
	//    orphan old-companion assistant subagents must NOT leak into top-level Agents lists or counts,
	//    while a normal non-assistant coding Agent with agent_introduced=true keeps #19545 behavior.
	h := newTestHub(t)
	mac := newMachine(h, MachineConfig{ID: "mac"})
	h.machines, h.byID["mac"] = []*Machine{mac}, mac
	at := func(n int) time.Time { return time.Unix(int64(5000+n), 0) }

	asstParent := proto.Session{
		MachineID: "mac", SessionID: "agy2-parent", Title: "Guide", Cwd: dir,
		Assistant: true, StartedByPersona: true, SourceKind: proto.SourceRuntime,
		State: proto.StateIdle, UpdatedAt: at(1),
	}
	asstParent.SetFold("", "", "", &proto.SessionChildren{Total: 1})

	foldedImgSub := proto.Session{
		MachineID: "mac", SessionID: "agy2-sub-new", Title: "assistant", Cwd: dir,
		Assistant: false, IsSubagent: true, ParentSessionID: "agy2-parent",
		SourceKind: proto.SourceRuntime, State: proto.StateUnread, UpdatedAt: at(2),
	}
	foldedImgSub.SetAgentIntroduced(true)
	foldedImgSub.SetFold("agy2-parent", "", "", nil)

	orphanOldSub := proto.Session{
		MachineID: "mac", SessionID: "agy2-sub-old", Title: "assistant", Cwd: dir,
		Assistant: false, IsSubagent: true, SourceKind: proto.SourceRuntime,
		State: proto.StateUnread, UpdatedAt: at(3),
	}
	orphanOldSub.SetAgentIntroduced(true)

	codingIntro := proto.Session{
		MachineID: "mac", SessionID: "agy2-coding-intro", Title: "Coding worker", Cwd: "/code/app",
		Assistant: false, IsSubagent: false, SourceKind: proto.SourceRuntime,
		State: proto.StateUnread, UpdatedAt: at(4),
	}
	codingIntro.SetAgentIntroduced(true)

	codingUser := proto.Session{
		MachineID: "mac", SessionID: "agy2-coding-user", Title: "User coding", Cwd: "/code/app",
		Assistant: false, IsSubagent: false, SourceKind: proto.SourceRuntime,
		State: proto.StateUnread, UpdatedAt: at(5),
	}

	mac.sessions = []proto.Session{asstParent, foldedImgSub, orphanOldSub, codingIntro, codingUser}

	for _, query := range []string{
		"summary=1&limit=50&roots=1&agents_only=1&cross_machine_hierarchy=1",
		"summary=1&limit=50&roots=1&agents_only=1",
	} {
		page := runtimePage(t, h, query)
		want := []string{"mac/agy2-coding-user", "mac/agy2-coding-intro"}
		if got := pageIDs(page); !slices.Equal(got, want) || page.Total != 2 {
			t.Fatalf("%s: got %v (total %d), want %v", query, got, page.Total, want)
		}
	}

	// #19545 filter: agent_introduced=0 leaves only codingUser; counts.agent_introduced_unread counts only codingIntro (1).
	filtered := runtimePage(t, h, "summary=1&limit=50&roots=1&agents_only=1&agent_introduced=0")
	if got := pageIDs(filtered); !slices.Equal(got, []string{"mac/agy2-coding-user"}) {
		t.Fatalf("agent_introduced=0: got %v, want [mac/agy2-coding-user]", got)
	}
	cw := httptest.NewRecorder()
	h.listSessions(cw, httptest.NewRequest("GET", "/api/v1/sessions?counts=1&roots=1&agents_only=1&cross_machine_hierarchy=1", nil))
	if cw.Code != 200 {
		t.Fatalf("counts: %d %s", cw.Code, cw.Body.String())
	}
	var counts sessionlist.Counts
	if err := json.Unmarshal(cw.Body.Bytes(), &counts); err != nil {
		t.Fatal(err)
	}
	if counts.Total != 2 || counts.State["unread"] != 2 || counts.AgentIntroducedUnread != 1 {
		t.Fatalf("counts = %+v, want total=2 unread=2 agent_introduced_unread=1", counts)
	}

	// Folded subagent remains inspectable under its parent assistant conversation.
	under := runtimePage(t, h, "summary=1&machine_id=mac&parent_session_id=agy2-parent&cross_machine_hierarchy=1")
	if got := pageIDs(under); !slices.Equal(got, []string{"mac/agy2-sub-new"}) {
		t.Fatalf("under parent: got %v, want [mac/agy2-sub-new]", got)
	}
}

func TestBackgroundUnreadProjectionAndOriginAreIndependent(t *testing.T) {
	h := newTestHub(t)
	m := newMachine(h, MachineConfig{ID: "mac"})
	h.machines, h.byID["mac"] = []*Machine{m}, m
	row := func(id string, intro, background bool) proto.Session {
		r := proto.Session{MachineID: "mac", SessionID: id, State: proto.StateUnread, Status: proto.StatusDone}
		r.SetAgentIntroduced(intro)
		r.ProjectBackgroundUnread(true, background)
		return r
	}
	m.sessions = []proto.Session{row("run", false, true), row("task", true, true), row("handoff", true, false), row("user", false, false)}
	const base = "state=unread&limit=50"
	for key, want := range map[string][]string{
		"background_unread=0":                    {"mac/handoff", "mac/user"},
		"background_unread=1":                    {"mac/run", "mac/task"},
		"agent_introduced=1":                     {"mac/handoff", "mac/task"},
		"agent_introduced=0":                     {"mac/run", "mac/user"},
		"background_unread=1&agent_introduced=0": {"mac/run"},
	} {
		for _, summary := range []string{"0", "1"} {
			page := runtimePage(t, h, base+"&"+key+"&summary="+summary)
			got := pageIDs(page)
			slices.Sort(got)
			if !slices.Equal(got, want) || page.Total != len(want) {
				t.Errorf("%s: %v, want %v", key, got, want)
			}
		}
	}
	cw := httptest.NewRecorder()
	h.listSessions(cw, httptest.NewRequest("GET", "/api/v1/sessions?counts=1&"+base, nil))
	var got sessionlist.Counts
	if err := json.Unmarshal(cw.Body.Bytes(), &got); err != nil || got.State["unread"] != 4 || got.BackgroundUnread != 2 || got.AgentIntroducedUnread != 2 {
		t.Fatalf("counts %d %s", cw.Code, cw.Body.String())
	}
}

func TestBackgroundUnreadLegacyDisplayOnly(t *testing.T) {
	h := newTestHub(t)
	m := newMachine(h, MachineConfig{ID: "mac"})
	h.machines, h.byID["mac"] = []*Machine{m}, m
	h.cfg.Machines = []MachineConfig{{ID: "mac"}}
	h.devices.assign = map[string]string{"mac": "owner"}
	makeList := func(enabled bool) []proto.Session {
		var list []proto.Session
		for _, id := range []string{"routine", "job", "handoff", "owner"} {
			r := proto.Session{SessionID: id, MachineID: "mac", State: proto.StateUnread, Status: proto.StatusDone}
			r.SetAgentIntroduced(id == "handoff")
			r.ProjectBackgroundUnread(enabled, id == "routine" || id == "job")
			list = append(list, r)
		}
		return list
	}
	m.sessions = makeList(true)
	const apple = "summary=1&roots=1&cross_machine_hierarchy=1"
	for _, scope := range []string{apple, "agents_only=1&roots=1&summary=1", "summary=0&limit=200&with_space_order=1"} {
		page := runtimePage(t, h, scope)
		if len(page.Sessions) != 4 {
			t.Fatalf("%s: reveal lost sessions", scope)
		}
		for _, row := range page.Sessions {
			want := row.SessionID == "routine" || row.SessionID == "job"
			if row.AgentIntroduced() != want || row.State != proto.StateUnread || row.IsSubagent {
				t.Fatalf("%s: wrong display for %s", scope, row.SessionID)
			}
		}
		shown := runtimePage(t, h, scope+"&state=unread&agent_introduced=0")
		got := pageIDs(shown)
		slices.Sort(got)
		if !slices.Equal(got, []string{"mac/handoff", "mac/owner"}) {
			t.Fatalf("%s: %v", scope, got)
		}
	}
	counts := func(want int) {
		t.Helper()
		w := httptest.NewRecorder()
		h.listSessions(w, httptest.NewRequest("GET", "/api/v1/sessions?"+apple+"&counts=1", nil))
		var c sessionlist.Counts
		if err := json.Unmarshal(w.Body.Bytes(), &c); err != nil || c.State["unread"] != 4 || c.AgentIntroducedUnread != want {
			t.Fatalf("counts: %s", w.Body.String())
		}
	}
	counts(2)
	for _, id := range []string{"routine", "handoff"} {
		exact := runtimePage(t, h, "machine_id=mac&session_id="+id+"&summary=1&agents_only=1")
		if len(exact.Sessions) != 1 || exact.Sessions[0].AgentIntroduced() != (id == "handoff") {
			t.Fatalf("exact %s lost provenance", id)
		}
	}
	r := httptest.NewRequest("GET", "/api/v1/sessions?"+apple+"&agent_introduced=1", nil)
	r = r.WithContext(context.WithValue(r.Context(), principalKey{}, principal{Role: roleExtension, Manager: "owner"}))
	w := httptest.NewRecorder()
	h.listSessions(w, r)
	var raw listTestPage
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil || !slices.Equal(pageIDs(raw), []string{"mac/handoff"}) {
		t.Fatalf("extension: %s", w.Body.String())
	}
	if m.sessions[0].AgentIntroduced() || !m.sessions[2].AgentIntroduced() {
		t.Fatal("changed machine inventory")
	}
	first := runtimePage(t, h, apple+"&state=unread&agent_introduced=0")
	m.sessions = makeList(false)
	h.broadcastSessions(m, m.sessions)
	counts(1)
	delta := runtimePage(t, h, apple+"&state=unread&agent_introduced=0&since="+first.Revision)
	if len(delta.Remove) != 1 || len(delta.Sessions) != 2 || delta.Total != 3 {
		t.Fatalf("rollback delta %+v", delta)
	}
}
