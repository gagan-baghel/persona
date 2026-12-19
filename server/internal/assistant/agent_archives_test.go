//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/archiveread"
	"github.com/nwverse/persona/server/internal/proto"
)

func archiveTestService(t *testing.T) (*fleetTest, []proto.Session) {
	t.Helper()
	ft := newFleetTest(t)
	rows := []proto.Session{}
	for _, agent := range []string{"claude", "codex"} {
		rows = append(rows, proto.Session{MachineID: "mac", SessionID: agent + "-session", Agent: agent,
			Status: proto.StatusOffline, State: proto.StateOffline, Title: agent + " history", UpdatedAt: time.Now().Add(-time.Hour)})
	}
	ft.d.setSessions("mac", rows)
	return ft, rows
}

func TestAgentSessionArchivesPersistAndRestore(t *testing.T) {
	ft, _ := archiveTestService(t)
	for _, agent := range []string{"claude", "codex"} {
		for range 2 {
			if w := archiveRequest(ft.s, "mac", agent+"-session", roleFull, true); w.Code != 200 {
				t.Fatalf("%s: %d %s", agent, w.Code, w.Body)
			}
		}
	}
	if got := archiveRows(t, ft.s); len(got) != 2 || !got[0].Archived || !got[1].Archived {
		t.Fatalf("archives: %+v", got)
	}
	for _, row := range ft.s.decorated("mac") {
		if !row.Archived {
			t.Fatalf("inventory missing archive projection: %+v", row)
		}
	}
	restarted, _ := archiveTestService(t)
	restarted.s.setStore(func() Store { return ft.st })
	restarted.d.setSessions("mac", nil)
	rows := archiveRows(t, restarted.s)
	if len(rows) != 2 {
		t.Fatalf("lost snapshots after source inventory expired: %+v", rows)
	}
	for _, row := range rows {
		if row.Status != proto.StatusOffline || row.Capabilities == nil || !row.Capabilities.Read || row.Capabilities.Send {
			t.Fatalf("unsafe fallback: %+v", row)
		}
		for range 2 {
			if w := archiveRequest(restarted.s, "mac", row.SessionID, roleFull, false); w.Code != 200 {
				t.Fatalf("restore: %d %s", w.Code, w.Body)
			}
		}
	}
	if got := archiveRows(t, restarted.s); len(got) != 0 {
		t.Fatalf("restore stayed archived: %+v", got)
	}
	again, _ := archiveTestService(t)
	again.s.setStore(func() Store { return ft.st })
	again.d.setSessions("mac", nil)
	restored := again.s.decorated("mac")
	if len(restored) != 2 {
		t.Fatalf("restores lost on restart: %+v", restored)
	}
	for _, row := range restored {
		if row.Archived {
			t.Fatalf("restored row archived again: %+v", row)
		}
	}
}

func TestAgentSessionArchiveActivityPermanentlyRestores(t *testing.T) {
	for _, activity := range []string{"timestamp", "busy"} {
		t.Run(activity, func(t *testing.T) {
			ft, rows := archiveTestService(t)
			if w := archiveRequest(ft.s, "mac", "codex-session", roleFull, true); w.Code != 200 {
				t.Fatal(w.Body)
			}
			if activity == "timestamp" {
				rows[1].UpdatedAt = time.Now()
			} else {
				rows[1].Status = proto.StatusWorking
			}
			ft.d.setSessions("mac", rows)
			ft.s.decorated("mac")
			if len(archiveRows(t, ft.s)) != 0 {
				t.Fatal("new source activity still archived")
			}
			rows[1].Status = proto.StatusOffline
			ft.d.setSessions("mac", rows)
			for _, row := range ft.s.decorated("mac") {
				if row.Archived {
					t.Fatalf("idle disappeared again: %+v", row)
				}
			}
			restarted, _ := archiveTestService(t)
			restarted.s.setStore(func() Store { return ft.st })
			restarted.d.setSessions("mac", nil)
			if got := archiveRows(t, restarted.s); len(got) != 0 {
				t.Fatalf("restore not persisted: %+v", got)
			}
		})
	}
}

func TestFleetReadsPersistArchiveActivityRestore(t *testing.T) {
	for name, read := range map[string]func(*Service){
		"publish": func(s *Service) { s.publishList("mac") },
		"live":    func(s *Service) { s.fleetLive().FleetInputsForRound(map[string][]proto.Session{}, nil) },
	} {
		t.Run(name, func(t *testing.T) {
			ft, rows := archiveTestService(t)
			if resp := archiveRequest(ft.s, "mac", "codex-session", roleFull, true); resp.Code != http.StatusOK {
				t.Fatal(resp.Body)
			}
			read(ft.s)
			if got := archiveRows(t, ft.s); len(got) != 1 {
				t.Fatalf("quiet session did not stay archived: %v", got)
			}
			rows[1].Status = proto.StatusWorking
			ft.d.setSessions("mac", rows)
			read(ft.s)
			restarted, _ := archiveTestService(t)
			restarted.s.setStore(func() Store { return ft.st })
			restarted.d.setSessions("mac", nil)
			if got := archiveRows(t, restarted.s); len(got) != 0 {
				t.Fatalf("activity restore was not persisted by %s: %v", name, got)
			}
		})
	}
}

func TestAgentArchiveBusyUnanswerableClaudeBg(t *testing.T) {
	base := proto.Session{SourceKind: proto.SourceClaudeBg, Status: proto.StatusBlocked, State: proto.StateNeedsYou}
	for _, tc := range []struct {
		name   string
		change func(*proto.Session)
		busy   bool
	}{
		{"no capabilities", func(*proto.Session) {}, false},
		{"no terminal or approval", func(s *proto.Session) { s.Capabilities = &proto.SessionCapabilities{} }, false},
		{"finished children", func(s *proto.Session) {
			s.Subagents = []proto.Subagent{{Running: false}}
			s.Workflows = []proto.Workflow{{Running: false}}
		}, false},
		{"ordinary blocked", func(s *proto.Session) { s.SourceKind = "" }, true},
		{"other source blocked", func(s *proto.Session) { s.SourceKind = proto.SourceRuntime }, true},
		{"idle needs you", func(s *proto.Session) { s.Status = proto.StatusIdle }, true},
		{"approval", func(s *proto.Session) { s.Capabilities = &proto.SessionCapabilities{Approve: true} }, true},
		{"terminal", func(s *proto.Session) { s.Capabilities = &proto.SessionCapabilities{Terminal: true} }, true},
		{"pending interaction", func(s *proto.Session) { s.PendingInteractions = 1 }, true},
		{"starting", func(s *proto.Session) { s.Starting = true }, true},
		{"working status", func(s *proto.Session) { s.Status = proto.StatusWorking }, true},
		{"working state", func(s *proto.Session) { s.State = proto.StateWorking }, true},
		{"background working", func(s *proto.Session) { s.BackgroundWorking = true }, true},
		{"background waiting", func(s *proto.Session) { s.BackgroundWaiting = true }, true},
		{"background task", func(s *proto.Session) { s.Background = []proto.BackgroundTask{{ID: "pending"}} }, true},
		{"running subagent", func(s *proto.Session) { s.Subagents = []proto.Subagent{{Running: true}} }, true},
		{"running workflow", func(s *proto.Session) { s.Workflows = []proto.Workflow{{Running: true}} }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := base
			tc.change(&s)
			if got := archiveread.ArchiveBusy(s); got != tc.busy {
				t.Fatalf("agentArchiveBusy = %v, want %v", got, tc.busy)
			}
		})
	}
}

func TestAgentSessionArchiveUnanswerableClaudeBg(t *testing.T) {
	for _, activity := range []string{"working", "timestamp"} {
		t.Run(activity, func(t *testing.T) {
			ft, rows := archiveTestService(t)
			row := rows[0]
			row.SourceKind, row.Status, row.State = proto.SourceClaudeBg, proto.StatusBlocked, proto.StateNeedsYou
			row.Capabilities = &proto.SessionCapabilities{Read: true}
			ft.d.setSessions("mac", []proto.Session{row})
			if w := archiveRequest(ft.s, "mac", row.SessionID, roleFull, true); w.Code != http.StatusOK {
				t.Fatalf("archive: %d %s", w.Code, w.Body)
			}
			for range 2 {
				ft.d.setSessions("mac", []proto.Session{row})
				if got := ft.s.decorated("mac"); len(got) != 1 || !got[0].Archived {
					t.Fatalf("unchanged blocked poll restored archive: %+v", got)
				}
				if got := archiveRows(t, ft.s); len(got) != 1 || !got[0].Archived {
					t.Fatalf("unchanged blocked archive missing: %+v", got)
				}
			}
			if activity == "working" {
				row.Status, row.State = proto.StatusWorking, proto.StateWorking
			} else {
				row.UpdatedAt = row.UpdatedAt.Add(time.Minute)
			}
			ft.d.setSessions("mac", []proto.Session{row})
			if got := ft.s.decorated("mac"); len(got) != 1 || got[0].Archived {
				t.Fatalf("new activity still archived: %+v", got)
			}
			if got := archiveRows(t, ft.s); len(got) != 0 {
				t.Fatalf("new activity still in archives: %+v", got)
			}
			row.Status, row.State = proto.StatusBlocked, proto.StateNeedsYou
			ft.d.setSessions("mac", []proto.Session{row})
			if got := ft.s.decorated("mac"); len(got) != 1 || got[0].Archived {
				t.Fatalf("restored session archived again: %+v", got)
			}
		})
	}
}

func TestAgentSessionArchiveValidation(t *testing.T) {
	ft, _ := archiveTestService(t)
	for _, role := range []string{"answer", "extension", "link"} {
		for _, archived := range []bool{true, false} {
			if w := archiveRequest(ft.s, "mac", "codex-session", role, archived); w.Code != 403 {
				t.Fatalf("role %s: %d", role, w.Code)
			}
		}
	}
	if w := archiveRequest(ft.s, "mac", "missing", roleFull, true); w.Code != 404 {
		t.Fatalf("unknown: %d", w.Code)
	}
	if w := archiveRequest(ft.s, "unknown", "codex-session", roleFull, true); w.Code != 404 {
		t.Fatalf("unknown machine: %d", w.Code)
	}
	machine, ok := ft.s.fleetMachine("mac")
	if !ok {
		t.Fatal("missing fixture machine")
	}
	// Validate flags before decoration, which intentionally derives interaction and assistant state from the manager.
	for _, variant := range []proto.Session{
		{Starting: true}, {Status: proto.StatusWorking}, {Status: proto.StatusBlocked},
		{PendingInteractions: 1}, {BackgroundWorking: true}, {BackgroundWaiting: true},
		{Subagents: []proto.Subagent{{Running: true}}},
		{Background: []proto.BackgroundTask{{ID: "pending"}}}, {Workflows: []proto.Workflow{{Running: true}}},
		{State: proto.StateNeedsYou},
	} {
		if !archiveread.ArchiveBusy(variant) {
			t.Fatalf("busy session accepted: %+v", variant)
		}
	}
	// A finished turn awaiting the user's reply is idle: archiving it is the user's answer ("Delete chat" took it too).
	if archiveread.ArchiveBusy(proto.Session{AwaitsReply: true, Status: proto.StatusIdle, Background: []proto.BackgroundTask{{Kind: "shell", Daemon: true}}}) {
		t.Fatal("an idle agent awaiting a reply with only a daemon counted as busy")
	}
	for _, variant := range []struct {
		row  proto.Session
		want int
	}{
		{proto.Session{SessionID: "assistant", Agent: "claude", Cwd: machine.assistantCwd()}, 400},
		// every runtime archives the same way (a manager-owned record): pi, opencode, DSH, a Codex App thread…
		{proto.Session{SessionID: "pi", Agent: "pi", SourceKind: "runtime", Status: proto.StatusIdle}, 200},
		{proto.Session{SessionID: "opencode", Agent: "opencode", Status: proto.StatusDone}, 200},
		{proto.Session{SessionID: "legacy", Status: proto.StatusOffline}, 200},
		{proto.Session{SessionID: "working", Agent: "claude", Status: proto.StatusWorking}, 409},
		{proto.Session{SessionID: "blocked", Agent: "claude", Status: proto.StatusBlocked}, 409},
		{proto.Session{SessionID: "bg-approval", Agent: "claude", SourceKind: proto.SourceClaudeBg,
			Status: proto.StatusBlocked, Capabilities: &proto.SessionCapabilities{Approve: true}}, 409},
		{proto.Session{SessionID: "bg-terminal", Agent: "claude", SourceKind: proto.SourceClaudeBg,
			Status: proto.StatusBlocked, Capabilities: &proto.SessionCapabilities{Terminal: true}}, 409},
	} {
		ft.d.setSessions("mac", []proto.Session{variant.row})
		if w := archiveRequest(ft.s, "mac", variant.row.SessionID, roleFull, true); w.Code != variant.want {
			t.Fatalf("%s: %d %s", variant.row.SessionID, w.Code, w.Body)
		}
	}
}

func TestAgentSessionArchiveMachineIdentity(t *testing.T) {
	ft, _ := archiveTestService(t)
	if w := archiveRequest(ft.s, "mac", "claude-session", roleFull, true); w.Code != 200 {
		t.Fatal(w.Body)
	}
	ft.d.add("other", "Other")
	ft.d.setSessions("other", []proto.Session{{SessionID: "claude-session", Agent: "claude"}})
	if got := ft.s.decorated("other"); len(got) != 1 || got[0].Archived {
		t.Fatalf("cross-machine collision: %+v", got)
	}
}

func TestAgentSessionArchiveServiceHTTP(t *testing.T) {
	ft, _ := archiveTestService(t)
	request := func(method, path string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set(RoleHeader, roleFull)
		ft.s.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		return w
	}
	list := func() []proto.Session {
		t.Helper()
		w := request(http.MethodGet, "/api/v1/sessions/archived?machine_id=mac")
		var body struct {
			Sessions []proto.Session `json:"sessions"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body.Sessions
	}
	if got := list(); len(got) != 0 {
		t.Fatalf("initial archives: %+v", got)
	}
	for _, agent := range []string{"claude", "codex"} {
		request(http.MethodPost, "/api/v1/sessions/mac/"+agent+"-session/archive")
	}
	if got := list(); len(got) != 2 || !got[0].Archived || !got[1].Archived {
		t.Fatalf("HTTP archive list: %+v", got)
	}
	for _, agent := range []string{"claude", "codex"} {
		request(http.MethodPost, "/api/v1/sessions/mac/"+agent+"-session/unarchive")
	}
	if got := list(); len(got) != 0 {
		t.Fatalf("HTTP restore stayed archived: %+v", got)
	}
	for _, row := range ft.s.decorated("mac") {
		if row.Archived {
			t.Fatalf("HTTP restore missing from inventory: %+v", row)
		}
	}
}

// decoratedSession decorates one listed row on its own, and finds an archived row its node no longer lists; either
// way it is the row the whole decorated list has (#2472).
func TestDecoratedSessionIsTheListsRow(t *testing.T) {
	ft, rows := archiveTestService(t)
	if w := archiveRequest(ft.s, "mac", "codex-session", roleFull, true); w.Code != 200 {
		t.Fatalf("archive: %d %s", w.Code, w.Body)
	}
	done := proto.Session{MachineID: "mac", SessionID: "done-session", Agent: "claude", Status: proto.StatusDone, PaneID: "p1",
		Title: "Fix the login", LastText: "Fixed. Shall I push it to beta?", UpdatedAt: time.Now()}
	ft.s.markSeen(context.Background(), "mac", "claude-session")
	for _, listed := range [][]proto.Session{{rows[0], rows[1], done}, {rows[0], done}} { // then codex's row is gone
		ft.d.setSessions("mac", slices.Clone(listed))
		ft.s.publishList("mac")
		for _, want := range ft.s.decorated("mac") {
			got, ok := ft.s.decoratedSession("mac", want.SessionID)
			if !ok || !reflect.DeepEqual(got, want) {
				t.Fatalf("%s (listed %d): decoratedSession\n%+v\nthe list's row\n%+v", want.SessionID, len(listed), got, want)
			}
		}
	}
	if got, ok := ft.s.decoratedSession("mac", "codex-session"); !ok || !got.Archived {
		t.Fatalf("the archived row the node no longer lists: %+v (found %v)", got, ok)
	}
}

// A list read while an agent still waited on the user does not undo the archive written after it (#4372): a reader
// (a list publish, the archived list, another archive) that read its list before the agent was closed and archived,
// and got the archive's lock only after, must not take that old busy row for new activity. Activity read after the
// archive still restores it.
func TestAgentSessionArchiveIgnoresAListReadBeforeIt(t *testing.T) {
	ft, row := closeTestService(t, func(s *proto.Session) {
		s.Status, s.State = proto.StatusBlocked, proto.StateNeedsYou
	})
	s, ctx := ft.s, context.Background()
	mark := s.archiveMark()
	stale, _ := s.decoratedUnarchived("mac", true) // the reader reads the list: the agent still waits on the user
	closed := row
	closed.Status, closed.State, closed.PaneID = proto.StatusOffline, proto.StateOffline, ""
	ft.d.setSessions("mac", []proto.Session{closed}) // its node lists it closed
	if err := s.noteAgentArchive(ctx, closed, true); err != nil {
		t.Fatal(err)
	}
	// Only now does the reader get the archive's lock.
	list, changed, err := s.archivedSessions(ctx, "mac", stale, mark)
	if err != nil {
		t.Fatal(err)
	}
	if changed || len(list) != 1 || !list[0].Archived {
		t.Fatalf("the old list showed it restored: changed=%v %+v", changed, list)
	}
	if !archivedIDs(t, s)[row.SessionID] {
		t.Fatal("a list read before the archive restored it")
	}
	ft.d.setSessions("mac", []proto.Session{row}) // asking the user again, read after the archive
	if archivedIDs(t, s)[row.SessionID] {
		t.Fatal("activity after the archive did not restore it")
	}
}

// A conversation archived under an id it went by before (a Paseo agent's transcript, or an earlier fork of it, which
// it was listed under before #6709) is not repeated in Archived or the inventory while a row names that id among its
// aliases (#8131): the row listed under its own id now is the conversation. The record stays: once no row names the
// id, it is listed again. A record under another id, and one on another machine, are not touched.
func TestArchiveUnderAnAliasIsTheListedRow(t *testing.T) {
	const transcript, fork = "5d510000-0000-4000-8000-0000000000e1", "5d510000-0000-4000-8000-0000000000e0"
	ft, rows := archiveTestService(t)
	s, ctx := ft.s, context.Background()
	old := time.Now().Add(-48 * time.Hour)
	for _, sid := range []string{transcript, fork} { // archived while the node listed the conversation under these ids
		if err := s.noteAgentArchive(ctx, proto.Session{MachineID: "mac", SessionID: sid, Agent: "claude", Title: "Fix the build",
			Status: proto.StatusOffline, State: proto.StateOffline, UpdatedAt: old}, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.noteAgentArchive(ctx, rows[1], true); err != nil { // an Agent archived under its own id
		t.Fatal(err)
	}
	if got := archivedIDs(t, s); !got[transcript] || !got[fork] || !got[rows[1].SessionID] {
		t.Fatalf("archived %v", got)
	}

	live := proto.Session{MachineID: "mac", SessionID: "paseo-e1", Agent: "claude", Title: "Fix the build", Status: proto.StatusIdle,
		State: proto.StateIdle, UpdatedAt: time.Now(), SourceKind: proto.SourceRuntime}
	live.SetAliases([]string{transcript, fork})
	ft.d.setSessions("mac", []proto.Session{rows[0], rows[1], live})
	if got := archivedIDs(t, s); got[transcript] || got[fork] || !got[rows[1].SessionID] || len(got) != 1 {
		t.Fatalf("Archived while a row names the conversation's other ids: %v", got)
	}
	for _, row := range s.decorated("mac") {
		if row.SessionID == transcript || row.SessionID == fork {
			t.Fatalf("the inventory repeats the conversation: %+v", row)
		}
	}

	ft.d.setSessions("mac", []proto.Session{rows[0], rows[1]}) // no row names them any more
	if got := archivedIDs(t, s); !got[transcript] || !got[fork] {
		t.Fatalf("the records went with the row that named them: %v", got)
	}
}

func TestArchivedSessionIsAtLeastRead(t *testing.T) {
	ft, turnAt := newFleetTest(t), time.Now().UTC().Add(-time.Minute)
	row := proto.Session{MachineID: "mac", SessionID: "codex-unread", Agent: "codex", Status: proto.StatusDone, Title: "Fix", LastText: "Merge?", Asks: "Merge?", AsksRead: true, UpdatedAt: turnAt}
	ft.d.setSessions("mac", []proto.Session{row})
	if w := archiveRequest(ft.s, "mac", "codex-unread", roleFull, true); w.Code != 200 {
		t.Fatalf("archive: %d %s", w.Code, w.Body)
	}
	if got := archiveRows(t, ft.s); len(got) != 1 || got[0].State != proto.StateIdle || got[0].AwaitsReply || got[0].UnseenResult {
		t.Fatalf("archived row kept unread markers: %+v", got)
	}
	seen, _ := ft.st.SeenTimes(context.Background())
	if seenAt := seen[[2]string{"mac", "codex-unread"}]; seenAt.Before(turnAt) {
		t.Fatalf("seen_at = %v, want >= %v", seenAt, turnAt)
	}
	if eng := ft.s.engagementSnapshot(context.Background())[[2]string{"mac", "codex-unread"}]; eng.OpenEMA != 0 || !eng.LastOpenedAt.IsZero() {
		t.Fatalf("archiving fabricated engagement: %+v", eng)
	}
	// Unarchiving without new activity stays read across restart; a newer turn becomes unread again.
	if w := archiveRequest(ft.s, "mac", "codex-unread", roleFull, false); w.Code != 200 {
		t.Fatalf("unarchive: %d %s", w.Code, w.Body)
	}
	restarted := newFleetTest(t)
	restarted.s.setStore(func() Store { return ft.st })
	restarted.s.loadSeen(context.Background())
	restarted.d.setSessions("mac", []proto.Session{row})
	if got := restarted.s.decorated("mac"); len(got) != 1 || got[0].State != proto.StateIdle {
		t.Fatalf("unarchived session reverted to unread: %+v", got)
	}
	row.UpdatedAt = seen[[2]string{"mac", "codex-unread"}].Add(time.Minute)
	restarted.d.setSessions("mac", []proto.Session{row})
	if got := restarted.s.decorated("mac"); len(got) != 1 || got[0].State != proto.StateUnread {
		t.Fatalf("newer turn did not become unread: %+v", got)
	}
	// Archiving an assistant conversation also records durable seen_at.
	ft.s.afterConversationArchived(context.Background(), "mac", "conv-1")
	if st, _ := ft.st.SeenTimes(context.Background()); st[[2]string{"mac", "conv-1"}].IsZero() {
		t.Fatal("afterConversationArchived did not record seen_at")
	}
	// A downstream-archived node row (Archived=true, no Persona archive record) never keeps AwaitsReply or UnseenResult.
	ft2 := newFleetTest(t)
	ft2.d.setSessions("mac", []proto.Session{{
		MachineID: "mac", SessionID: "downstream-arch", Agent: "codex",
		Status: proto.StatusIdle, Archived: true, LastText: "Deploy now?", UpdatedAt: turnAt,
	}})
	if got := ft2.s.decorated("mac"); len(got) != 1 || !got[0].Archived || got[0].State != proto.StateIdle || got[0].AwaitsReply || got[0].UnseenResult {
		t.Fatalf("downstream-archived row retained awaiting/unread state: %+v", got)
	}
}
